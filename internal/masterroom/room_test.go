package masterroom

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/master"
)

const (
	owner   = "owner0000000000000000000000"
	me      = "master000000000000000000000"
	other   = "master111111111111111111111"
	channel = "room00000000000000000000000"
)

// fakeChat is the few routes the room uses. It keeps what was posted.
type fakeChat struct {
	mu      sync.Mutex
	posted  []map[string]any
	roots   map[string]string // post id -> author
	members int
}

func (f *fakeChat) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/posts":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			id := fmt.Sprintf("post%023d", len(f.posted))
			in["id"] = id
			f.posted = append(f.posted, in)
			f.roots[id] = me
			_ = json.NewEncoder(w).Encode(in)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/reactions":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("{}"))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v4/posts/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v4/posts/")
			author, ok := f.roots[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "user_id": author, "channel_id": channel})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/members"):
			var members []map[string]string
			for i := range f.members {
				members = append(members, map[string]string{"user_id": fmt.Sprint(i)})
			}
			_ = json.NewEncoder(w).Encode(members)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func (f *fakeChat) posts() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.posted...)
}

type woken struct {
	mu    sync.Mutex
	names []string
}

func (w *woken) list() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.names...)
}

func aRoom(t *testing.T, agents []master.Agent, members int) (*Room, *fakeChat, *woken) {
	t.Helper()
	fake := &fakeChat{roots: map[string]string{}, members: members}
	srv := httptest.NewServer(fake.handler(t))
	t.Cleanup(srv.Close)
	w := &woken{}
	r := New(Options{
		Host:      "office",
		StatePath: filepath.Join(t.TempDir(), "master-room.json"),
		Agents:    func(string, string) []master.Agent { return agents },
		Wake: func(_, _, name string) (string, string) {
			w.mu.Lock()
			w.names = append(w.names, name)
			w.mu.Unlock()
			return master.Online, ""
		},
		Log: func(string) {},
	})
	client := &chat.Client{ServerURL: srv.URL}
	client.SetToken("t")
	r.client, r.server, r.channel = client, srv.URL, channel
	r.member = chat.Member{UserID: me, OwnerID: owner, Codename: "office-a1b2c3"}
	r.selectRoom()
	return r, fake, w
}

func ownerPost(id, message, root string) *chat.Post {
	return &chat.Post{ID: id, UserID: owner, ChannelID: channel, Message: message, RootID: root, CreateAt: time.Now().UnixMilli()}
}

func pressed(id, question string, option int) *chat.Post {
	post := ownerPost(id, "Bring back", question)
	post.Props = map[string]any{"agentcrew": map[string]any{"answer": map[string]any{
		"post_id": question, "selected": []any{float64(option)},
	}}}
	return post
}

func options(post map[string]any) []any {
	props, _ := post["props"].(map[string]any)
	crew, _ := props["agentcrew"].(map[string]any)
	ask, _ := crew["ask"].(map[string]any)
	opts, _ := ask["options"].([]any)
	return opts
}

var someAgents = []master.Agent{
	{Codename: "web-111111", CLI: "claude", Dir: "/work/u/web", State: master.StateOnline},
	{Codename: "api-222222", CLI: "codex", Dir: "/work/u/api", State: master.StateEnded},
	{Codename: "ops-333333", CLI: "grok", Dir: "/work/u/ops", State: master.StateEnded},
}

