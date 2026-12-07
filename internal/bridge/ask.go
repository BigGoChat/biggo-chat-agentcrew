package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
)

// A question for the owner rides on a post as props.agentcrew.ask, and the
// owner's client draws it as buttons. Pressing one makes the server post
// the answer as the owner, in the question's thread, marked with
// props.agentcrew.answer. So the answer is still a post by the owner, and
// everything that decides what a post means applies to it unchanged.

const (
	askMinOptions  = 2
	askMaxOptions  = 8
	askOptionRunes = 80
)

func askProps(ask map[string]any) map[string]any {
	return map[string]any{"agentcrew": map[string]any{"ask": ask}}
}

// answerTo is the id of the question a post answers, when the owner
// answered with a button; "" for a post that was typed. Only the server
// writes that mark.
func answerTo(post *chat.Post) string {
	crew, _ := post.Props["agentcrew"].(map[string]any)
	answer, _ := crew["answer"].(map[string]any)
	id, _ := answer["post_id"].(string)
	return id
}

// maxEdits bounds what textEdited remembers. Forgetting costs at most one
// notice too many.
// openAsk is a question whose buttons may still be up: where it was asked,
// so that the owner answering there in words takes them down.
type openAsk struct {
	PostID    string `json:"post_id"`
	ChannelID string `json:"channel_id"`
	// Thread is the root of the thread the question was asked in, "" for
	// one asked in the main conversation.
	Thread string `json:"thread,omitempty"`
}

// asksKept bounds the list. A question that falls off keeps its buttons,
// which is how every question behaved before the list existed.
const asksKept = 32

func (s *state) noteAsk(a openAsk) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Asks = append(s.Asks, a)
	if over := len(s.Asks) - asksKept; over > 0 {
		s.Asks = s.Asks[over:]
	}
	_ = s.save()
}

// dropAsk forgets a question that was answered with its buttons.
func (s *state) dropAsk(postID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := slices.DeleteFunc(s.Asks, func(a openAsk) bool { return a.PostID == postID })
	if len(kept) == len(s.Asks) {
		return
	}
	s.Asks = kept
	_ = s.save()
}

// spokenTo takes the questions the owner has just spoken to in words: a
// message in a thread speaks to the question that thread is under and to
// the ones asked in it, a message in the main conversation to the ones
// asked there. Which of several it answers cannot be told from here, and
// buttons left up under an answered question do more harm than buttons
// taken down early: the owner can always type, and the agent can ask again.
func (s *state) spokenTo(channelID, thread string) []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var taken []string
	s.Asks = slices.DeleteFunc(s.Asks, func(a openAsk) bool {
		if a.ChannelID != channelID || (a.Thread != thread && a.PostID != thread) {
			return false
		}
		taken = append(taken, a.PostID)
		return true
	})
	if len(taken) > 0 {
		_ = s.save()
	}
	return taken
}

// ownerSpoke settles the buttons after a message of the owner's was
// delivered: pressed ones are done, and typing takes down the rest.
func (b *Bridge) ownerSpoke(post *chat.Post) {
	if question := answerTo(post); question != "" {
		b.state.dropAsk(question)
		return
	}
	for _, id := range b.state.spokenTo(post.ChannelID, post.RootID) {
		go b.closeAsk(id, "answered_in_text")
	}
}

const maxEdits = 4096

// textEdited says whether a post_edited event is about the words of a
// post. The server sends the same event when the owner answers a question
// on a post, when the question is closed, and when a post is pinned or
// reacted to; none of those touch edit_at, and an edit of the text does.
// So an event counts when edit_at is not the one last seen for that post.
// For a post nothing is remembered about, any edit_at counts: telling the
// agent twice is better than not telling it.
func (b *Bridge) textEdited(post *chat.Post) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	last, known := b.edits[post.ID]
	if post.EditAt == 0 || (known && post.EditAt == last) {
		return false
	}
	b.noteEditLocked(post)
	return true
}

// noteEdit remembers the edit_at a post had when the agent was given it.
func (b *Bridge) noteEdit(post *chat.Post) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.noteEditLocked(post)
}

func (b *Bridge) noteEditLocked(post *chat.Post) {
	if len(b.edits) >= maxEdits {
		clear(b.edits)
	}
	b.edits[post.ID] = post.EditAt
}

// closeAsk takes the buttons off a question that was answered some other
// way: at the terminal, or in the owner's own words. Patching a post
// replaces all of its props, so they are read first and sent back.
func (b *Bridge) closeAsk(postID, reason string) {
	if postID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	post, err := b.client.GetPost(ctx, postID)
	if err != nil {
		b.opt.Log("question %s not closed: %v", postID, err)
		return
	}
	crew, _ := post.Props["agentcrew"].(map[string]any)
	ask, ok := crew["ask"].(map[string]any)
	if !ok || ask["answer"] != nil || ask["closed"] == true {
		// Posted without buttons, or there is nothing left to press.
		return
	}
	crew["ask"] = map[string]any{"closed": true, "closed_reason": reason}
	if err := b.client.PatchPostProps(ctx, postID, post.Props); err != nil {
		b.opt.Log("question %s not closed: %v", postID, err)
	}
}

