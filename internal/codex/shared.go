package codex

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/mcp"
)

// Shared confines a bridge to one MCP connection and one UI selection.
// The daemon and processes with access to its files must still be trusted.
type Shared struct {
	Client interface {
		Call(context.Context, string, any) (json.RawMessage, error)
	}
	Command, Socket string
	Initial         string
	Activate        func() error

	selection            sync.Mutex // serialize selection with delivery
	mu                   sync.Mutex
	challenge, candidate string
	proof, bound         *mcp.Server
	thread, turn         string
	items                map[string]toolItem
	changed              chan struct{}
}

type toolItem struct{ turn, tool, args string }

var errUnbound = errors.New("agentcrew connection not verified")

func (s *Shared) signal() {
	if s.changed != nil {
		close(s.changed)
	}
	s.changed = make(chan struct{})
}

// A successful resume can silently keep another process's tools. Require
// the probe to come back through this launcher, not just an RPC success.
func (s *Shared) probe(ctx context.Context, id string) (*mcp.Server, error) {
	token := rand.Text()
	s.mu.Lock()
	s.challenge, s.candidate, s.proof = token, id, nil
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	result, err := s.Client.Call(ctx, "mcpServer/tool/call", map[string]any{"threadId": id, "server": "agentcrew", "tool": "check_connection", "arguments": map[string]string{"nonce": token}})
	s.mu.Lock()
	defer s.mu.Unlock()
	proof := s.proof
	s.challenge, s.candidate, s.proof = "", "", nil
	var response struct{ IsError bool }
	if err != nil || proof == nil || json.Unmarshal(result, &response) != nil || response.IsError {
		return nil, errUnbound
	}
	return proof, nil
}

// A dropped UI must not leave tool grants behind in a live daemon.
func (s *Shared) detach() {
	s.selection.Lock()
	defer s.selection.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.thread, s.turn, s.bound = "", "", nil
	clear(s.items)
	s.signal()
}

func (s *Shared) selectThread(ctx context.Context, id string, selected func(string)) error {
	s.selection.Lock()
	defer s.selection.Unlock()
	if id == "" || (s.Initial != "" && s.Initial != id) {
		return errUnbound
	}
	server, err := s.probe(ctx, id)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if s.Activate != nil {
		if err := s.Activate(); err != nil {
			return err
		}
		s.Activate = nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.Initial = ""
	s.mu.Lock()
	if s.bound != server || s.thread != id {
		s.bound, s.thread, s.turn = server, id, ""
		s.items = make(map[string]toolItem)
		s.signal()
	}
	s.mu.Unlock()
	selected(id)
	return nil
}

func (s *Shared) StartTurn(ctx context.Context, id, text string) error {
	s.selection.Lock()
	defer s.selection.Unlock()
	s.mu.Lock()
	current, bound := s.thread, s.bound
	s.mu.Unlock()
	if id != current || bound == nil {
		return errUnbound
	}
	if server, err := s.probe(ctx, id); err != nil || server != bound {
		return errUnbound
	}
	result, err := s.Client.Call(ctx, "turn/start", map[string]any{"threadId": id, "input": []map[string]string{{"type": "text", "text": text}}})
	if err != nil {
		return err
	}
	return s.started(id, result)
}

// Only a reply to our UI or our bridge can authorize a turn. Broadcast
// turn/started includes turns submitted by unrelated daemon clients.
func (s *Shared) started(id string, result json.RawMessage) error {
	var p struct{ Turn struct{ ID string } }
	if json.Unmarshal(result, &p) != nil || p.Turn.ID == "" {
		return errUnbound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != s.thread || s.bound == nil {
		return errUnbound
	}
	s.turn = p.Turn.ID
	s.signal()
	return nil
}

func canonical(raw json.RawMessage) string {
	var value any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&value) != nil {
		return ""
	}
	b, _ := json.Marshal(value)
	return string(b)
}

// Events and MCP calls arrive on different sockets and may be reordered.
func (s *Shared) notify(method string, params json.RawMessage) {
	if method != "item/started" && method != "item/completed" && method != "turn/completed" {
		return
	}
	var p struct {
		ThreadID, TurnID string
		Turn             struct{ ID string }
		Item             struct {
			ID, Type, Server, Tool string
			Arguments              json.RawMessage
		}
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.ThreadID != s.thread || s.bound == nil {
		return
	}
	if method == "turn/completed" {
		if p.Turn.ID == s.turn {
			s.turn = ""
		}
		for key, item := range s.items {
			if item.turn == p.Turn.ID {
				delete(s.items, key)
			}
		}
	} else if p.Item.Type == "mcpToolCall" && p.Item.Server == "agentcrew" && p.Item.ID != "" && p.TurnID != "" {
		if method == "item/completed" {
			delete(s.items, p.Item.ID)
		} else {
			s.items[p.Item.ID] = toolItem{p.TurnID, p.Item.Tool, canonical(p.Item.Arguments)}
		}
	} else {
		return
	}
	s.signal()
}

func (s *Shared) Allows(thread, turn string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bound != nil && thread == s.thread && turn != "" && s.turn == turn
}

func (s *Shared) Protect(server *mcp.Server) {
	// MCP initialization precedes login. The first chat turn carries the
	// authenticated instructions and skill without changing daemon settings.
	server.Instructions = func() string { return "Use agentcrew only in the conversation connected to chat." }
	server.CheckCall = func(ctx context.Context, name string, args, meta json.RawMessage) (bool, error) {
		var m struct {
			ThreadID, CallID string
			Turn             struct {
				Thread string `json:"thread_id"`
				ID     string `json:"turn_id"`
			} `json:"x-codex-turn-metadata"`
		}
		if json.Unmarshal(meta, &m) != nil || m.ThreadID == "" {
			return false, errUnbound
		}
		if name == "check_connection" {
			var p struct{ Nonce string }
			s.mu.Lock()
			defer s.mu.Unlock()
			if json.Unmarshal(args, &p) != nil || p.Nonce == "" || p.Nonce != s.challenge || m.ThreadID != s.candidate || s.proof != nil {
				return false, errUnbound
			}
			s.proof = server
			return true, nil
		}
		if m.CallID == "" || m.ThreadID != m.Turn.Thread || m.Turn.ID == "" {
			return false, errUnbound
		}
		want := toolItem{m.Turn.ID, name, canonical(args)}
		if want.args == "" {
			return false, errUnbound
		}
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for {
			s.mu.Lock()
			if s.bound != server || m.ThreadID != s.thread || ctx.Err() != nil {
				s.mu.Unlock()
				return false, errUnbound
			}
			got, ok := s.items[m.CallID]
			if ok && s.turn == m.Turn.ID {
				if got == want {
					delete(s.items, m.CallID)
					s.mu.Unlock()
					return false, nil
				}
				s.mu.Unlock()
				return false, errUnbound
			}
			changed := s.changed
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return false, errUnbound
			case <-timer.C:
				return false, errUnbound
			case <-changed:
			}
		}
	}
}
