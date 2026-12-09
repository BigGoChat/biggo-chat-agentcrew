package bridge

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
)

func TestAQuestionOfTheCLIIsAnsweredInTheChat(t *testing.T) {
	b, s := newAskBridge(t)
	questions := []Question{
		{Header: "資料庫", Text: "用哪一種？", Options: []QuestionOption{{"PostgreSQL (Recommended)", "多人同時寫入"}, {"SQLite", "單一檔案"}}},
		{Text: "要部署到哪些環境？", Multiple: true, Options: []QuestionOption{{"staging", ""}, {"production", ""}, {"dev", ""}}},
		{Header: "名稱", Text: "專案要叫什麼？"}, // nothing to press
	}
	type result struct {
		answers  []QuestionAnswer
		answered bool
	}
	got := make(chan result, 1)
	go func() {
		answers, answered := b.AskQuestions(context.Background(), "Codex", questions)
		got <- result{answers, answered}
	}()
	posted := func(n int) []map[string]any {
		t.Helper()
		for range 200 {
			s.mu.Lock()
			created := append([]map[string]any(nil), s.created...)
			s.mu.Unlock()
			if len(created) >= n {
				return created
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("fewer than %d posts", n)
		return nil
	}
	created := posted(3)
	first := created[0]["message"].(string)
	for _, want := range []string{"Codex", "資料庫", "用哪一種？", "**PostgreSQL (Recommended)**: 多人同時寫入", "**SQLite**: 單一檔案"} {
		if !strings.Contains(first, want) {
			t.Errorf("the question lacks %q: %q", want, first)
		}
	}
	if ask := askOf(created[0]); ask["kind"] != "choice" || ask["multiple"] != false {
		t.Errorf("first question: %v", ask)
	}
	if ask := askOf(created[1]); ask["multiple"] != true {
		t.Errorf("second question: %v", ask)
	}
	if ask := askOf(created[2]); ask != nil {
		t.Errorf("a question without options got buttons: %v", ask)
	}

	says := func(id, text, thread string, pressed []any) {
		post := &chat.Post{ID: id, ChannelID: "owner-dm", UserID: "owner", RootID: thread, Message: text, CreateAt: time.Now().Add(time.Minute).UnixMilli()}
		if pressed != nil {
			post.Props = map[string]any{"agentcrew": map[string]any{"answer": map[string]any{"post_id": thread, "selected": pressed}}}
		}
		b.deliverMu.Lock()
		defer b.deliverMu.Unlock()
		b.deliver(context.Background(), post, "D")
	}
	// Out of order, pressed and typed.
	says("o1", "叫它 atlas", "p3", nil)
	says("o2", "staging\ndev", "p2", []any{0.0, 2.0})
	says("o3", "SQLite", "p1", []any{1.0})
	r := <-got
	want := [][]string{{"SQLite"}, {"staging", "dev"}, {"叫它 atlas"}}
	if !r.answered || len(r.answers) != 3 {
		t.Fatalf("answers = %v, answered = %v", r.answers, r.answered)
	}
	for i := range want {
		if got := r.answers[i].Labels(questions[i]); strings.Join(got, "|") != strings.Join(want[i], "|") {
			t.Errorf("answer %d = %v, want %v", i, got, want[i])
		}
	}
	if len(r.answers[0].Picked) != 1 || r.answers[0].Picked[0] != 1 || r.answers[2].Typed != "叫它 atlas" {
		t.Errorf("answers = %+v", r.answers)
	}
	s.mu.Lock()
	pushed := len(s.pushed)
	s.mu.Unlock()
	if pushed != 0 {
		t.Errorf("%d answers went into the conversation as well", pushed)
	}
	// The same words later are an ordinary message again.
	says("o4", "還有一件事", "p3", nil)
	s.mu.Lock()
	pushed = len(s.pushed)
	s.mu.Unlock()
	if pushed != 1 {
		t.Errorf("a reply under an answered question was not delivered")
	}
}

func TestAQuestionAnsweredAtTheTerminalIsWithdrawn(t *testing.T) {
	b, s := newAskBridge(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() {
		_, answered := b.AskQuestions(ctx, "Codex", []Question{{Text: "?", Options: []QuestionOption{{"a", ""}, {"b", ""}}}})
		done <- answered
	}()
	for range 200 {
		b.mu.Lock()
		n := len(b.questions)
		b.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if <-done {
		t.Fatalf("a withdrawn question was reported as answered")
	}
	s.mu.Lock()
	closed := askOf(map[string]any{"props": s.patched["p1"]})
	note := s.created[len(s.created)-1]
	s.mu.Unlock()
	if closed["closed"] != true || closed["closed_reason"] != "answered_elsewhere" || note["root_id"] != "p1" {
		t.Errorf("closed = %v, note = %v", closed, note)
	}
	// Pressing now reaches nobody: it is an ordinary message.
	ownerSays(b, "o1", "a", "p1")
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pushed) != 1 {
		t.Errorf("an answer to a withdrawn question was swallowed")
	}
}