func TestTheOwnerBringsASessionBackWithAButton(t *testing.T) {
	r, fake, w := aRoom(t, someAgents, 3)
	ctx := context.Background()

	r.consider(ctx, ownerPost("ask00000000000000000000000", "hi", ""), false)
	posts := fake.posts()
	if len(posts) != 1 {
		t.Fatalf("one menu expected, got %d posts", len(posts))
	}
	// Only the ended ones get a button, and the last button shows the list again.
	if got := options(posts[0]); len(got) != 3 || !strings.Contains(fmt.Sprint(got[0]), "api-222222") || !strings.Contains(fmt.Sprint(got[1]), "ops-333333") {
		t.Fatalf("buttons = %v", got)
	}
	menuID := posts[0]["id"].(string)

	r.consider(ctx, pressed("ans00000000000000000000000", menuID, 1), false)
	if got := w.list(); len(got) != 1 || got[0] != "ops-333333" {
		t.Fatalf("woken = %v, want ops-333333", got)
	}
	posts = fake.posts()
	answer := posts[len(posts)-1]
	if answer["root_id"] != menuID || !strings.Contains(answer["message"].(string), "back online") {
		t.Fatalf("the outcome goes in the menu's thread: %v", answer)
	}

	// The same menu cannot be used twice: the server allows one answer.
	r.consider(ctx, pressed("ans11111111111111111111111", menuID, 0), false)
	if got := w.list(); len(got) != 1 {
		t.Fatalf("a used menu woke %v", got)
	}
}

func TestOnlyTheOwnersPostsAreActedOn(t *testing.T) {
	r, fake, w := aRoom(t, someAgents, 3)
	ctx := context.Background()
	r.consider(ctx, ownerPost("ask00000000000000000000000", "hi", ""), false)
	menuID := fake.posts()[0]["id"].(string)

	// Another AgentMaster, and a post that claims to answer without being
	// the owner's, are ignored.
	byOther := pressed("ans00000000000000000000000", menuID, 0)
	byOther.UserID = other
	r.consider(ctx, byOther, false)
	typed := ownerPost("say00000000000000000000000", "api-222222", "")
	typed.UserID = other
	r.consider(ctx, typed, false)
	if got := w.list(); len(got) != 0 {
		t.Fatalf("woken for someone else: %v", got)
	}
	if n := len(fake.posts()); n != 1 {
		t.Fatalf("answered someone else: %d posts", n)
	}
	// A question of another AgentMaster's is not this one's to act on.
	r.consider(ctx, pressed("ans11111111111111111111111", "elsewhere00000000000000000", 0), false)
	if got := w.list(); len(got) != 0 {
		t.Fatalf("woken for another's question: %v", got)
	}
}

func TestInABigRoomTheOwnerNamesTheAgentMaster(t *testing.T) {
	r, fake, w := aRoom(t, someAgents, 20)
	ctx := context.Background()
	r.consider(ctx, ownerPost("say00000000000000000000000", "list please", ""), false)
	if n := len(fake.posts()); n != 0 {
		t.Fatalf("every AgentMaster of a big room answered: %d posts", n)
	}
	r.consider(ctx, ownerPost("say11111111111111111111111", "@office-a1b2c3 api-222222", ""), false)
	if got := w.list(); len(got) != 1 || got[0] != "api-222222" {
		t.Fatalf("a named AgentMaster and a codename: woken %v", got)
	}
	// Another AgentMaster named: not this one's.
	r.consider(ctx, ownerPost("say22222222222222222222222", "@home-d4e5f6 hi", ""), false)
	if n := len(fake.posts()); n != 1 {
		t.Fatalf("answered a message for another AgentMaster: %d posts", n)
	}
}

func TestALateRequestIsNotCarriedOut(t *testing.T) {
	r, fake, w := aRoom(t, someAgents, 3)
	ctx := context.Background()
	r.consider(ctx, ownerPost("ask00000000000000000000000", "hi", ""), false)
	menuID := fake.posts()[0]["id"].(string)
	r.consider(ctx, pressed("ans00000000000000000000000", menuID, 0), true)
	if got := w.list(); len(got) != 0 {
		t.Fatalf("a late request woke %v", got)
	}
	posts := fake.posts()
	if !strings.Contains(posts[len(posts)-1]["message"].(string), "nothing was done") {
		t.Fatalf("the owner is not told: %v", posts[len(posts)-1])
	}
}

