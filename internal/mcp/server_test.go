package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"
)

type harness struct {
	t   *testing.T
	in  *io.PipeWriter
	out *bufio.Reader
}

func start(t *testing.T, s *Server) *harness {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() { _ = s.Serve(context.Background(), inR, outW) }()
	t.Cleanup(func() { inW.Close() })
	return &harness{t: t, in: inW, out: bufio.NewReader(outR)}
}

func (h *harness) send(line string) {
	h.t.Helper()
	if _, err := io.WriteString(h.in, line+"\n"); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) read() map[string]any {
	h.t.Helper()
	type result struct {
		line []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		line, err := h.out.ReadBytes('\n')
		ch <- result{line, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			h.t.Fatal(r.err)
		}
		var msg map[string]any
		if err := json.Unmarshal(r.line, &msg); err != nil {
			h.t.Fatalf("not JSON: %s", r.line)
		}
		return msg
	case <-time.After(3 * time.Second):
		h.t.Fatal("nothing was written")
		return nil
	}
}

func TestInitializeNeverNegotiatesARevisionChannelsCannotUse(t *testing.T) {
	h := start(t, &Server{Name: "x", Capabilities: map[string]any{}})
	for requested, want := range map[string]string{
		"2026-07-28": supportedRevisions[0],
		"2025-06-18": "2025-06-18",
		"":           supportedRevisions[0],
	} {
		params, _ := json.Marshal(map[string]string{"protocolVersion": requested})
		h.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":` + string(params) + `}`)
		got := h.read()["result"].(map[string]any)["protocolVersion"]
		if got != want {
			t.Errorf("requested %q: got %v, want %v", requested, got, want)
		}
		if got == "2026-07-28" {
			t.Errorf("negotiated a revision that cannot carry channel messages")
		}
	}
}

func TestNotificationsWaitUntilTheClientHasSettled(t *testing.T) {
	settleAfterToolsList, settleAfterInitialized = 150*time.Millisecond, time.Hour
	t.Cleanup(func() { settleAfterToolsList, settleAfterInitialized = 3*time.Second, 12*time.Second })

	s := &Server{Name: "x", Capabilities: map[string]any{}}
	h := start(t, s)
	h.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	h.read()
	if err := s.Notify("notifications/claude/channel", map[string]string{"content": "first"}); err != nil {
		t.Fatal(err)
	}
	h.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	_ = s.Notify("notifications/claude/channel", map[string]string{"content": "second"})

	// Nothing may be written before the tools have been listed.
	h.send(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if msg := h.read(); msg["id"] != float64(2) {
		t.Fatalf("a notification went out before the client settled: %v", msg)
	}
	listed := time.Now()
	h.send(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
	if msg := h.read(); msg["id"] != float64(3) {
		t.Fatalf("expected the tools list, got %v", msg)
	}
	for _, want := range []string{"first", "second"} {
		msg := h.read()
		if got := msg["params"].(map[string]any)["content"]; got != want {
			t.Fatalf("got %v, want %s", got, want)
		}
	}
	if waited := time.Since(listed); waited < 150*time.Millisecond {
		t.Errorf("held notifications went out after %v, before the wait was over", waited)
	}
	// Once settled a notification is written at once; the pipe has no
	// buffer, so it needs its own goroutine here.
	go func() { _ = s.Notify("notifications/claude/channel", map[string]string{"content": "live"}) }()
	if got := h.read()["params"].(map[string]any)["content"]; got != "live" {
		t.Fatalf("got %v, want live", got)
	}
}

func TestToolErrorsAreResultsTheModelCanRead(t *testing.T) {
	s := &Server{Name: "x", Capabilities: map[string]any{}, Tools: []Tool{
		{Name: "ok", Call: func(context.Context, json.RawMessage) (string, error) { return "fine", nil }},
		{Name: "bad", Call: func(context.Context, json.RawMessage) (string, error) { return "", errors.New("no DM yet") }},
		{Name: "boom", Call: func(context.Context, json.RawMessage) (string, error) { panic("oops") }},
	}}
	h := start(t, s)
	call := func(name string) map[string]any {
		h.send(`{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{"name":"` + name + `"}}`)
		return h.read()
	}
	if r := call("ok")["result"].(map[string]any); r["isError"] != nil {
		t.Errorf("ok: %v", r)
	}
	for _, name := range []string{"bad", "boom"} {
		r, _ := call(name)["result"].(map[string]any)
		if r == nil || r["isError"] != true {
			t.Errorf("%s: want a result with isError, got %v", name, r)
		}
	}
	if msg := call("missing"); msg["error"] == nil {
		t.Errorf("unknown tool: want a protocol error, got %v", msg)
	}
}

func TestOnToolsListRunsOnceTheClientHasTheList(t *testing.T) {
	listed := make(chan struct{}, 4)
	h := start(t, &Server{Name: "x", Tools: []Tool{{Name: "reply"}}, OnToolsList: func() { listed <- struct{}{} }})
	h.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`)
	h.read()
	select {
	case <-listed:
		t.Fatal("ran before the tools were listed")
	case <-time.After(50 * time.Millisecond):
	}
	h.send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	h.read()
	select {
	case <-listed:
	case <-time.After(2 * time.Second):
		t.Fatal("did not run")
	}
}
