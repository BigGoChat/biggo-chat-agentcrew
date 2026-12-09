package bridge

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
)

// Some CLIs have a tool with which the model asks its user to choose. The
// question shows in the terminal, where the owner is not looking. A
// launcher that is handed such a question, and can answer it, relays it
// here: it goes to the owner's DM with the options as buttons, and what the
// owner presses or types comes back as the answer. It is the same post as
// ask_owner makes, but the answer returns to the CLI's tool and not to the
// conversation.

// Question is one question a CLI asks its user.
type Question struct {
	Header   string
	Text     string
	Options  []QuestionOption
	Multiple bool
}

// QuestionOption is a choice: the label is what is answered with.
type QuestionOption struct {
	Label       string
	Description string
}

// QuestionAnswer is the owner's answer to one question: the options that
// were picked, by their place in Question.Options, or what the owner wrote
// instead.
type QuestionAnswer struct {
	Picked []int
	Typed  string
}

// Labels is the answer as most CLIs take it: the labels of the options
// that were picked, or what the owner wrote, as one string.
func (a QuestionAnswer) Labels(q Question) []string {
	if len(a.Picked) == 0 {
		return []string{a.Typed}
	}
	labels := make([]string, 0, len(a.Picked))
	for _, i := range a.Picked {
		labels = append(labels, q.Options[i].Label)
	}
	return labels
}

type pendingQuestion struct {
	question Question
	buttons  bool
	answer   chan QuestionAnswer
}

// AskQuestions puts the questions to the owner and waits for an answer to
// each, in the order of the questions. answered is false when they were not all
// answered: a question could not be relayed, the wait ran out, or ctx
// ended, which is how a caller withdraws questions the person at the
// terminal answered first.
func (b *Bridge) AskQuestions(ctx context.Context, from string, questions []Question) (answers []QuestionAnswer, answered bool) {
	if len(questions) == 0 {
		return nil, false
	}
	postCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	ownerDM := b.resolveOwner(postCtx)
	cancel()
	if ownerDM == "" {
		b.opt.Log("question not relayed: no DM with the owner yet")
		return nil, false
	}
	posts := make([]string, len(questions))
	waits := make([]*pendingQuestion, len(questions))
	answers = make([]QuestionAnswer, len(questions))
	done := make([]bool, len(questions))
	// Whatever is still open when this returns is taken back.
	defer func() {
		for i, id := range posts {
			if id == "" || done[i] {
				continue
			}
			b.mu.Lock()
			delete(b.questions, id)
			b.mu.Unlock()
			if ctx.Err() != nil {
				b.answeredAtTerminal(id)
			} else {
				b.closeAsk(id, "expired")
			}
		}
	}()
	for i, q := range questions {
		id, buttons, err := b.postQuestion(ctx, ownerDM, from, q)
		if err != nil {
			b.opt.Log("question not relayed: %v", err)
			return nil, false
		}
		wait := &pendingQuestion{question: q, buttons: buttons, answer: make(chan QuestionAnswer, 1)}
		b.mu.Lock()
		b.questions[id] = wait
		b.mu.Unlock()
		posts[i], waits[i] = id, wait
	}
	timer := time.NewTimer(permissionWait)
	defer timer.Stop()
	for i, wait := range waits {
		select {
		case answers[i] = <-wait.answer:
			done[i] = true
		case <-timer.C:
			return nil, false
		case <-ctx.Done():
			return nil, false
		}
	}
	return answers, true
}

// postQuestion posts one question, with buttons when its options can be
// buttons. The text always holds the options, for the clients that show no
// buttons and because a label alone says little.
func (b *Bridge) postQuestion(ctx context.Context, ownerDM, from string, q Question) (postID string, buttons bool, err error) {
	var sb strings.Builder
	if header := strings.TrimSpace(q.Header); header != "" {
		sb.WriteString(i18n.Tf("❓ **%s asks you: %s**\n", clip(from, 40), clip(header, 80)))
	} else {
		sb.WriteString(i18n.Tf("❓ **%s asks you**\n", clip(from, 40)))
	}
	sb.WriteString(clip(strings.TrimSpace(q.Text), 2000))
	raw := make([]string, 0, len(q.Options))
	if len(q.Options) > 0 {
		sb.WriteString("\n")
	}
	for _, o := range q.Options {
		raw = append(raw, o.Label)
		fmt.Fprintf(&sb, "\n- **%s**", clip(strings.TrimSpace(o.Label), 200))
		if description := strings.TrimSpace(o.Description); description != "" {
			sb.WriteString(i18n.T(": ") + clip(description, 300))
		}
	}
	labels, optionsErr := askOptions(raw)
	switch {
	case optionsErr != nil:
		labels = nil
		sb.WriteString(i18n.T("\n\nReply with your answer in this message's thread."))
	case q.Multiple:
		sb.WriteString(i18n.T("\n\nTick your choices and submit (more than one is allowed), or type your answer in this message's thread."))
	default:
		sb.WriteString(i18n.T("\n\nPress an option, or type your answer in this message's thread."))
	}
	postCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if labels != nil {
		post, err := b.client.CreatePostWithProps(postCtx, ownerDM, sb.String(), "", askProps(map[string]any{
			"kind": "choice", "multiple": q.Multiple, "options": labels,
		}))
		if err == nil {
			crew, _ := post.Props["agentcrew"].(map[string]any)
			_, kept := crew["ask"]
			return post.ID, kept, nil
		}
		b.opt.Log("question posted without buttons: %v", err)
	}
	post, err := b.client.CreatePost(postCtx, ownerDM, sb.String(), "", nil)
	if err != nil {
		return "", false, err
	}
	return post.ID, false, nil
}

// answerQuestion takes a post of the owner's in the DM that answers a
// relayed question: a pressed button, or words typed under the question.
// It reports whether the post was such an answer; it then goes to the
// CLI's tool, not into the conversation.
func (b *Bridge) answerQuestion(post *chat.Post) bool {
	id, typed := answerTo(post), false
	if id == "" {
		id, typed = post.RootID, true
	}
	text := strings.TrimSpace(post.Message)
	if id == "" || (typed && text == "") {
		return false
	}
	b.mu.Lock()
	wait := b.questions[id]
	delete(b.questions, id)
	b.mu.Unlock()
	if wait == nil {
		return false
	}
	answer := QuestionAnswer{Typed: text}
	if typed {
		if wait.buttons {
			go b.closeAsk(id, "answered_in_text")
		}
		// Writing an option out is picking it.
		for i, o := range wait.question.Options {
			if strings.EqualFold(strings.TrimSpace(o.Label), text) {
				answer = QuestionAnswer{Picked: []int{i}}
			}
		}
	} else if picked := pickedOptions(post, len(wait.question.Options)); len(picked) > 0 {
		answer = QuestionAnswer{Picked: picked}
	}
	wait.answer <- answer
	return true
}

// pickedOptions reads which options the owner pressed from the mark the
// server put on the answer.
func pickedOptions(post *chat.Post, options int) []int {
	crew, _ := post.Props["agentcrew"].(map[string]any)
	answer, _ := crew["answer"].(map[string]any)
	selected, _ := answer["selected"].([]any)
	var picked []int
	for _, v := range selected {
		if i, ok := v.(float64); ok && int(i) >= 0 && int(i) < options {
			picked = append(picked, int(i))
		}
	}
	return picked
}
