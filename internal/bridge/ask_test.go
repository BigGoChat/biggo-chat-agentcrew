package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
)

// askServer is a chat server with one member ("bot"), its owner ("owner")
// and the DM between them. It keeps what was posted and patched.
type askServer struct {
	mu          sync.Mutex
	posts       map[string]*chat.Post
	created     []map[string]any // bodies of POST /posts, in order
	patched     map[string]map[string]any
	refuseProps bool // answer 400 to a post that carries props
	dropProps   bool // keep the post, lose its props
	pushed      []string
}

func (s *askServer) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/api/v4")
		switch {
		case path == "/agentcrew/sessions":
			_ = json.NewEncoder(w).Encode(chat.Session{SessionToken: "s", Member: chat.Member{UserID: "bot", OwnerID: "owner", Codename: "web-1a2b3c", CreateAt: 1}})
		case path == "/users/owner":
			fmt.Fprint(w, `{"id":"owner","username":"alex"}`)
		case path == "/channels/direct":
			fmt.Fprint(w, `{"id":"owner-dm","type":"D"}`)
		case path == "/reactions":
			fmt.Fprint(w, `{}`)
		case path == "/posts" && r.Method == http.MethodPost:
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			s.created = append(s.created, in)
			props, _ := in["props"].(map[string]any)
			if props != nil && s.refuseProps {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"id":"app.agentcrew.ask.invalid.app_error","message":"not valid","status_code":400}`)
				return
			}
			if s.dropProps {
				props = nil
			}
			post := &chat.Post{ID: fmt.Sprintf("p%d", len(s.created)), ChannelID: in["channel_id"].(string), UserID: "bot", Message: in["message"].(string), Props: props}
			post.RootID, _ = in["root_id"].(string)
			s.posts[post.ID] = post
			_ = json.NewEncoder(w).Encode(post)
		case strings.HasSuffix(path, "/patch") && r.Method == http.MethodPut:
			var in struct {
				Props map[string]any `json:"props"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			s.patched[strings.TrimSuffix(strings.TrimPrefix(path, "/posts/"), "/patch")] = in.Props
			fmt.Fprint(w, `{}`)
		case strings.HasPrefix(path, "/posts/") && r.Method == http.MethodGet:
			post, ok := s.posts[strings.TrimPrefix(path, "/posts/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(post)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
}

func newAskBridge(t *testing.T) (*Bridge, *askServer) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	s := &askServer{posts: map[string]*chat.Post{}, patched: map[string]map[string]any{}}
	srv := httptest.NewServer(s.handler(t))
	t.Cleanup(srv.Close)
	b := New(Options{Config: config.Config{ServerURL: srv.URL}, SessionKey: "k", Push: func(content string, _ map[string]string) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.pushed = append(s.pushed, content)
		return nil
	}})
	if err := b.signIn(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if dm := b.resolveOwner(context.Background()); dm != "owner-dm" {
		t.Fatalf("owner DM = %q", dm)
	}
	return b, s
}

// ownerSays delivers a post the owner made in the DM. question is the
// post the server marked it as answering, "" for a typed one.
func ownerSays(b *Bridge, id, text, question string) {
	post := &chat.Post{ID: id, ChannelID: "owner-dm", UserID: "owner", Message: text, CreateAt: time.Now().Add(time.Minute).UnixMilli()}
	if question != "" {
		post.Props = map[string]any{"agentcrew": map[string]any{"answer": map[string]any{"post_id": question, "selected": []any{0.0}}}}
	}
	b.deliverMu.Lock()
	defer b.deliverMu.Unlock()
	b.deliver(context.Background(), post, "D")
}

func askOf(body map[string]any) map[string]any {
	props, _ := body["props"].(map[string]any)
	crew, _ := props["agentcrew"].(map[string]any)
	ask, _ := crew["ask"].(map[string]any)
	return ask
}

func TestAnAnsweredQuestionIsNotAnEditedMessage(t *testing.T) {
	b := New(Options{})
	b.noteEdit(&chat.Post{ID: "delivered"})
	b.noteEdit(&chat.Post{ID: "delivered-after-an-edit", EditAt: 4_000})
	for _, c := range []struct {
		name string
		post chat.Post
		want bool
	}{
		{"a question on it was answered", chat.Post{ID: "delivered"}, false},
		{"its text was edited", chat.Post{ID: "delivered", EditAt: 5_000}, true},
		{"then it was pinned", chat.Post{ID: "delivered", EditAt: 5_000}, false},
		{"and edited again", chat.Post{ID: "delivered", EditAt: 6_000}, true},
		{"edited before delivery, pinned later", chat.Post{ID: "delivered-after-an-edit", EditAt: 4_000}, false},
		{"nothing known about it, never edited", chat.Post{ID: "unknown"}, false},
		{"nothing known about it, edited some time", chat.Post{ID: "unknown", EditAt: 7_000}, true},
	} {
		if got := b.textEdited(&c.post); got != c.want {
			t.Errorf("%s: textEdited = %v", c.name, got)
		}
	}
}

func TestAnApprovalRequestCarriesButtons(t *testing.T) {
	b, s := newAskBridge(t)
	before := time.Now()
	if id := b.askOwner(context.Background(), "abcde", Approval{Tool: "Bash", Input: "ls"}, func(bool) {}); id != "p1" {
		t.Fatalf("request not posted: %q", id)
	}
	ask := askOf(s.created[0])
	if ask["kind"] != "approval" || ask["code"] != "abcde" {
		t.Fatalf("wrong question on the request: %v", ask)
	}
	expires, _ := ask["expires_at"].(float64)
	if at := time.UnixMilli(int64(expires)); at.Before(before.Add(permissionWait-time.Minute)) || at.After(time.Now().Add(permissionWait)) {
		t.Errorf("the buttons expire at %v, not with the request", at)
	}
	if !strings.Contains(s.created[0]["message"].(string), "yes abcde") {
		t.Error("the request no longer says how to answer by typing")
	}
}

func TestAnApprovalRequestIsPostedWithoutButtonsWhenTheyAreRefused(t *testing.T) {
	b, s := newAskBridge(t)
	s.refuseProps = true
	if id := b.askOwner(context.Background(), "abcde", Approval{Tool: "Bash"}, func(bool) {}); id != "p2" {
		t.Fatalf("request lost with its buttons: %q", id)
	}
	if len(s.created) != 2 || s.created[1]["props"] != nil || s.created[1]["message"] != s.created[0]["message"] {
		t.Errorf("wrong second attempt: %v", s.created)
	}
}

func TestAButtonApprovesOnlyTheRequestItWasPressedOn(t *testing.T) {
	b, s := newAskBridge(t)
	var verdicts []bool
	request := b.askOwner(context.Background(), "abcde", Approval{Tool: "Bash"}, func(allow bool) { verdicts = append(verdicts, allow) })

	// The answer to some other question, whose text reads like a verdict.
	ownerSays(b, "a1", "yes abcde", "another-question")
	if len(verdicts) != 0 {
		t.Fatal("the answer to another question approved a tool call")
	}
	if len(s.pushed) != 1 || !strings.Contains(s.pushed[0], "yes abcde") {
		t.Errorf("that answer should reach the agent as a message: %v", s.pushed)
	}

	ownerSays(b, "a2", "yes abcde", request)
	if len(verdicts) != 1 || !verdicts[0] {
		t.Fatalf("the button on the request did not approve it: %v", verdicts)
	}
	if len(s.pushed) != 1 {
		t.Errorf("a verdict was shown to the agent: %v", s.pushed)
	}
	time.Sleep(50 * time.Millisecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.patched) != 0 {
		t.Errorf("a question answered with its button was patched: %v", s.patched)
	}
}

func TestATypedVerdictTakesTheButtonsDown(t *testing.T) {
	b, s := newAskBridge(t)
	var verdicts []bool
	request := b.askOwner(context.Background(), "abcde", Approval{Tool: "Bash"}, func(allow bool) { verdicts = append(verdicts, allow) })
	s.mu.Lock()
	s.posts[request].Props["other"] = "kept"
	s.mu.Unlock()

	ownerSays(b, "a1", "no abcde", "")
	if len(verdicts) != 1 || verdicts[0] {
		t.Fatalf("typed verdict not taken: %v", verdicts)
	}
	var props map[string]any
	for range 100 {
		s.mu.Lock()
		props = s.patched[request]
		s.mu.Unlock()
		if props != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ask := askOf(map[string]any{"props": props}); ask["closed"] != true || ask["closed_reason"] != "answered_in_text" {
		t.Errorf("the buttons were left up: %v", props)
	}
	if props["other"] != "kept" {
		t.Errorf("closing dropped the post's other props: %v", props)
	}
}

func TestAskOwnerPostsTheOptionsAsButtons(t *testing.T) {
	b, s := newAskBridge(t)
	call := func(args map[string]any) (string, error) {
		raw, _ := json.Marshal(args)
		return b.toolAskOwner(context.Background(), raw)
	}

	result, err := call(map[string]any{"question": "要先做哪一個？", "options": []string{"登入頁", " 結帳頁 "}, "multiple": true})
	if err != nil || !strings.Contains(result, "post_id=p1") {
		t.Fatalf("question not asked: %q, %v", result, err)
	}
	ask := askOf(s.created[0])
	options, _ := ask["options"].([]any)
	if ask["kind"] != "choice" || ask["multiple"] != true || len(options) != 2 || options[1] != "結帳頁" {
		t.Errorf("wrong question: %v", ask)
	}
	// A client without buttons shows only the text.
	for _, want := range []string{"要先做哪一個？", "more than one may be chosen", "- 登入頁", "- 結帳頁"} {
		if !strings.Contains(s.created[0]["message"].(string), want) {
			t.Errorf("the posted question lacks %q: %q", want, s.created[0]["message"])
		}
	}
	if strings.Contains(result, "without buttons") {
		t.Errorf("the buttons were kept, the result says otherwise: %q", result)
	}

	spelled := "用 A 方案（快）還是 B 方案（穩）？我會選 A 方案。"
	if _, err := call(map[string]any{"question": spelled, "options": []string{"A 方案", "B 方案"}}); err != nil {
		t.Fatal(err)
	}
	if got := s.created[1]["message"]; got != spelled {
		t.Errorf("options the question already spells out were listed again: %q", got)
	}

	s.dropProps = true
	if result, err = call(map[string]any{"question": "?", "options": []string{"a", "b"}}); err != nil || !strings.Contains(result, "without buttons") {
		t.Errorf("the agent was not told the buttons are missing: %q, %v", result, err)
	}

	posted := len(s.created)
	b.rememberChannel("agent-dm", "D")
	for name, args := range map[string]map[string]any{
		"one option":         {"question": "?", "options": []string{"a"}},
		"nine options":       {"question": "?", "options": strings.Split("a b c d e f g h i", " ")},
		"a repeated option":  {"question": "?", "options": []string{"a", "a "}},
		"a two-line option":  {"question": "?", "options": []string{"a\nb", "c"}},
		"an empty option":    {"question": "?", "options": []string{"a", " "}},
		"a long option":      {"question": "?", "options": []string{"a", strings.Repeat("長", askOptionRunes+1)}},
		"no question":        {"question": " ", "options": []string{"a", "b"}},
		"a DM with an agent": {"question": "?", "options": []string{"a", "b"}, "channel_id": "agent-dm"},
	} {
		if _, err := call(args); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if len(s.created) != posted {
		t.Errorf("a refused question was posted anyway")
	}
}

func TestTypingInsteadOfPressingTakesTheButtonsDown(t *testing.T) {
	b, s := newAskBridge(t)
	ask := func(thread string) string {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"question": "?", "options": []string{"a", "b"}, "thread_id": thread})
		if _, err := b.toolAskOwner(context.Background(), raw); err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return fmt.Sprintf("p%d", len(s.created))
	}
	n := 0
	says := func(text, thread, question string) {
		n++
		post := &chat.Post{ID: fmt.Sprintf("o%d", n), ChannelID: "owner-dm", UserID: "owner", RootID: thread, Message: text, CreateAt: time.Now().Add(time.Duration(n) * time.Minute).UnixMilli()}
		if question != "" {
			post.Props = map[string]any{"agentcrew": map[string]any{"answer": map[string]any{"post_id": question, "selected": []any{0.0}}}}
		}
		b.deliverMu.Lock()
		defer b.deliverMu.Unlock()
		b.deliver(context.Background(), post, "D")
	}
	closed := func(id string) bool {
		// Closing runs beside the delivery.
		for range 40 {
			s.mu.Lock()
			props, ok := s.patched[id]
			s.mu.Unlock()
			if ok {
				got := askOf(map[string]any{"props": props})
				if got["closed"] != true || got["closed_reason"] != "answered_in_text" {
					t.Errorf("%s closed as %v", id, got)
				}
				return true
			}
			time.Sleep(5 * time.Millisecond)
		}
		return false
	}

	// Pressed: the server marked it, there is nothing to take down.
	pressed := ask("")
	says("a", pressed, pressed)
	// Typed under the question itself, and typed in the conversation the
	// questions were asked in.
	under, first, second := ask(""), ask(""), ask("")
	says("用第一個", under, "")
	if !closed(under) {
		t.Errorf("a typed reply under the question left its buttons up")
	}
	s.mu.Lock()
	early := len(s.patched)
	s.mu.Unlock()
	if early != 1 {
		t.Errorf("a reply under one question closed %d", early)
	}
	says("都選 a", "", "")
	if !closed(first) || !closed(second) {
		t.Errorf("a typed message left the questions asked before it open")
	}
	if closed(pressed) {
		t.Errorf("a pressed question was closed again")
	}

	// A question asked in a thread is spoken to in that thread, not by
	// what the owner says elsewhere.
	inThread := ask(under)
	says("另外一件事", "", "")
	if closed(inThread) {
		t.Fatalf("a message in the main conversation closed a question asked in a thread")
	}
	// It is remembered across a restart of the bridge.
	if kept := loadState(b.opt.Config.ServerURL, "k").Asks; len(kept) != 1 || kept[0].PostID != inThread || kept[0].Thread != under {
		t.Errorf("open questions on disk: %+v", kept)
	}
	says("那就 b", under, "")
	if !closed(inThread) {
		t.Errorf("a typed reply in the thread left the question asked there open")
	}

	// A verdict on a tool call is not an answer to a choice.
	waiting := ask("")
	b.askOwner(context.Background(), "abcde", Approval{Tool: "Bash"}, func(bool) {})
	says("yes abcde", "", "")
	if closed(waiting) {
		t.Errorf("approving a tool call closed a question")
	}
}

func TestOwnerRoomApproval(t *testing.T) {
	b, s := newAskBridge(t)
	const name = "@web-1a2b3c"
	now := time.Now()
	b.rooms["room"] = roomInfo{room: &chat.Room{ChannelID: "room", OwnerID: "owner"}, fetched: now}
	b.crew["peer"] = crewEntry{role: "agent", expires: now.Add(time.Hour)}
	b.crew["stranger"] = crewEntry{expires: now.Add(time.Hour)}
	b.userNames["peer"] = "peer-123456"
	var verdicts []bool
	ask := func() string {
		return b.askOwner(t.Context(), "abcde", Approval{Tool: "Read"}, func(allow bool) {
			verdicts = append(verdicts, allow)
		})
	}
	request := ask()
	if request == "" {
		t.Fatal("request not posted")
	}
	b.permissions["abcde"].postedAt = now.Add(time.Second).UnixMilli()
	var seq int
	deliver := func(author, message string, props map[string]any) {
		seq++
		b.deliverMu.Lock()
		defer b.deliverMu.Unlock()
		b.deliver(t.Context(), &chat.Post{
			ID: fmt.Sprint("room-post-", seq), UserID: author, Message: message,
			ChannelID: "room", CreateAt: now.Add(time.Duration(seq) * time.Second / 2).UnixMilli(), Props: props,
		}, "G")
	}
	yes := name + " yes abcde"
	deliver("owner", yes, nil) // older than the pending request
	deliver("peer", yes, nil)
	deliver("stranger", yes, nil)
	for _, message := range []string{
		"yes abcde", "@web-1a2b3c-suffix yes abcde", "@peer-123456 yes abcde",
		name + " @peer-123456 yes abcde", name + " yes abcde please", name + " yes other",
		"`" + yes + "`", "> " + yes, name + " 我授權",
	} {
		deliver("owner", message, nil)
	}
	for _, id := range []string{"", "some-choice", request} {
		deliver("owner", yes, map[string]any{"agentcrew": map[string]any{"answer": map[string]any{"post_id": id}}})
	}
	if len(verdicts) != 0 {
		t.Fatalf("unexpected verdicts %v", verdicts)
	}
	before := len(s.pushed)
	deliver("owner", " @WEB-1A2B3C   Yes ABCDE ", nil)
	if len(verdicts) != 1 || !verdicts[0] || len(s.pushed) != before {
		t.Fatalf("room approval: verdicts=%v, deliveries=%d", verdicts, len(s.pushed)-before)
	}
	ownerSays(b, "duplicate", "no abcde", request)
	if len(verdicts) != 1 {
		t.Fatal("the same request was answered twice")
	}
	for range 100 {
		s.mu.Lock()
		closed := askOf(map[string]any{"props": s.patched[request]})["closed_reason"] == "answered_in_text"
		s.mu.Unlock()
		if closed {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.patched[request] == nil || s.created[0]["channel_id"] != "owner-dm" || len(s.created) != 1 {
		t.Fatal("expected one private request with its buttons closed")
	}
}

func TestRoomDenialAndLateVerdict(t *testing.T) {
	b, s := newAskBridge(t)
	var verdicts []bool
	for i, code := range []string{"abcde", "bcdef", "cdefg"} {
		request := b.askOwner(t.Context(), code, Approval{Tool: "Read"}, func(allow bool) {
			verdicts = append(verdicts, allow)
		})
		switch i {
		case 1:
			b.permissions[code].answer = nil // answered at the terminal
		case 2:
			b.permissions[code].expires = time.Now().Add(-time.Minute)
		}
		b.rooms["room"] = roomInfo{room: &chat.Room{ChannelID: "room"}, fetched: time.Now()}
		b.deliver(t.Context(), &chat.Post{ID: code, ChannelID: "room", UserID: "owner",
			Message: "@web-1a2b3c no " + code, CreateAt: time.Now().Add(time.Minute).UnixMilli()}, "G")
		if len(verdicts) != 1 || verdicts[0] {
			t.Fatalf("request %d: %v", i, verdicts)
		}
		if i == 1 {
			s.mu.Lock()
			last := s.created[len(s.created)-1]
			s.mu.Unlock()
			if last["channel_id"] != "owner-dm" || last["root_id"] != request {
				t.Fatal("late reply must be explained under the original private request")
			}
		}
	}
}