// askOptions checks the options of a question the way the server will, so
// that the agent is told what to fix in terms of its own arguments.
func askOptions(raw []string) ([]string, error) {
	if len(raw) < askMinOptions || len(raw) > askMaxOptions {
		return nil, fmt.Errorf("options 要有 %d 到 %d 個，現在是 %d 個", askMinOptions, askMaxOptions, len(raw))
	}
	options := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for i, option := range raw {
		option = strings.TrimSpace(option)
		switch {
		case option == "":
			return nil, fmt.Errorf("options[%d] 是空的", i)
		case utf8.RuneCountInString(option) > askOptionRunes:
			return nil, fmt.Errorf("options[%d] 超過 %d 個字元。選項是按鈕上的短標籤，說明寫在 question 裡", i, askOptionRunes)
		case strings.ContainsFunc(option, unicode.IsControl):
			return nil, fmt.Errorf("options[%d] 不能換行", i)
		case seen[option]:
			return nil, fmt.Errorf("options[%d] 與前面的選項重複", i)
		}
		seen[option] = true
		options = append(options, option)
	}
	return options, nil
}

// askText is the message a question is posted as. A client that does not
// draw the buttons shows only this, and the owner must still be able to
// answer from it: options the question does not spell out are listed
// under it.
func askText(question string, options []string, multiple bool) string {
	spelled := true
	for _, option := range options {
		spelled = spelled && strings.Contains(question, option)
	}
	if spelled {
		return question
	}
	var sb strings.Builder
	sb.WriteString(question)
	if multiple {
		sb.WriteString("\n\n選項（可複選）：")
	} else {
		sb.WriteString("\n\n選項：")
	}
	for _, option := range options {
		sb.WriteString("\n- " + option)
	}
	return sb.String()
}

func (b *Bridge) toolAskOwner(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		ChannelID string   `json:"channel_id"`
		Question  string   `json:"question"`
		Options   []string `json:"options"`
		Multiple  bool     `json:"multiple"`
		ThreadID  string   `json:"thread_id"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("參數格式錯誤：%w", err)
	}
	question := strings.TrimSpace(args.Question)
	if question == "" {
		return "", errors.New("需要 question")
	}
	options, err := askOptions(args.Options)
	if err != nil {
		return "", err
	}
	text := askText(question, options, args.Multiple)
	if n := utf8.RuneCountInString(text); n > maxPostRunes {
		return "", fmt.Errorf("問題有 %d 個字元，超過上限 %d", n, maxPostRunes)
	}
	channelID, err := b.conversation(ctx, args.ChannelID)
	if err != nil {
		return "", err
	}
	b.mu.Lock()
	kind := b.channelKind[channelID]
	b.mu.Unlock()
	if kind != "G" && channelID != b.resolveOwner(ctx) {
		return "", errors.New("ask_owner 只能用在與擁有者的 DM，或擁有者所在的房間：別的地方沒有人能回答")
	}
	rootID, err := b.threadFor(ctx, channelID, args.ThreadID)
	if err != nil {
		return "", err
	}
	if err := b.beforeReply(ctx, channelID, rootID, text); err != nil {
		return "", err
	}
	post, err := b.client.CreatePostWithProps(ctx, channelID, text, rootID, askProps(map[string]any{
		"kind": "choice", "multiple": args.Multiple, "options": options,
	}))
	if err != nil {
		return "", fmt.Errorf("問題沒有送出：%w", err)
	}
	b.state.learn(post.ID)
	result := fmt.Sprintf("asked (post_id=%s). Your owner answers by pressing an option, which reaches you as their message in this thread, or in their own words. Their next message to you here takes the buttons down, whatever it says: if it was not the answer and you still need the choice, ask again then. Until then do what does not depend on it and wait, without asking twice (Article 10).", post.ID)
	crew, _ := post.Props["agentcrew"].(map[string]any)
	if _, kept := crew["ask"]; kept {
		b.state.noteAsk(openAsk{PostID: post.ID, ChannelID: channelID, Thread: rootID})
	} else {
		result += "\nThis server showed the question without buttons; your owner will answer by typing."
	}
	return result + b.afterReply(ctx, channelID, false, text), nil
}

// threadFor is the first message of the thread a tool is to post in, ""
// for the main conversation. Threads are one level deep: an answer to a
// reply goes under the same first message as the reply. The agent is
// given post ids and should not have to know which of them start a
// thread.
func (b *Bridge) threadFor(ctx context.Context, channelID, threadID string) (string, error) {
	if threadID == "" {
		return "", nil
	}
	target, err := b.client.GetPost(ctx, threadID)
	if err != nil {
		return "", fmt.Errorf("找不到 thread_id 指的那則訊息：%w", err)
	}
	if target.ChannelID != channelID {
		return "", errors.New("thread_id 指的訊息不在這個對話裡")
	}
	if target.RootID != "" {
		return target.RootID, nil
	}
	return target.ID, nil
}
