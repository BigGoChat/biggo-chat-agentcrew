package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/gorilla/websocket"
)

func TestCatchUpRetriesWithoutSkippingOrBlockingOtherChannels(t *testing.T) {
	for _, fail := range []string{"channels", "posts"} {
		t.Run(fail, func(t *testing.T) {
			b, server := newAskBridge(t)
			b.state.GreetingMember = "bot"
			b.noReceipts = true
			b.catching = true
			old := &chat.Post{ID: "old", ChannelID: "owner-dm", UserID: "owner", CreateAt: b.state.StartedAt, Message: "old"}
			next := &chat.Post{ID: "next", ChannelID: old.ChannelID, UserID: "owner", CreateAt: old.CreateAt + 2*cursorSlack, Message: "next"}
			b.incoming(t.Context(), heldPost{"posted", next, "D"})
			var failed atomic.Bool
			var healthy atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if (fail == "channels" && r.URL.Path == "/api/v4/users/me/channels" ||
					fail == "posts" && r.URL.Path == "/api/v4/channels/owner-dm/posts") && !failed.Swap(true) {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				switch r.URL.Path {
				case "/api/v4/users/me/channels":
					fmt.Fprint(w, `[{"id":"owner-dm","type":"D"},{"id":"room","type":"G"}]`)
				case "/api/v4/channels/room/posts":
					healthy.Add(1)
					fmt.Fprint(w, "{}")
				case "/api/v4/channels/owner-dm/posts":
					if r.URL.Query().Get("since") != strconv.FormatInt(old.CreateAt-1, 10) {
						t.Error("live event moved the cursor during retry")
					}
					if fail == "posts" && healthy.Load() != 1 {
						t.Error("other channel blocked by retry")
					}
					_ = json.NewEncoder(w).Encode(chat.PostList{Posts: map[string]*chat.Post{"old": old, "next": next}})
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			b.client.ServerURL = srv.URL
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			b.catchUp(ctx)
			if healthy.Load() != 1 || !slices.Equal(server.pushed, []string{"old", "next"}) {
				t.Fatalf("healthy reads=%d, delivered=%q", healthy.Load(), server.pushed)
			}
		})
	}
}

func TestReconnectDuringHistoryRead(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	ask := (&askServer{}).handler(t)
	events := make(chan string, 16)
	var sockets, reads atomic.Int32
	reading := make(chan struct{})
	var old, live *chat.Post
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/websocket":
			upgrader := websocket.Upgrader{}
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
			_ = conn.WriteJSON(map[string]string{"event": "hello"})
			if sockets.Add(1) == 1 {
				select {
				case <-reading:
				case <-ctx.Done():
					return
				}
				// Close the socket just after a live event, with the
				// history response still outstanding.
				data, _ := json.Marshal(live)
				if err := conn.WriteJSON(map[string]any{"event": "posted", "data": map[string]string{"post": string(data), "channel_type": "D"}}); err != nil {
					t.Error(err)
				}
				return
			}
			_, _, _ = conn.ReadMessage()
		case "/api/v4/users/me/channels":
			fmt.Fprint(w, `[{"id":"owner-dm","type":"D"}]`)
		case "/api/v4/channels/owner-dm/posts":
			if reads.Add(1) == 1 {
				close(reading)
				<-r.Context().Done()
				return
			}
			_ = json.NewEncoder(w).Encode(chat.PostList{Posts: map[string]*chat.Post{"offline": old, "live": live}})
		default:
			ask.ServeHTTP(w, r)
		}
	}))
	defer srv.Close()
	b := New(Options{Config: config.Config{ServerURL: srv.URL}, SessionKey: "k",
		Connection: func(online bool) { events <- strconv.FormatBool(online) },
		Push:       func(content string, _ map[string]string) error { events <- content; return nil },
	})
	old = &chat.Post{ID: "offline", ChannelID: "owner-dm", UserID: "owner", CreateAt: b.state.StartedAt, Message: "offline"}
	live = &chat.Post{ID: "live", ChannelID: old.ChannelID, UserID: "owner", CreateAt: old.CreateAt + 2*cursorSlack, Message: "live"}
	b.state.GreetingMember = "bot"
	b.noReceipts = true
	done := make(chan struct{})
	go func() { defer close(done); b.Run(ctx) }()
	defer func() { cancel(); <-done }()
	for _, want := range []string{"true", "false", "true", "offline", "live"} {
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("waiting for %q", want)
		}
	}
}

func TestCatchUpDropsEventsForDepartedRoom(t *testing.T) {
	b, server := newAskBridge(t)
	b.state.GreetingMember = "bot"
	b.catching = true
	b.incoming(t.Context(), heldPost{"posted", &chat.Post{ID: "message", ChannelID: "room", UserID: "owner", CreateAt: b.state.StartedAt, Message: "@web-1a2b3c old"}, "G"})
	var lists atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/users/me/channels":
			if lists.Add(1) == 1 {
				fmt.Fprint(w, `[{"id":"room","type":"G"}]`)
			} else {
				fmt.Fprint(w, "[]")
			}
		case "/api/v4/channels/room/posts":
			w.WriteHeader(http.StatusForbidden)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	b.client.ServerURL = srv.URL
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	b.catchUp(ctx)
	if ctx.Err() != nil || lists.Load() != 2 || len(server.pushed) != 0 || len(b.held) != 0 || len(b.backlog) != 0 {
		t.Fatalf("membership checks=%d, delivered=%q, queued=%d, pending=%d", lists.Load(), server.pushed, len(b.held), len(b.backlog))
	}
}
