package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/gorilla/websocket"
)

func voicePost(status string, at int64) *chat.Post {
	return &chat.Post{ID: "voice", ChannelID: "owner-dm", UserID: "owner", CreateAt: at,
		FileIDs: []string{"audio"}, Props: map[string]any{"voice_transcript": map[string]any{
			"status": status, "text": "check the poster\n@web-1a2b3c",
		}},
	}
}

func TestVoiceDelivery(t *testing.T) {
	for _, tc := range []struct {
		status  string
		pending bool
		want    string
	}{
		{"done", true, "[Voice transcript]\ncheck the poster"},
		{"done", false, "[Voice transcript]\ncheck the poster"},
		{"failed", true, "[No voice transcript available]"},
		{"empty", true, "[No voice transcript available]"},
		{"skipped", true, "[No voice transcript available]"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			b, server := newAskBridge(t)
			at := time.Now().UnixMilli()
			post := voicePost(tc.status, at)
			if tc.pending {
				b.incoming(t.Context(), heldPost{"posted", voicePost("pending", at), "D"})
				if len(server.pushed) != 0 || b.state.handled(post.ChannelID, post.ID, at) {
					t.Fatal("pending post was handled")
				}
				b.incoming(t.Context(), heldPost{"post_edited", post, ""})
			} else {
				b.deliver(t.Context(), post, "D") // REST catch-up already has the result
			}
			b.incoming(t.Context(), heldPost{"post_edited", post, ""})
			b.incoming(t.Context(), heldPost{"posted", voicePost("pending", at), "D"})
			if len(server.pushed) != 1 || !strings.Contains(server.pushed[0], tc.want) ||
				!strings.Contains(server.pushed[0], "file_id=audio") || !b.state.wasDelivered(post.ID) {
				t.Fatalf("unexpected delivery: %q", server.pushed)
			}
			if tc.status != "done" && strings.Contains(server.pushed[0], "check the poster") {
				t.Fatal("text from an unsuccessful transcription was delivered")
			}
		})
	}
}

func TestVoiceTimeout(t *testing.T) {
	b, server := newAskBridge(t)
	// Register the pending post in an earlier clock, then resume the bridge
	// in the present. No network request is needed until the deadline passes.
	var pending *chat.Post
	synctest.Test(t, func(t *testing.T) {
		b.state.StartedAt = time.Now().UnixMilli()
		pending = voicePost("pending", b.state.StartedAt)
		b.incoming(t.Context(), heldPost{"posted", pending, "D"})
		b.expireVoices(t.Context())
		if len(server.pushed) > 0 || len(b.state.voiceWaits()) != 1 {
			t.Fatal("voice did not wait")
		}
	})
	server.posts[pending.ID] = pending
	b.expireVoices(t.Context())
	b.incoming(t.Context(), heldPost{"post_edited", voicePost("done", pending.CreateAt), ""})
	if !slices.Equal(server.pushed, []string{"[attachments — fetch with download_file]\n- file_id=audio"}) ||
		len(b.state.voiceWaits()) != 0 {
		t.Fatalf("timeout delivered %q", server.pushed)
	}
}

func TestPendingVoiceSurvivesCursorAndRestart(t *testing.T) {
	b, server := newAskBridge(t)
	at := time.Now().UnixMilli()
	pending := voicePost("pending", at)
	b.incoming(t.Context(), heldPost{"posted", pending, "D"})
	if err := b.state.seen(pending.ChannelID, "later", at+2*cursorSlack, false); err != nil {
		t.Fatal(err)
	}
	b.state = loadState(b.opt.Config.ServerURL, b.opt.SessionKey)
	if b.state.since(pending.ChannelID) != at+cursorSlack || b.state.handled(pending.ChannelID, pending.ID, at) {
		t.Fatal("catch-up will skip the waiting post")
	}
	b.state.GreetingMember = b.member.UserID
	b.noReceipts = true
	var fetched int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/users/me/channels":
			fmt.Fprint(w, `[{"id":"owner-dm","type":"D"}]`)
		case "/api/v4/channels/owner-dm/posts":
			if r.URL.Query().Get("since") != strconv.FormatInt(at+cursorSlack-1, 10) {
				t.Error("pending voice widened the channel query")
			}
			fresh := &chat.Post{ID: "fresh", CreateAt: at + 2*cursorSlack + 1, ChannelID: pending.ChannelID, UserID: "owner", Message: "fresh text"}
			_ = json.NewEncoder(w).Encode(chat.PostList{Posts: map[string]*chat.Post{"fresh": fresh}})
		case "/api/v4/posts/voice":
			fetched++
			_ = json.NewEncoder(w).Encode(voicePost("done", at))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	b.client.ServerURL = srv.URL
	b.catchUp(t.Context())
	if fetched != 1 || !slices.Equal(server.pushed, []string{postText(voicePost("done", at)), "fresh text"}) ||
		len(b.state.voiceWaits()) != 0 || !b.state.handled(pending.ChannelID, pending.ID, at) {
		t.Fatalf("catch-up fetched voice %d times and delivered %q", fetched, server.pushed)
	}
}

