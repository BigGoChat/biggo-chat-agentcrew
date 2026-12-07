// Package opencode talks to an `opencode serve` HTTP server: the same
// server the opencode terminal UI is a client of. The bridge is a second
// client that sends chat as prompts into the session the user has on
// screen and follows the server's event stream.
//
// opencode 2 has a new API under /api, with its own event names and
// payloads. The two are told apart by the major version of the binary, and
// the differences stay in this package and in the event handler of the
// launcher. Checked against opencode 1.19.6 (the routes without the /api
// prefix, which that version still serves) and 2.4.1.
package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	BaseURL  string
	Username string
	Password string
	// Major is the major version of the server: 1 or 2.
	Major int
	HTTP  *http.Client
}

func New(baseURL, password string, major int) *Client {
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), Username: "opencode", Password: password, Major: major, HTTP: &http.Client{}}
}

func (c *Client) v2() bool { return c.Major >= 2 }

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Password != "" {
		req.SetBasicAuth(c.Username, c.Password)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return fmt.Errorf("opencode %s %s: %s %s", method, path, res.Status, strings.TrimSpace(string(data)))
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if c.v2() {
		// Every opencode 2 answer wraps what was asked for in "data".
		var wrapped struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(data, &wrapped); err != nil {
			return err
		}
		data = wrapped.Data
	}
	return json.Unmarshal(data, out)
}

// Session is the part of an opencode session the bridge reads.
type Session struct {
	ID       string `json:"id"`
	ParentID string `json:"parentID"`
	Title    string `json:"title"`
}

func (c *Client) sessionPath(id string) string {
	path := "/session"
	if c.v2() {
		path = "/api/session"
	}
	if id != "" {
		path += "/" + url.PathEscape(id)
	}
	return path
}

func (c *Client) CreateSession(ctx context.Context) (*Session, error) {
	var s Session
	if err := c.do(ctx, http.MethodPost, c.sessionPath(""), map[string]any{}, &s); err != nil {
		return nil, err
	}
	if s.ID == "" {
		return nil, fmt.Errorf("opencode created a session without an id")
	}
	return &s, nil
}

func (c *Client) GetSession(ctx context.Context, id string) (*Session, error) {
	var s Session
	if err := c.do(ctx, http.MethodGet, c.sessionPath(id), nil, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// PromptAsync gives a session a user message and returns at once. The
// answer says nothing about whether the turn worked: a failure (a model
// that does not exist, say) only shows on the event stream. A session that
// is busy gets the message after its current turn, as with the other CLIs
// but Codex; opencode 2 would otherwise steer the turn already running.
func (c *Client) PromptAsync(ctx context.Context, id, text string) error {
	if c.v2() {
		return c.do(ctx, http.MethodPost, c.sessionPath(id)+"/prompt", map[string]any{"text": text, "delivery": "queue"}, nil)
	}
	return c.do(ctx, http.MethodPost, c.sessionPath(id)+"/prompt_async", map[string]any{
		"parts": []map[string]string{{"type": "text", "text": text}},
	}, nil)
}

// ReplyPermission answers a pending permission request of a session:
// "once" allows this call, "reject" refuses it.
func (c *Client) ReplyPermission(ctx context.Context, sessionID, id, reply string) error {
	if c.v2() {
		return c.do(ctx, http.MethodPost, c.sessionPath(sessionID)+"/permission/"+url.PathEscape(id)+"/reply", map[string]string{"decision": reply}, nil)
	}
	return c.do(ctx, http.MethodPost, "/permission/"+url.PathEscape(id)+"/reply", map[string]string{"reply": reply}, nil)
}

// ReplyQuestion answers a question the model put to its user (opencode
// 1): for each question in order, the labels that were picked.
func (c *Client) ReplyQuestion(ctx context.Context, id string, answers [][]string) error {
	return c.do(ctx, http.MethodPost, "/question/"+url.PathEscape(id)+"/reply", map[string]any{"answers": answers}, nil)
}

// ReplyForm answers a form of a session, which is how opencode 2 puts the
// model's questions to its user: a value for each field, by its key.
func (c *Client) ReplyForm(ctx context.Context, sessionID, id string, answer map[string]any) error {
	return c.do(ctx, http.MethodPost, c.sessionPath(sessionID)+"/form/"+url.PathEscape(id)+"/reply", map[string]any{"answer": answer}, nil)
}

// Event is one entry of the server's event stream. Properties is what
// opencode 1 calls properties and opencode 2 calls data.
type Event struct {
	Type       string          `json:"type"`
	Properties json.RawMessage `json:"properties"`
	Data       json.RawMessage `json:"data"`
}

// Events follows the server's event stream until ctx ends, reconnecting
// when the stream drops. handle runs on the reading goroutine.
func (c *Client) Events(ctx context.Context, handle func(Event), logf func(string, ...any)) {
	for ctx.Err() == nil {
		err := c.stream(ctx, handle)
		if ctx.Err() != nil {
			return
		}
		logf("opencode event stream ended: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (c *Client) stream(ctx context.Context, handle func(Event)) error {
	path := "/event"
	if c.v2() {
		path = "/api/event"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.Password != "" {
		req.SetBasicAuth(c.Username, c.Password)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("opencode %s: %s", path, res.Status)
	}
	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)
	var data strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		case line == "":
			if data.Len() > 0 {
				if ev, ok := decodeEvent(data.String()); ok {
					handle(ev)
				}
				data.Reset()
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return io.EOF
}

func decodeEvent(text string) (Event, bool) {
	var ev Event
	if json.Unmarshal([]byte(text), &ev) != nil || ev.Type == "" {
		return Event{}, false
	}
	if len(ev.Properties) == 0 {
		ev.Properties = ev.Data
	}
	ev.Data = nil
	return ev, true
}
