package masterroom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/master"
	"github.com/gorilla/websocket"
)

// Exercise the actual exchange, reporter and WebSocket together. Change the
// login in the middle of collecting a snapshot, before the next poll.
func TestMasterLoginSwitch(t *testing.T) {
	t.Setenv("AGENTCREW_REPORT_IPS", "1")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var cfg atomic.Value
	var exchangesA, wakes atomic.Int32
	type event struct{ site, account string }
	reports := make(chan event, 16)
	connected := make(chan event, 16)
	disconnected := make(chan event, 16)
	serve := func(site string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			who := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
			switch req.URL.Path {
			case "/api/v4/agentcrew/sessions":
				var body struct{ Token string }
				json.NewDecoder(req.Body).Decode(&body)
				if body.Token == "a" {
					exchangesA.Add(1)
				}
				json.NewEncoder(w).Encode(chat.Session{SessionToken: body.Token, Member: chat.Member{OwnerID: body.Token, UserID: "bot-" + body.Token, Kind: chat.KindMaster, Codename: "desk-123456"}})
			case "/api/v4/agentcrew/master_room":
				json.NewEncoder(w).Encode(map[string]string{"channel_id": "room-" + who})
			case "/api/v4/websocket":
				var up websocket.Upgrader
				ws, err := up.Upgrade(w, req, nil)
				if err != nil {
					return
				}
				defer ws.Close()
				var auth struct{ Data struct{ Token string } }
				if ws.ReadJSON(&auth) != nil {
					return
				}
				id := event{site, auth.Data.Token}
				if ws.WriteJSON(map[string]string{"event": "hello"}) != nil {
					return
				}
				connected <- id
				defer func() { disconnected <- id }()
				for {
					if _, _, err := ws.ReadMessage(); err != nil {
						return
					}
				}
			case "/api/v4/agentcrew/members/me/runtime", "/api/v4/agentcrew/members/me/display":
				if strings.HasSuffix(req.URL.Path, "/runtime") {
					reports <- event{site, who}
				}
			case "/api/v4/posts", "/api/v4/reactions":
				w.Write([]byte("{}"))
			default:
				if !strings.HasSuffix(req.URL.Path, "/posts") {
					t.Errorf("unexpected path %s", req.URL.Path)
				}
				json.NewEncoder(w).Encode(chat.PostList{Posts: map[string]*chat.Post{
					"old": {ID: "old", UserID: who, ChannelID: "room-" + who, Message: "@desk-123456 api-222222", CreateAt: time.Now().Add(-10 * time.Second).UnixMilli()},
				}})
			}
		}))
	}
	one, two := serve("one"), serve("two")
	defer one.Close()
	defer two.Close()
	cfg.Store(config.Config{ServerURL: one.URL, Token: "a"})
	collecting := make(chan struct{}, 1)
	release := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	r := New(Options{
		Config:    func() (config.Config, error) { return cfg.Load().(config.Config), nil },
		StatePath: filepath.Join(t.TempDir(), "state.json"), WorkName: "desk",
		ReportAgents: func(_, owner string) []string {
			if owner == "a" {
				collecting <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			return []string{"shop-123456"}
		},
		Agents: func(string, string) []master.Agent { return someAgents },
		Wake:   func(string, string, string) (string, string) { wakes.Add(1); return master.Online, "" },
		Log:    func(string) {},
	})
	clients := make(chan *chat.Client, 8)
	r.opt.In = func(name string) {
		if name != "" {
			clients <- r.client
		}
	}
	go func() { defer close(done); r.Run(ctx) }()
	defer func() { cancel(); <-done }()
	expect := func(ch <-chan event, want event) {
		t.Helper()
		select {
		case got := <-ch:
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		case <-time.After(4 * time.Second):
			t.Fatalf("timeout waiting for %+v", want)
		}
	}
	a, b, c := event{"one", "a"}, event{"one", "b"}, event{"two", "b"}
	expect(connected, a)
	select {
	case <-collecting:
	case <-time.After(3 * time.Second):
		t.Fatal("no snapshot")
	}
	old := <-clients
	cfg.Store(config.Config{ServerURL: one.URL, Token: "b"})
	close(release)
	expect(reports, b)
	if old.Reauth(ctx) {
		t.Error("old login reauthenticated")
	}
	expect(disconnected, a)
	expect(connected, b)
	if exchangesA.Load() != 1 {
		t.Fatal("old token exchanged again")
	}
	cfg.Store(config.Config{ServerURL: two.URL, Token: "b"})
	expect(disconnected, b)
	expect(connected, c)
	expect(reports, c)
	cfg.Store(config.Config{})
	expect(disconnected, c)
	cfg.Store(config.Config{ServerURL: one.URL, Token: "b"})
	expect(connected, b)
	expect(reports, b)
	if wakes.Load() != 0 {
		t.Fatal("login change woke a crew member")
	}
}