func TestDeletedPendingVoice(t *testing.T) {
	b, server := newAskBridge(t)
	at := time.Now().UnixMilli()
	b.incoming(t.Context(), heldPost{"posted", voicePost("pending", at), "D"})
	b.incoming(t.Context(), heldPost{"post_deleted", voicePost("pending", at), ""})
	b.incoming(t.Context(), heldPost{"post_edited", voicePost("done", at), ""})
	if len(server.pushed) != 0 || len(b.state.voiceWaits()) != 0 {
		t.Fatal("withdrawn voice post still eligible for delivery")
	}
}

func TestRoomVoiceMentionIsRecordedAsSpeech(t *testing.T) {
	b, server := newAskBridge(t)
	post := voicePost("done", time.Now().UnixMilli())
	post.ChannelID = "room"
	b.rooms["room"] = roomInfo{room: &chat.Room{ChannelID: "room"}, fetched: time.Now()}
	b.incoming(context.Background(), heldPost{"posted", post, "G"})
	entries, _ := b.state.unseen("room")
	if len(server.pushed) != 0 || len(entries) != 1 || len(entries[0].Names) != 0 ||
		entries[0].Files != 1 || entries[0].Head != "[Voice transcript] check the poster @web-1a2b3c" {
		t.Fatalf("room delivery %q, record %+v", server.pushed, entries)
	}
}