func TestNothingToBringBackHasNoButtons(t *testing.T) {
	r, fake, _ := aRoom(t, someAgents[:1], 3)
	r.consider(context.Background(), ownerPost("ask00000000000000000000000", "hi", ""), false)
	posts := fake.posts()
	if len(posts) != 1 || posts[0]["props"] != nil {
		t.Fatalf("a list without anything to press should have no buttons: %v", posts)
	}
}

func TestAMenuOffersAtMostSevenSessions(t *testing.T) {
	var many []master.Agent
	for i := range 12 {
		many = append(many, master.Agent{Codename: fmt.Sprintf("s%d-000000", i), CLI: "codex", State: master.StateEnded})
	}
	r, fake, _ := aRoom(t, many, 3)
	r.consider(context.Background(), ownerPost("ask00000000000000000000000", "hi", ""), false)
	if got := options(fake.posts()[0]); len(got) != buttons+1 {
		t.Fatalf("%d buttons, want %d", len(got), buttons+1)
	}
}

func TestRoomHistoryIsScopedAndExcludesRequestsBeforeJoining(t *testing.T) {
	r, _, w := aRoom(t, someAgents, 3)
	prev := ownerPost("before", "api-222222", "")
	prev.CreateAt = r.current.Joined - 1
	r.consider(t.Context(), prev, false)
	if len(w.list()) != 0 {
		t.Fatal("acted before joining")
	}
	r.current.Menus = []menu{{PostID: "first", Actions: []string{"api-222222"}}}
	p := ownerPost("saved", "hi", "")
	if !r.first(p) {
		t.Fatal("missed request")
	}
	server := r.server
	for _, change := range []func(){func() { r.server = "https://other.example" }, func() { r.server = server; r.channel = "another" }, func() { r.channel = channel; r.member.OwnerID = "another" }} {
		change()
		if !r.selectRoom() || len(r.current.Menus) != 0 || len(r.current.Recent) != 0 {
			t.Fatal("inherited a different room")
		}
		r.current.Cursor += 100000
		r.save()
	}
	restored := New(r.opt)
	restored.server, restored.channel, restored.member.OwnerID = server, channel, owner
	if restored.selectRoom() || restored.current.Cursor != p.CreateAt || restored.first(p) || restored.first(prev) {
		t.Fatal("lost cursor on reconnect")
	}
	if _, ok := restored.takeMenu("first"); !ok {
		t.Fatal("lost button on reconnect")
	}
	if out := restored.outcome("api-222222", master.Failed, "private output"); strings.Contains(out, "private output") {
		t.Fatal(out)
	}
}

func TestMasterKeySurvivesOldServerAndRotatesOnUpgrade(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	keys := make(chan string, 5)
	joined := make(chan bool, 3)
	var upgraded atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/master_room") {
			joined <- true
			http.NotFound(w, req)
			return
		}
		var in map[string]string
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			t.Error(err)
			return
		}
		keys <- in["session_key"]
		kind := ""
		if upgraded.Load() {
			if in["session_key"] == "legacy" {
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, `{"id":"app.agentcrew.session.kind_mismatch.app_error"}`)
				return
			}
			kind = chat.KindMaster
		}
		_ = json.NewEncoder(w).Encode(chat.Session{SessionToken: "token", Member: chat.Member{Kind: kind, OwnerID: owner, UserID: me}})
	}))
	defer srv.Close()
	r := New(Options{StatePath: filepath.Join(t.TempDir(), "state.json"), Log: func(string) {}, Config: func() (config.Config, error) { return config.Config{ServerURL: srv.URL, Token: "test"}, nil }})
	r.state.SessionKey = "legacy"
	r.session(t.Context(), r.login(), func() bool { return true }, time.Second)
	if len(joined) != 0 || len(keys) != 1 || <-keys != "legacy" {
		t.Fatal("used an ordinary member")
	}
	upgraded.Store(true)
	r.session(t.Context(), r.login(), func() bool { return true }, time.Second)
	if len(keys) != 2 || <-keys != "legacy" || len(joined) != 1 {
		t.Fatal("did not retry the permanent conflict")
	}
	newKey := <-keys
	if newKey == "legacy" || newKey == "" || New(r.opt).state.Keys[srv.URL] != newKey {
		t.Fatal("replacement key not persisted")
	}
}

