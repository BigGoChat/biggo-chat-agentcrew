package chat

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Event is one server-pushed websocket event.
type Event struct {
	Event     string                     `json:"event"`
	Data      map[string]json.RawMessage `json:"data"`
	Broadcast struct {
		ChannelID string `json:"channel_id"`
	} `json:"broadcast"`
}

// String reads one string field of the event's data.
func (e *Event) String(key string) string {
	var value string
	_ = json.Unmarshal(e.Data[key], &value)
	return value
}

// PostedPost decodes the post carried by a "posted" event. The server sends
// it as a JSON string inside the JSON.
// PostedPost also reads "post_edited" and "post_deleted", which carry the
// post the same way.
func (e *Event) PostedPost() (*Post, string, bool) {
	var encoded, channelType string
	if json.Unmarshal(e.Data["post"], &encoded) != nil {
		return nil, "", false
	}
	_ = json.Unmarshal(e.Data["channel_type"], &channelType)
	var post Post
	if json.Unmarshal([]byte(encoded), &post) != nil || post.ID == "" {
		return nil, "", false
	}
	return &post, channelType, true
}

// ErrSocketAuth means the server refused the session token on the socket.
var ErrSocketAuth = errors.New("websocket authentication refused")

const (
	DefaultSocketPing = 30 * time.Second
	socketWriteWait   = 10 * time.Second
)

// Listen holds one websocket open until it breaks or ctx ends, and returns
// why. onReady runs once the server has accepted the token; from then on
// every event goes to onEvent. The socket is only a wake-up: the caller
// catches up from its own cursors in onReady.
//
// The server does not close the socket of a session that stopped being
// valid (revoked, feature switched off, owner no longer allowed); it stops
// sending events and answers every action, ping included, with a
// not-authenticated error. The ping is therefore also how that is noticed.
func Listen(ctx context.Context, serverURL, token string, pingEvery time.Duration, onReady func(), onEvent func(*Event)) error {
	if pingEvery <= 0 {
		pingEvery = DefaultSocketPing
	}
	readTimeout := 2*pingEvery + 15*time.Second
	wsURL := "ws" + strings.TrimPrefix(serverURL, "http") + "/api/v4/websocket"
	dialer := websocket.Dialer{HandshakeTimeout: 20 * time.Second}
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return err
	}
	defer conn.Close()

	var writeMu sync.Mutex
	write := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(socketWriteWait))
		return conn.WriteJSON(v)
	}

	const authSeq = 1
	if err := write(map[string]any{"seq": authSeq, "action": "authentication_challenge", "data": map[string]string{"token": token}}); err != nil {
		return err
	}

	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(pingEvery)
		defer ticker.Stop()
		seq := authSeq
		for {
			select {
			case <-ctx.Done():
				conn.Close()
				return
			case <-done:
				return
			case <-ticker.C:
				seq++
				// The reply resets the read deadline below; a dead
				// connection therefore ends the read within the timeout.
				if write(map[string]any{"seq": seq, "action": "ping"}) != nil {
					conn.Close()
					return
				}
			}
		}
	}()

	ready := false
	for {
		_ = conn.SetReadDeadline(time.Now().Add(readTimeout))
		_, data, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !ready {
				// Closed before hello: the token was not accepted.
				return ErrSocketAuth
			}
			return err
		}
		var msg struct {
			Event
			Status   string `json:"status"`
			SeqReply *int   `json:"seq_reply"`
			Error    struct {
				ID string `json:"id"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if msg.SeqReply != nil {
			if msg.Status != "OK" && (*msg.SeqReply == authSeq || strings.Contains(msg.Error.ID, "not_authenticated")) {
				return ErrSocketAuth
			}
			continue
		}
		switch msg.Event.Event {
		case "":
		case "hello":
			if !ready {
				ready = true
				onReady()
			}
		default:
			if ready {
				onEvent(&msg.Event)
			}
		}
	}
}