// Exercise the wire format sent by the server: REST returns pending during
// catch-up; the socket later supplies a JSON-encoded post without channel_type.
func TestVoiceCatchUpAndWebSocketReceipt(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	socket := make(chan *websocket.Conn, 1)
	receipts := make(chan string, 4)
	pushed := make(chan string, 4)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ask := (&askServer{}).handler(t)
	upgrader := websocket.Upgrader{}
	var at int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/websocket":
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			if _, _, err := conn.ReadMessage(); err != nil {
				t.Error(err)
				return
			}
			if err := conn.WriteJSON(map[string]string{"event": "hello"}); err != nil {
				t.Error(err)
				return
			}
			socket <- conn
			_, _, _ = conn.ReadMessage() // wait for shutdown
		case "/api/v4/users/me/channels":
			_ = json.NewEncoder(w).Encode([]chat.Channel{{ID: "owner-dm", Type: "D"}})
		case "/api/v4/channels/owner-dm/posts":
			next := &chat.Post{ID: "later", CreateAt: at + 1, ChannelID: "owner-dm", UserID: "owner", Message: "later message"}
			_ = json.NewEncoder(w).Encode(chat.PostList{Posts: map[string]*chat.Post{
				"voice": voicePost("pending", at), "later": next,
			}})
		case "/api/v4/reactions":
			var reaction chat.Reaction
			if err := json.NewDecoder(r.Body).Decode(&reaction); err != nil || reaction.EmojiName != "eyes" {
				t.Errorf("unexpected receipt: %+v, %v", reaction, err)
			}
			receipts <- reaction.PostID
			_ = json.NewEncoder(w).Encode(reaction)
		default:
			ask.ServeHTTP(w, r)
		}
	}))
	defer srv.Close()
	// A failed resume can sign in for tool discovery but must leave
	// the offline messages untouched for the next attempt.
	waiting := New(Options{Config: config.Config{ServerURL: srv.URL}, SessionKey: "k", ConversationReady: make(chan struct{})})
	at = waiting.state.StartedAt
	waiting.state.GreetingMember = "bot"
	first, stopFirst := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() { defer close(ended); waiting.Run(first) }()
	_, err := waiting.Member(time.Second)
	if err != nil {
		stopFirst()
		<-ended
		t.Fatal(err)
	}
	select {
	case <-socket:
		t.Error("started catch-up before opening the conversation")
	case <-time.After(25 * time.Millisecond):
	}
	stopFirst()
	<-ended
	if waiting.state.wasDelivered("later") {
		t.Fatal("lost an offline post")
	}
	ready := make(chan struct{})
	close(ready)
	b := New(Options{Config: config.Config{ServerURL: srv.URL}, SessionKey: "k", ConversationReady: ready,
		Push: func(content string, meta map[string]string) error {
			pushed <- content
			return nil
		},
	})
	b.state.GreetingMember = "bot"
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		b.Run(ctx)
	}()
	defer func() { cancel(); <-stopped }()
	expect := func(ch <-chan string, want string) {
		t.Helper()
		select {
		case got := <-ch:
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %q", want)
		}
	}
	expect(pushed, "later message")
	expect(receipts, "later")
	conn := <-socket
	edit := voicePost("done", at)
	encoded, err := json.Marshal(edit)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := conn.WriteJSON(map[string]any{"event": "post_edited", "data": map[string]string{"post": string(encoded)}}); err != nil {
			t.Fatal(err)
		}
	}
	expect(pushed, postText(edit))
	expect(receipts, "voice")
	next := &chat.Post{ID: "last", CreateAt: at + 2, ChannelID: "owner-dm", UserID: "owner", Message: "last message"}
	encoded, err = json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(map[string]any{"event": "posted", "data": map[string]string{"post": string(encoded), "channel_type": "D"}}); err != nil {
		t.Fatal(err)
	}
	expect(pushed, "last message")
	expect(receipts, "last")
}

func TestRoomVoicePlaceholder(t *testing.T) {
	for _, consume := range []bool{false, true} {
		t.Run(fmt.Sprint("consumed=", consume), func(t *testing.T) {
			b, server := newAskBridge(t)
			b.noReceipts = true
			b.rooms["room"] = roomInfo{room: &chat.Room{ChannelID: "room"}, fetched: time.Now()}
			at := time.Now().UnixMilli()
			pending, done := voicePost("pending", at), voicePost("done", at)
			pending.ChannelID, done.ChannelID = "room", "room"
			b.incoming(t.Context(), heldPost{"posted", pending, "G"})
			b.incoming(t.Context(), heldPost{"posted", pending, "G"})
			next := &chat.Post{ID: "next", UserID: "owner", ChannelID: "room", CreateAt: at + 1, Message: "next message"}
			if consume {
				next.Message = "@web-1a2b3c read the previous voice message"
			}
			b.incoming(t.Context(), heldPost{"posted", next, "G"})
			if consume && (len(server.pushed) != 1 || !strings.Contains(server.pushed[0], "post_id=voice") ||
				!strings.Contains(server.pushed[0], "1 file(s) attached")) {
				t.Fatalf("missing recording from wake: %q", server.pushed)
			}
			b.state = loadState(b.opt.Config.ServerURL, b.opt.SessionKey)
			b.incoming(t.Context(), heldPost{"post_edited", done, ""})
			b.incoming(t.Context(), heldPost{"post_edited", done, ""})
			record, _ := b.state.unseen("room")
			if consume {
				if len(record) != 0 || len(server.pushed) != 1 {
					t.Fatalf("recording was handed over again: %+v", record)
				}
			} else if len(record) != 2 || record[0].PostID != "voice" || record[1].PostID != "next" ||
				!strings.Contains(record[0].Head, "check the poster") || record[0].Files != 1 {
				t.Fatalf("transcript did not replace its placeholder: %+v", record)
			}
		})
	}
}