// Hold the REST response while the websocket sends a newer request.
// An interrupted catch-up must not let the live request advance the cursor.
func TestRoomBuffersLivePostsDuringCatchUp(t *testing.T) {
	for _, interrupted := range []bool{true, false} {
		t.Run(fmt.Sprint(interrupted), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			r, fake, _ := aRoom(t, someAgents, 3)
			old := ownerPost("old", "@office-a1b2c3 api-222222", "")
			old.CreateAt -= 60000
			live := ownerPost("live", "@office-a1b2c3 ops-333333", "")
			r.current.Joined = old.CreateAt - 1
			r.current.Cursor = r.current.Joined
			fetching := make(chan struct{})
			sent := make(chan struct{})
			release := make(chan struct{})
			woke := make(chan string, 3)
			r.opt.Wake = func(_, id, name string) (string, string) {
				if id != owner {
					t.Error("wrong owner")
				}
				woke <- name
				return master.Online, ""
			}
			var upgrade websocket.Upgrader
			fallback := fake.handler(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch {
				case strings.HasSuffix(req.URL.Path, "/websocket"):
					c, err := upgrade.Upgrade(w, req, nil)
					if err != nil {
						t.Error(err)
						return
					}
					defer c.Close()
					if _, _, err := c.ReadMessage(); err != nil {
						return
					}
					_ = c.WriteJSON(map[string]string{"event": "hello"})
					select {
					case <-fetching:
					case <-ctx.Done():
						return
					}
					data, _ := json.Marshal(live)
					_ = c.WriteJSON(map[string]any{"event": "posted", "broadcast": map[string]string{"channel_id": channel}, "data": map[string]string{"post": string(data)}})
					close(sent)
					if !interrupted {
						<-ctx.Done()
					}
				case req.Method == "GET" && strings.HasSuffix(req.URL.Path, "/posts"):
					close(fetching)
					select {
					case <-release:
					case <-req.Context().Done():
						return
					case <-ctx.Done():
						return
					}
					_ = json.NewEncoder(w).Encode(chat.PostList{Posts: map[string]*chat.Post{old.ID: old}})
				default:
					fallback.ServeHTTP(w, req)
				}
			}))
			defer srv.Close()
			defer cancel()
			r.server = srv.URL
			r.client = &chat.Client{ServerURL: srv.URL}
			done := make(chan struct{})
			go func() { defer close(done); _ = r.listen(ctx) }()
			select {
			case <-sent:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if !interrupted {
				close(release)
				for _, want := range []string{"api-222222", "ops-333333"} {
					select {
					case name := <-woke:
						if name != want {
							t.Fatalf("got %s before %s", name, want)
						}
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
				}
				cancel()
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("listener did not stop")
			}
			if interrupted && (r.current.Cursor != old.CreateAt-1 || len(woke) != 0) {
				t.Fatal("advanced past the gap")
			}
		})
	}
}

func TestRoomDoesNotPostWorkingDirectoriesOrTerminalOutput(t *testing.T) {
	r, _, _ := aRoom(t, someAgents, 2)
	text, _ := r.menu(r.server)
	if strings.Contains(text, "/work/") {
		t.Fatal(text)
	}
	if msg := r.outcome("web-111111", master.Failed, "/private/cli output"); strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
}

func TestLoginChangePreventsWake(t *testing.T) {
	r, _, w := aRoom(t, someAgents, 2)
	r.sameLogin = func() bool { return false }
	r.consider(t.Context(), ownerPost("request", "@office-a1b2c3 api-222222", ""), false)
	if got := w.list(); len(got) != 0 {
		t.Fatal(got)
	}
}
