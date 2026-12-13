// Package mcp is the small part of the Model Context Protocol a channel
// needs, spoken over stdio as newline-delimited JSON-RPC: initialize, ping,
// tools, and notifications in both directions.
//
// It is written out by hand rather than taken from an SDK so that the
// protocol revision stays under our control: Claude Code does not register
// a channel server that negotiates revision 2026-07-28.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"
)

// Revisions this server speaks, newest first. All of them carry channel
// notifications.
var supportedRevisions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`

	// Call returns the text shown to the model. An error becomes a tool
	// result with isError set, which the model can read and act on.
	Call func(ctx context.Context, args json.RawMessage) (string, error) `json:"-"`
}

type Server struct {
	// CheckCall may reject a call or answer a private connection probe
	// without publishing a model-facing tool.
	CheckCall    func(ctx context.Context, name string, args, meta json.RawMessage) (handled bool, err error)
	Name         string
	Version      string
	Capabilities map[string]any
	// Instructions is read when the client initializes, so it can describe
	// state that was only known after startup.
	Instructions func() string
	Tools        []Tool
	// OnNotification receives every client notification except the
	// protocol's own.
	OnNotification func(method string, params json.RawMessage)
	// OnToolsList runs after the client has been given the list of tools,
	// which is the first moment it can offer them to its model.
	OnToolsList func()
	Log         func(format string, args ...any)

	out     io.Writer
	writeMu sync.Mutex

	readyMu  sync.Mutex
	ready    bool
	settling bool
	pending  [][]byte
}

// Claude Code does not acknowledge channel notifications, and drops the
// ones that arrive before it has registered the server as a channel, which
// happens some time after the handshake. So notifications wait until the
// client has listed the tools and a moment has passed; if it never lists
// them, they go out after the longer wait.
var (
	settleAfterToolsList   = 3 * time.Second
	settleAfterInitialized = 12 * time.Second
)

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *Server) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log(format, args...)
	}
}

func (s *Server) writeLine(line []byte) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.out.Write(append(line, '\n')); err != nil {
		s.logf("mcp write failed: %v", err)
	}
}

func (s *Server) respond(id json.RawMessage, result any, rpcErr *rpcError) {
	msg := map[string]any{"jsonrpc": "2.0", "id": id}
	if rpcErr != nil {
		msg["error"] = rpcErr
	} else {
		msg["result"] = result
	}
	line, err := json.Marshal(msg)
	if err != nil {
		line, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": rpcError{Code: -32603, Message: err.Error()}})
	}
	s.writeLine(line)
}

// Notify sends a notification to the client. Anything sent before the
// client has finished initializing is held and sent right after.
func (s *Server) Notify(method string, params any) error {
	line, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	if err != nil {
		return err
	}
	s.readyMu.Lock()
	if !s.ready {
		s.pending = append(s.pending, line)
		s.readyMu.Unlock()
		return nil
	}
	s.readyMu.Unlock()
	s.writeLine(line)
	return nil
}

// settle opens the gate after the given wait. The first caller starts the
// longer wait; listing the tools shortens it.
func (s *Server) settle(wait time.Duration, restart bool) {
	s.readyMu.Lock()
	if s.ready || (s.settling && !restart) {
		s.readyMu.Unlock()
		return
	}
	s.settling = true
	s.readyMu.Unlock()
	time.AfterFunc(wait, s.markReady)
}

func (s *Server) markReady() {
	s.readyMu.Lock()
	if s.ready {
		s.readyMu.Unlock()
		return
	}
	pending := s.pending
	s.pending = nil
	s.ready = true
	s.readyMu.Unlock()
	for _, line := range pending {
		s.writeLine(line)
	}
}

// Serve reads requests until the input closes, which is how the client
// says it is done with us.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	s.out = out
	reader := bufio.NewReaderSize(in, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 1 {
			var req request
			if json.Unmarshal(line, &req) != nil {
				s.respond(json.RawMessage("null"), nil, &rpcError{Code: -32700, Message: "parse error"})
			} else if req.Method != "" {
				s.handle(ctx, &req)
			}
			// A message with no method is a response; we send no requests.
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func (s *Server) handle(ctx context.Context, req *request) {
	isNotification := len(req.ID) == 0
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		revision := supportedRevisions[0]
		for _, known := range supportedRevisions {
			if known == params.ProtocolVersion {
				revision = known
			}
		}
		result := map[string]any{
			"protocolVersion": revision,
			"capabilities":    s.Capabilities,
			"serverInfo":      map[string]string{"name": s.Name, "version": s.Version},
		}
		if s.Instructions != nil {
			result["instructions"] = s.Instructions()
		}
		s.respond(req.ID, result, nil)
	case "notifications/initialized":
		s.settle(settleAfterInitialized, false)
	case "ping":
		s.respond(req.ID, map[string]any{}, nil)
	case "tools/list":
		s.respond(req.ID, map[string]any{"tools": s.Tools}, nil)
		s.settle(settleAfterToolsList, true)
		if s.OnToolsList != nil {
			s.OnToolsList()
		}
	case "tools/call":
		// Off the read loop: a slow upload must not hold up pings or the
		// permission requests that arrive meanwhile.
		go s.callTool(ctx, req)
	default:
		if isNotification {
			if s.OnNotification != nil && req.Method != "notifications/cancelled" {
				go s.OnNotification(req.Method, req.Params)
			}
			return
		}
		s.respond(req.ID, nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method})
	}
}

func (s *Server) callTool(ctx context.Context, req *request) {
	var params struct {
		Meta      json.RawMessage `json:"_meta"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		s.respond(req.ID, nil, &rpcError{Code: -32602, Message: "invalid params"})
		return
	}
	if s.CheckCall != nil {
		handled, err := s.CheckCall(ctx, params.Name, params.Arguments, params.Meta)
		if err != nil {
			s.respond(req.ID, nil, &rpcError{Code: -32602, Message: err.Error()})
			return
		}
		if handled {
			s.respond(req.ID, map[string]any{"content": []map[string]string{{"type": "text", "text": "ok"}}}, nil)
			return
		}
	}
	for i := range s.Tools {
		if s.Tools[i].Name != params.Name {
			continue
		}
		text, err := func() (text string, err error) {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("internal error: %v", r)
				}
			}()
			if len(params.Arguments) == 0 {
				params.Arguments = json.RawMessage("{}")
			}
			return s.Tools[i].Call(ctx, params.Arguments)
		}()
		result := map[string]any{"content": []map[string]string{{"type": "text", "text": text}}}
		if err != nil {
			result["content"] = []map[string]string{{"type": "text", "text": err.Error()}}
			result["isError"] = true
		}
		s.respond(req.ID, result, nil)
		return
	}
	s.respond(req.ID, nil, &rpcError{Code: -32602, Message: "unknown tool: " + params.Name})
}
