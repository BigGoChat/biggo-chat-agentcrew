// Package acp is a client for the Agent Client Protocol: newline-delimited
// JSON-RPC over a child process's stdin and stdout. The bridge uses it to
// talk to Grok Build through `grok agent --leader stdio`, which proxies to
// the same shared leader the Grok terminal UI is attached to, so a prompt
// sent here runs in the conversation the user has on screen.
//
// Checked against grok 1.0.92.
package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/version"
)

type Client struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex

	mu      sync.Mutex
	nextID  int64
	waiting map[int64]chan response
	closed  bool
	done    chan struct{}

	// OnNotification receives every notification. It runs on the read
	// loop, so it must not block.
	OnNotification func(method string, params json.RawMessage)
	// OnRequest answers a request from the agent. Nil, or a nil result
	// with a nil error, leaves it unanswered for another client.
	OnRequest func(method string, params json.RawMessage) (any, error)
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// Start runs the agent process and does the ACP handshake. The process's
// stderr goes wherever cmd.Stderr points.
func Start(ctx context.Context, cmd *exec.Cmd, onNotification func(string, json.RawMessage)) (*Client, json.RawMessage, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	c := &Client{cmd: cmd, stdin: stdin, waiting: map[int64]chan response{}, done: make(chan struct{}), OnNotification: onNotification}
	go c.read(stdout)
	init, err := c.Call(ctx, "initialize", map[string]any{
		"protocolVersion": 1,
		// The agent may ask a client to read or write files or run a
		// terminal for it; this one offers none of that.
		"clientCapabilities": map[string]any{
			"fs":       map[string]bool{"readTextFile": false, "writeTextFile": false},
			"terminal": false,
		},
		"clientInfo": map[string]string{"name": "agentcrew", "title": "agentcrew", "version": version.String()},
	})
	if err != nil {
		c.Close()
		return nil, nil, fmt.Errorf("ACP handshake: %w", err)
	}
	return c, init, nil
}

// Done is closed when the agent process's output ends.
func (c *Client) Done() <-chan struct{} { return c.done }

// Close ends the connection and the process.
func (c *Client) Close() {
	c.mu.Lock()
	already := c.closed
	c.closed = true
	c.mu.Unlock()
	if already {
		return
	}
	c.stdin.Close()
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	_ = c.cmd.Wait()
}

func (c *Client) send(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(append(data, '\n'))
	return err
}

func (c *Client) read(stdout io.Reader) {
	defer func() {
		c.mu.Lock()
		for id, ch := range c.waiting {
			close(ch)
			delete(c.waiting, id)
		}
		c.mu.Unlock()
		close(c.done)
	}()
	scanner := bufio.NewScanner(stdout)
	// Session updates carry whole tool outputs and model lists.
	scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)
	for scanner.Scan() {
		var msg struct {
			ID     *json.RawMessage `json:"id"`
			Method string           `json:"method"`
			Params json.RawMessage  `json:"params"`
			response
		}
		if json.Unmarshal(scanner.Bytes(), &msg) != nil {
			continue
		}
		switch {
		case msg.Method != "" && msg.ID == nil:
			if c.OnNotification != nil {
				c.OnNotification(msg.Method, msg.Params)
			}
		case msg.Method != "":
			go c.answer(*msg.ID, msg.Method, msg.Params)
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

func (c *Client) answer(id json.RawMessage, method string, params json.RawMessage) {
	if c.OnRequest == nil {
		return
	}
	result, err := c.OnRequest(method, params)
	switch {
	case err != nil:
		_ = c.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": rpcError{Code: -32603, Message: err.Error()}})
	case result != nil:
		_ = c.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
}

// Call sends a request and waits for its answer.
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	wait, err := c.begin(method, params)
	if err != nil {
		return nil, err
	}
	return wait(ctx)
}

// begin sends a request and returns a function that waits for its answer.
func (c *Client) begin(method string, params any) (func(context.Context) (json.RawMessage, error), error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("ACP connection closed")
	}
	c.nextID++
	id := c.nextID
	ch := make(chan response, 1)
	c.waiting[id] = ch
	c.mu.Unlock()

	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
		return nil, err
	}
	return func(ctx context.Context) (json.RawMessage, error) { return c.await(ctx, id, method, ch) }, nil
}

func (c *Client) await(ctx context.Context, id int64, method string, ch chan response) (json.RawMessage, error) {
	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case res, ok := <-ch:
		if !ok {
			return nil, errors.New("ACP agent closed the connection")
		}
		if res.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, res.Error.Message)
		}
		return res.Result, nil
	}
}

// StdioServer is how an ACP session is told to start an MCP server.
type StdioServer struct {
	Name    string
	Command string
	Args    []string
	Env     map[string]string
}

func (s StdioServer) wire() map[string]any {
	env := []map[string]string{}
	for k, v := range s.Env {
		env = append(env, map[string]string{"name": k, "value": v})
	}
	args := s.Args
	if args == nil {
		args = []string{}
	}
	return map[string]any{"name": s.Name, "command": s.Command, "args": args, "env": env}
}

func wireServers(servers []StdioServer) []map[string]any {
	out := []map[string]any{}
	for _, s := range servers {
		out = append(out, s.wire())
	}
	return out
}

// NewSession starts a conversation and returns its id.
func (c *Client) NewSession(ctx context.Context, cwd string, servers []StdioServer) (string, error) {
	raw, err := c.Call(ctx, "session/new", map[string]any{"cwd": cwd, "mcpServers": wireServers(servers)})
	if err != nil {
		return "", err
	}
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.SessionID == "" {
		return "", fmt.Errorf("session/new returned no session id")
	}
	return out.SessionID, nil
}

// ResumeSession attaches this client to an existing conversation without
// replaying it. On Grok's shared leader the MCP servers named here are
// added to that conversation, even when another client has it open.
func (c *Client) ResumeSession(ctx context.Context, id, cwd string, servers []StdioServer) error {
	_, err := c.Call(ctx, "session/resume", map[string]any{"sessionId": id, "cwd": cwd, "mcpServers": wireServers(servers)})
	return err
}

// Prompt sends a user message. It returns once the message is sent; the
// answer comes when the turn it starts is over, and goes to done. A
// conversation that is busy queues the message.
func (c *Client) Prompt(ctx context.Context, id, text string, done func(error)) error {
	wait, err := c.begin("session/prompt", map[string]any{
		"sessionId": id,
		"prompt":    []map[string]string{{"type": "text", "text": text}},
	})
	if err != nil {
		return err
	}
	go func() {
		_, err := wait(ctx)
		if done != nil {
			done(err)
		}
	}()
	return nil
}

// GrokSessionServers lists the MCP servers attached to one conversation,
// with Grok's `_x.ai/mcp/list` extension, each with its status there
// ("ready" when it is up).
func (c *Client) GrokSessionServers(ctx context.Context, id string) (map[string]string, error) {
	raw, err := c.Call(ctx, "_x.ai/mcp/list", map[string]any{"sessionId": id})
	if err != nil {
		return nil, err
	}
	var out struct {
		Result struct {
			Servers []struct {
				Name    string `json:"name"`
				Session *struct {
					Status string `json:"status"`
				} `json:"session"`
			} `json:"servers"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	servers := map[string]string{}
	for _, s := range out.Result.Servers {
		status := ""
		if s.Session != nil {
			status = s.Session.Status
		}
		servers[s.Name] = status
	}
	return servers, nil
}
