// Package codex talks to a Codex app-server: the JSON-RPC protocol the
// Codex terminal UI itself uses, carried as WebSocket messages over a Unix
// socket. The bridge connects as a second client next to the terminal UI
// and starts turns on the thread the user is looking at.
//
// Checked against codex-cli 0.167.0. `codex app-server generate-json-schema`
// prints the protocol of whatever version is installed.
package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/version"
)

type Client struct {
	conn    *websocket.Conn
	writeMu sync.Mutex

	mu      sync.Mutex
	nextID  int64
	waiting map[int64]chan response

	// OnNotification receives every server notification. It runs on the
	// read loop, so it must not block.
	OnNotification func(method string, params json.RawMessage)
	// OnRequest receives a request from the server (an approval, say),
	// each on its own goroutine. It answers with Respond, or not at all
	// and leaves the request to the terminal UI.
	OnRequest func(c *Client, id json.RawMessage, method string, params json.RawMessage)
}

type response struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Dial connects to the app-server listening on a Unix socket and does the
// handshake. onRequest may be nil.
func Dial(ctx context.Context, socket string, onNotification func(string, json.RawMessage), onRequest func(*Client, json.RawMessage, string, json.RawMessage)) (*Client, error) {
	// A socket address holds about a hundred bytes, so Codex makes long
	// paths a link to a short one; connect to where it points.
	if resolved, err := filepath.EvalSymlinks(socket); err == nil {
		socket = resolved
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
		NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}
	conn, _, err := dialer.DialContext(ctx, "ws://localhost/", nil)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, waiting: map[int64]chan response{}, OnNotification: onNotification, OnRequest: onRequest}
	go c.read()
	if _, err := c.Call(ctx, "initialize", map[string]any{
		"clientInfo": map[string]string{"name": "agentcrew", "title": "agentcrew", "version": version.String()},
	}); err != nil {
		conn.Close()
		return nil, fmt.Errorf("codex app-server handshake: %w", err)
	}
	if err := c.send(map[string]any{"method": "initialized"}); err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) Close() { c.conn.Close() }

func (c *Client) send(v any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return c.conn.WriteJSON(v)
}

func (c *Client) read() {
	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			c.mu.Lock()
			for id, ch := range c.waiting {
				close(ch)
				delete(c.waiting, id)
			}
			c.mu.Unlock()
			return
		}
		var msg struct {
			ID     *json.RawMessage `json:"id"`
			Method string           `json:"method"`
			Params json.RawMessage  `json:"params"`
			response
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch {
		case msg.Method != "" && msg.ID == nil:
			if c.OnNotification != nil {
				c.OnNotification(msg.Method, msg.Params)
			}
		case msg.Method != "":
			// A request from the server. The terminal UI gets it too.
			if c.OnRequest != nil {
				go c.OnRequest(c, *msg.ID, msg.Method, msg.Params)
			}
		case msg.ID != nil:
			var id int64
			if json.Unmarshal(*msg.ID, &id) != nil {
				continue
			}
			c.mu.Lock()
			ch := c.waiting[id]
			delete(c.waiting, id)
			c.mu.Unlock()
			if ch != nil {
				ch <- msg.response
			}
		}
	}
}

// Call sends a request and waits for its answer.
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan response, 1)
	c.waiting[id] = ch
	c.mu.Unlock()

	if err := c.send(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case res, ok := <-ch:
		if !ok {
			return nil, errors.New("codex app-server closed the connection")
		}
		if res.Error != nil {
			return nil, fmt.Errorf("codex %s: %s", method, res.Error.Message)
		}
		return res.Result, nil
	}
}

// Respond answers a request from the server.
func (c *Client) Respond(id json.RawMessage, result any) error {
	return c.send(map[string]any{"id": id, "result": result})
}

// StartTurn gives the thread a new user message. When the thread is idle
// this starts a turn; when a turn is running the message joins that turn,
// the way a message typed into the terminal mid-turn does. Either way it
// shows in the terminal UI and nothing is dropped.
func (c *Client) StartTurn(ctx context.Context, threadID, text string) error {
	_, err := c.Call(ctx, "turn/start", map[string]any{
		"threadId": threadID,
		"input":    []map[string]string{{"type": "text", "text": text}},
	})
	return err
}

// Subscribe makes this client one of a thread's subscribers, which is what
// the app-server sends a thread's requests (approvals) and events to. It
// resumes the thread without changing anything about it.
func (c *Client) Subscribe(ctx context.Context, threadID string) error {
	_, err := c.Call(ctx, "thread/resume", map[string]any{"threadId": threadID, "excludeTurns": true})
	return err
}

// SetSkillRoots adds directories to look for skills in, for this
// app-server only: nothing is written to the user's configuration.
func (c *Client) SetSkillRoots(ctx context.Context, roots []string) error {
	_, err := c.Call(ctx, "skills/extraRoots/set", map[string]any{"extraRoots": roots})
	return err
}

// LoadedThreads lists the threads the server has in memory.
func (c *Client) LoadedThreads(ctx context.Context) ([]string, error) {
	raw, err := c.Call(ctx, "thread/loaded/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Data []string `json:"data"`
	}
	return out.Data, json.Unmarshal(raw, &out)
}

// StartedThread reads a thread/started notification. main is false for
// the threads Codex opens for itself: short-lived helpers and sub-agents.
func StartedThread(params json.RawMessage) (id string, main bool) {
	var p struct {
		Thread struct {
			ID             string  `json:"id"`
			Ephemeral      bool    `json:"ephemeral"`
			ParentThreadID *string `json:"parentThreadId"`
			ForkedFromID   *string `json:"forkedFromId"`
		} `json:"thread"`
	}
	if json.Unmarshal(params, &p) != nil || p.Thread.ID == "" {
		return "", false
	}
	return p.Thread.ID, !p.Thread.Ephemeral && p.Thread.ParentThreadID == nil
}
