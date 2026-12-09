package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
)

func TestFirstGreetingInOwnerDM(t *testing.T) {
	for _, mode := range []string{"fresh", "post rejected", "reply lost", "reply lost, then another language", "legacy session"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			attempts := 0
			posts := map[string]*chat.Post{}
			member := chat.Member{UserID: "bot", OwnerID: "token-owner", Codename: "event-9k3fq2", CreateAt: 1}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v4/agentcrew/sessions":
					_ = json.NewEncoder(w).Encode(chat.Session{SessionToken: "bot-session", Member: member})
				case "/api/v4/users/token-owner":
					fmt.Fprint(w, `{"username":"owner"}`)
				case "/api/v4/channels/direct":
					var members []string
					_ = json.NewDecoder(r.Body).Decode(&members)
					if !slices.Equal(members, []string{"bot", "token-owner"}) {
						t.Errorf("wrong DM participants: %v", members)
					}
					fmt.Fprint(w, `{"id":"owner-dm"}`)
				case "/api/v4/users/me/channels":
					fmt.Fprint(w, `[{"id":"owner-dm","type":"D"}]`)
				case "/api/v4/channels/owner-dm/posts":
					_ = json.NewEncoder(w).Encode(chat.PostList{Posts: posts})
				case "/api/v4/posts":
					attempts++
					var in map[string]string
					_ = json.NewDecoder(r.Body).Decode(&in)
					if in["channel_id"] != "owner-dm" || !strings.Contains(in["message"], member.Codename) ||
						in["pending_post_id"] == "" || r.Header.Get("Authorization") != "Bearer bot-session" {
						t.Errorf("wrong greeting or sender: %v", in)
					}
					if attempts == 1 && mode == "post rejected" {
						http.Error(w, "retry", http.StatusServiceUnavailable)
						return
					}
					id := fmt.Sprint(attempts)
					posts[id] = &chat.Post{ID: id, ChannelID: "owner-dm", UserID: "bot", Message: in["message"]}
					if attempts == 1 && strings.HasPrefix(mode, "reply lost") {
						fmt.Fprint(w, "{")
						return
					}
					_ = json.NewEncoder(w).Encode(posts[id])
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			opt := Options{Config: config.Config{ServerURL: srv.URL}, SessionKey: "same-session", Push: func(string, map[string]string) error {
				t.Error("an outgoing greeting woke the agent")
				return nil
			}}
			if mode == "legacy session" {
				if err := config.WriteJSON(statePath(srv.URL, opt.SessionKey), map[string]int64{"started_at": 1}); err != nil {
					t.Fatal(err)
				}
			}
			ctx := context.Background()
			t.Cleanup(func() { i18n.Use(i18n.Source) })
			for run := range 3 {
				// The greeting that is on the page was said in the language
				// of the run before: an upgrade, or another locale.
				if mode == "reply lost, then another language" {
					i18n.Use([]string{"zh", "ja", "en"}[run])
				}
				b := New(opt)
				if err := b.signIn(ctx, false); err != nil {
					t.Fatal(err)
				}
				b.catchUp(ctx)
				b.catchUp(ctx)
			}
			wantAttempts, wantPosts := 1, 1
			switch mode {
			case "legacy session":
				wantAttempts, wantPosts = 0, 0
			case "post rejected":
				wantAttempts = 2
			}
			if attempts != wantAttempts || len(posts) != wantPosts {
				t.Fatalf("attempts=%d posts=%d; want %d, %d", attempts, len(posts), wantAttempts, wantPosts)
			}
		})
	}
}