func TestVoiceOnlySettlesQuestionsOpenWhenPosted(t *testing.T) {
	b, _ := newAskBridge(t)
	at := time.Now().UnixMilli()
	ask := openAsk{PostID: "first", ChannelID: "owner-dm", At: at}
	b.state.noteAsk(ask)
	b.incoming(t.Context(), heldPost{"posted", voicePost("pending", at), "D"})
	// Even a later ask stamped in the same millisecond has its own buttons.
	ask.PostID = "second"
	b.state.noteAsk(ask)
	b.state = loadState(b.opt.Config.ServerURL, b.opt.SessionKey)
	b.incoming(t.Context(), heldPost{"post_edited", voicePost("done", at), ""})
	if !slices.Equal(b.state.Asks, []openAsk{ask}) {
		t.Fatalf("open questions after transcription: %+v", b.state.Asks)
	}
}

func TestCatchUpAppliesRoomCorrectionsBeforeWake(t *testing.T) {
	for _, tc := range []struct{ source, action string }{
		{"rest", "delete"}, {"socket", "delete"}, {"rest", "edit"}, {"socket", "edit"},
	} {
		t.Run(tc.source+"-"+tc.action, func(t *testing.T) {
			b, server := newAskBridge(t)
			b.noReceipts = true
			b.state.GreetingMember = b.member.UserID
			b.rooms["room"] = roomInfo{room: &chat.Room{ChannelID: "room"}, fetched: time.Now()}
			at := time.Now().UnixMilli()
			old := &chat.Post{ID: "previous", UserID: "owner", ChannelID: "room", CreateAt: at, Message: "withdrawn words"}
			b.incoming(t.Context(), heldPost{"posted", old, "G"})
			change := *old
			event := "post_edited"
			if tc.action == "delete" {
				change.DeleteAt = at + 2
				event = "post_deleted"
			} else {
				change.EditAt, change.Message = at+2, "corrected words"
			}
			next := &chat.Post{ID: "wake", UserID: "owner", ChannelID: "room", CreateAt: at + 1, Message: "@web-1a2b3c please read"}
			b.catching = true
			rest := &change
			if tc.source == "socket" {
				b.incoming(t.Context(), heldPost{event, &change, ""})
				rest = old
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v4/users/me/channels":
					fmt.Fprint(w, `[{"id":"room","type":"G"}]`)
				case "/api/v4/channels/room/posts":
					_ = json.NewEncoder(w).Encode(chat.PostList{Posts: map[string]*chat.Post{"previous": rest, "wake": next}})
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			b.client.ServerURL = srv.URL
			b.catchUp(t.Context())
			if len(server.pushed) != 1 || strings.Contains(server.pushed[0], "withdrawn words") ||
				strings.Contains(server.pushed[0], "corrected words") != (tc.action == "edit") {
				t.Fatalf("room record in session: %q", server.pushed)
			}
		})
	}
}

func TestVoiceRetriesUnknownChannel(t *testing.T) {
	for _, kind := range []string{"D", "O"} {
		t.Run(kind, func(t *testing.T) {
			b, server := newAskBridge(t)
			b.noReceipts = true
			post := voicePost("done", time.Now().UnixMilli())
			delete(b.channelKind, post.ChannelID)
			lookups := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v4/channels/owner-dm":
					lookups++
					if lookups == 1 {
						http.Error(w, "temporary error", http.StatusServiceUnavailable)
						return
					}
					_ = json.NewEncoder(w).Encode(chat.Channel{ID: post.ChannelID, Type: kind})
				case "/api/v4/posts/voice":
					_ = json.NewEncoder(w).Encode(post)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			b.client.ServerURL = srv.URL
			b.incoming(t.Context(), heldPost{"post_edited", post, ""})
			if len(b.state.voiceWaits()) != 1 || len(server.pushed) != 0 {
				t.Fatal("unverified channel was not deferred")
			}
			b.expireVoices(t.Context())
			b.expireVoices(t.Context())
			if lookups != 2 || len(b.state.voiceWaits()) != 0 || (kind == "D" && !slices.Equal(server.pushed, []string{postText(post)})) ||
				(kind == "O" && len(server.pushed) != 0) {
				t.Fatalf("lookups %d, delivered %q", lookups, server.pushed)
			}
		})
	}
}
