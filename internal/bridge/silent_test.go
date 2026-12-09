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

// silentServer is a server with one room, "room", that the owner (alex),
// this agent (web-1a2b3c) and another one (api-4d5e6f) are in.
type silentServer struct {
	mu      sync.Mutex
	knows   bool              // whether it takes "@silent" as the word it is
	noUser  bool              // whether asking who a user is fails
	created []string          // the messages of POST /posts, as sent
	patched map[string]string // post id → the text it was changed to
	posts   map[string]*chat.Post
}

func newSilentBridge(t *testing.T, knows bool, opt Options) (*Bridge, *silentServer) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	return silentBridge(t, &silentServer{knows: knows}, opt)
}

// silentBridge is a bridge signed in to s. It keeps what it learns where
// XDG_STATE_HOME says, which is the caller's to set.
func silentBridge(t *testing.T, s *silentServer, opt Options) (*Bridge, *silentServer) {
	t.Helper()
	s.patched, s.posts = map[string]string{}, map[string]*chat.Post{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/api/v4")
		switch {
		case path == "/agentcrew/sessions":
			_ = json.NewEncoder(w).Encode(chat.Session{SessionToken: "s", Member: chat.Member{UserID: "bot", OwnerID: "owner", Codename: "web-1a2b3c", CreateAt: 1}})
		case path == "/users/owner":
			if s.noUser {
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, `{"id":"owner","username":"alex"}`)
		case path == "/channels/direct":
			fmt.Fprint(w, `{"id":"owner-dm","type":"D"}`)
		case path == "/channels/room":
			fmt.Fprint(w, `{"id":"room","type":"G"}`)
		case path == "/agentcrew/rooms/room":
			fmt.Fprint(w, `{"channel_id":"room","owner_id":"owner","members":[
				{"user_id":"owner","username":"alex","is_owner":true},
				{"user_id":"bot","username":"web-1a2b3c"},
				{"user_id":"bot2","username":"api-4d5e6f"}]}`)
		case path == "/posts" && r.Method == http.MethodPost:
			var in struct {
				ChannelID string `json:"channel_id"`
				Message   string `json:"message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			s.created = append(s.created, in.Message)
			post := &chat.Post{ID: fmt.Sprintf("p%d", len(s.created)), ChannelID: in.ChannelID, UserID: "bot", Message: in.Message}
			if rest, ok := strings.CutPrefix(in.Message, "@silent "); ok && s.knows {
				post.Message, post.Props = rest, map[string]any{"silent": true}
			}
			s.posts[post.ID] = post
			_ = json.NewEncoder(w).Encode(post)
		case strings.HasSuffix(path, "/patch") && r.Method == http.MethodPut:
			var in struct {
				Message string `json:"message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			s.patched[strings.TrimSuffix(strings.TrimPrefix(path, "/posts/"), "/patch")] = in.Message
			fmt.Fprint(w, `{}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	opt.Config, opt.SessionKey = config.Config{ServerURL: srv.URL}, "k"
	b := New(opt)
	if err := b.signIn(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if dm := b.resolveOwner(context.Background()); dm != "owner-dm" {
		t.Fatalf("owner DM = %q", dm)
	}
	return b, s
}

func (s *silentServer) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.created[len(s.created)-1]
}

func say(t *testing.T, b *Bridge, channel, text string) string {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"channel_id": channel, "text": text})
	out, err := b.toolReply(context.Background(), raw)
	if err != nil {
		t.Fatalf("reply %q: %v", text, err)
	}
	return out
}

func TestWhatAgentsSayToEachOtherDoesNotRingTheOwner(t *testing.T) {
	b, s := newSilentBridge(t, true, Options{})
	for _, c := range []struct {
		name, channel, text string
		silent              bool
	}{
		{"one agent to another", "room", "@api-4d5e6f 請跑一次測試", true},
		{"with the name further in", "room", "測試過了，交給 @api-4d5e6f。", true},
		{"a room message that names no agent is for the owner", "room", "做完了，結果在討論串裡", false},
		{"one that names the owner as well is for the owner", "room", "@api-4d5e6f 改好了，@alex 請看一下", false},
		{"naming itself names no other agent", "room", "@web-1a2b3c 是我", false},
		{"what the agent already sends that way is left alone", "room", "@silent @api-4d5e6f 好", false},
		{"the DM is the owner's", "owner-dm", "@api-4d5e6f 說測試過了", false},
	} {
		out := say(t, b, c.channel, c.text)
		want := c.text
		if c.silent {
			want = "@silent " + c.text
		}
		if got := s.last(); got != want {
			t.Errorf("%s: sent %q, want %q", c.name, got, want)
		}
		if told := strings.Contains(out, "was not rung"); told != c.silent {
			t.Errorf("%s: the agent was told %q", c.name, out)
		}
	}
	if len(s.patched) != 0 {
		t.Errorf("posts were changed afterwards: %v", s.patched)
	}
}

func TestSilentIsGivenUpOnAServerThatDoesNotKnowIt(t *testing.T) {
	b, s := newSilentBridge(t, false, Options{})
	out := say(t, b, "room", "@api-4d5e6f 請跑一次測試")
	// The word went out as text, so the text is put right.
	if got := s.last(); got != "@silent @api-4d5e6f 請跑一次測試" {
		t.Fatalf("sent %q", got)
	}
	if got := s.patched["p1"]; got != "@api-4d5e6f 請跑一次測試" {
		t.Fatalf("the post was left as %q", got)
	}
	if strings.Contains(out, "was not rung") {
		t.Errorf("the agent was told the owner was not rung: %q", out)
	}
	// And the next one goes the ordinary way.
	say(t, b, "room", "@api-4d5e6f 再一次")
	if got := s.last(); got != "@api-4d5e6f 再一次" || len(s.patched) != 1 {
		t.Errorf("sent %q, changed %v", got, s.patched)
	}
	// So does the first one of the next session on this machine: finding
	// out costs a post that wakes the agent it names twice.
	if !silentIsUnknown(b.opt.Config.ServerURL) {
		t.Error("what was found out about the server was not kept")
	}
}

func TestAServerThatDoesNotKnowSilentIsRemembered(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	const server = "https://chat.example.test"
	if silentIsUnknown(server) {
		t.Fatal("nothing was found out yet")
	}
	b := New(Options{Config: config.Config{ServerURL: server}})
	if b.noSilent.Load() {
		t.Fatal("a new bridge takes the server not to know the word")
	}
	b.silentUnknownHere()
	if !New(Options{Config: config.Config{ServerURL: server}}).noSilent.Load() {
		t.Error("the next session on this machine tries the word again")
	}
	if New(Options{Config: config.Config{ServerURL: "https://other.example.test"}}).noSilent.Load() {
		t.Error("what one server does not know was taken for another's")
	}
	// Servers are upgraded: after a while it is asked again.
	old := silentUnknown{At: time.Now().Add(-silentRetry - time.Hour).UnixMilli()}
	if err := config.WriteJSON(silentUnknownPath(server), old); err != nil {
		t.Fatal(err)
	}
	if New(Options{Config: config.Config{ServerURL: server}}).noSilent.Load() {
		t.Error("a finding older than silentRetry still holds")
	}
}

// The owner is told from the room's list. The name the bridge keeps for
// its instructions is the owner's id when the server did not answer at
// the start, and no message names an id.
func TestSilentTellsTheOwnerByTheRoomsList(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	b, s := silentBridge(t, &silentServer{knows: true, noUser: true}, Options{})
	if b.ownerName == "alex" {
		t.Fatal("the test is to run without the owner's name")
	}
	say(t, b, "room", "@api-4d5e6f 改好了，@alex 請看一下")
	if got := s.last(); startsSilent(got) {
		t.Errorf("a message that names the owner went out as %q", got)
	}
	say(t, b, "room", "@api-4d5e6f 請跑一次測試")
	if got := s.last(); !startsSilent(got) {
		t.Errorf("one agent to another went out as %q", got)
	}
}

func TestSilentCanBeTurnedOff(t *testing.T) {
	b, s := newSilentBridge(t, true, Options{NoSilent: true})
	say(t, b, "room", "@api-4d5e6f 請跑一次測試")
	if got := s.last(); got != "@api-4d5e6f 請跑一次測試" {
		t.Errorf("sent %q", got)
	}
}

func TestStartsSilent(t *testing.T) {
	for text, want := range map[string]bool{
		"@silent hello": true, "  @Silent\nhello": true, "@silent": true,
		"@silently done": false, "hello @silent": false, "@silent,": false, "": false,
		// What the server counts as a space: a full-width one, a carriage
		// return, a no-break space.
		"@silent\u3000@api-4d5e6f 好": true, "\u3000@silent\r\nhello": true, "@silent\u00a0hello": true,
	} {
		if got := startsSilent(text); got != want {
			t.Errorf("startsSilent(%q) = %v", text, got)
		}
	}
}
