package codex

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/mcp"
)

// The daemon can return success without ever reaching this launcher.
type mockDaemon struct {
	tools *mcp.Server
	turns int
}

func (d *mockDaemon) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	p := params.(map[string]any)
	switch method {
	case "mcpServer/tool/call":
		if d.tools != nil {
			args, _ := json.Marshal(p["arguments"])
			meta, _ := json.Marshal(map[string]any{"threadId": p["threadId"]})
			handled, err := d.tools.CheckCall(ctx, p["tool"].(string), args, meta)
			if err != nil || !handled {
				return nil, errors.New("probe failed")
			}
		}
		return json.RawMessage(`{"isError":false}`), nil
	case "turn/start":
		d.turns++
		return json.RawMessage(`{"turn":{"id":"chat"}}`), nil
	}
	return nil, errors.New("unexpected request")
}

func TestSharedSelectionRequiresLocalProof(t *testing.T) {
	d := &mockDaemon{}
	logins := 0
	s := &Shared{Client: d, Initial: "wanted", Activate: func() error { logins++; return nil }}
	var selected string
	selectID := func(id string) { selected = id }
	ctx := t.Context()
	for _, id := range []string{"wrong", "wanted"} {
		if s.selectThread(ctx, id, selectID) == nil || logins != 0 || selected != "" {
			t.Fatal("unverified login", id)
		}
	}
	old := &mcp.Server{}
	(&Shared{}).Protect(old)
	d.tools = old
	if s.selectThread(ctx, "wanted", selectID) == nil || logins != 0 {
		t.Fatal("stale endpoint")
	}
	d.tools = &mcp.Server{}
	s.Protect(d.tools)
	if err := s.selectThread(ctx, "wanted", selectID); err != nil || logins != 1 || selected != "wanted" {
		t.Fatal(err, logins, selected)
	}
	if err := s.StartTurn(ctx, "wanted", "message"); err != nil || !s.Allows("wanted", "chat") {
		t.Fatal(err)
	}
	d.tools = old
	if s.selectThread(ctx, "other", selectID) == nil || selected != "wanted" || logins != 1 {
		t.Fatal("bad switch")
	}
	if s.StartTurn(ctx, "wanted", "message") == nil || d.turns != 1 {
		t.Fatal("message sent after endpoint changed")
	}
	s.detach()
	if s.Allows("wanted", "chat") {
		t.Fatal("UI closed with a live grant")
	}
}

func TestSharedToolsRequireMatchingTurnAndItem(t *testing.T) {
	server := &mcp.Server{}
	s := &Shared{Client: &mockDaemon{tools: server}}
	s.Protect(server)
	if err := s.selectThread(t.Context(), "a", func(string) {}); err != nil {
		t.Fatal(err)
	}
	link := uiLink{shared: s}
	link.response([]byte(`{"method":"turn/started","params":{"threadId":"a","turn":{"id":"t"}}}`))
	if s.Allows("a", "t") {
		t.Fatal("another client's turn")
	}
	link.request([]byte(`{"id":4,"method":"turn/start","params":{"threadId":"a"}}`))
	link.response([]byte(`{"id":4,"result":{"turn":{"id":"t"}}}`))
	if !s.Allows("a", "t") || s.Allows("b", "t") || s.Allows("a", "other") {
		t.Fatal("turn scope")
	}
	event := json.RawMessage(`{"threadId":"a","turnId":"t","item":{"id":"c","type":"mcpToolCall","server":"agentcrew","tool":"reply","arguments":{"text":"hi","channel_id":"dm"}}}`)
	meta := json.RawMessage(`{"threadId":"a","callId":"c","x-codex-turn-metadata":{"thread_id":"a","turn_id":"t"}}`)
	args := json.RawMessage(`{"channel_id":"dm","text":"hi"}`)
	s.notify("item/started", event)
	denied := func(m json.RawMessage, tool string, a json.RawMessage) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		if _, err := server.CheckCall(ctx, tool, a, m); err == nil {
			t.Fatal("unexpected call", tool, string(m))
		}
	}
	denied(json.RawMessage(`{"threadId":"a"}`), "reply", args)
	denied(meta, "wake_agent", args)
	denied(meta, "reply", json.RawMessage(`{"text":"changed"}`))
	if handled, err := server.CheckCall(t.Context(), "reply", args, meta); err != nil || handled {
		t.Fatal("real call rejected", err)
	}
	denied(meta, "reply", args)
	s.notify("item/started", event)
	s.notify("item/completed", event)
	denied(meta, "reply", args)
	// An MCP request can beat its notification to the bridge.
	result := make(chan error, 1)
	go func() { _, err := server.CheckCall(t.Context(), "reply", args, meta); result <- err }()
	s.notify("item/started", event)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	s.notify("turn/completed", json.RawMessage(`{"threadId":"a","turn":{"id":"t"}}`))
	if s.Allows("a", "t") {
		t.Fatal("completed turn")
	}
}

func TestSharedUISelectsOnlyLocalRequests(t *testing.T) {
	server := &mcp.Server{}
	s := &Shared{Client: &mockDaemon{tools: server}, Socket: "tools.sock", Command: "agcrew"}
	s.Protect(server)
	selected := ""
	link := uiLink{ctx: t.Context(), shared: s, resumed: func(id string) { selected = id }}
	in := `{"id":1,"method":"thread/start","params":{"config":{"model":"x","mcp_servers":{"other":{"command":"test"}}}}}`
	out := string(link.request([]byte(in)))
	for _, want := range []string{`"model":"x"`, `"other":{"command":"test"}`, `"AGENTCREW_TOOLS_SOCK":"tools.sock"`} {
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
	}
	link.request([]byte(`{"id":2,"method":"thread/resume","params":{"threadId":"b"}}`))
	for _, data := range []string{
		`{"method":"thread/started","params":{"thread":{"id":"other"}}}`,
		`{"id":1,"result":{"thread":{"id":"a"}}}`,
		`{"id":2,"result":{"thread":{"id":"b","status":{"type":"active"}}}}`,
	} {
		link.response([]byte(data))
	}
	if selected != "" {
		t.Fatal("foreign, stale or busy", selected)
	}
	link.request([]byte(in))
	link.response([]byte(`{"id":1,"result":{"thread":{"id":"new","status":{"type":"idle"}}}}`))
	if selected != "new" {
		t.Fatal("new thread", selected)
	}
}
