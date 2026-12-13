package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
	"github.com/gorilla/websocket"
)

// Permissions holds only the settings explicitly requested at launch.
type Permissions struct {
	Sandbox, ApprovalPolicy, ApprovalsReviewer string
	InitialOnly                                bool // --approve-for-me applies to the initial conversation
}

// ServeUI relays the terminal UI on a private socket.
// The remote UI refuses to resume (even via /resume) if given permission
// flags. The app-server accepts them directly on thread/start and
// thread/resume. Apply them there, before the UI or chat can send a turn.
// Only the UI connects here: the bridge's own subscriptions must never
// reset permissions the user changed during a conversation.
func ServeUI(ctx context.Context, socket, upstream string, permissions Permissions, resumed, missing func(string)) (net.Listener, error) {
	return (*Shared)(nil).ServeUI(ctx, socket, upstream, permissions, resumed, missing)
}

func (shared *Shared) ServeUI(ctx context.Context, socket, upstream string, permissions Permissions, resumed, missing func(string)) (net.Listener, error) {
	var active atomic.Bool
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if shared != nil {
			if !active.CompareAndSwap(false, true) {
				http.Error(w, "busy", http.StatusConflict)
				return
			}
			defer active.Store(false)
		}
		var upgrader websocket.Upgrader
		ui, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ui.Close()
		app, err := dialSocket(ctx, upstream)
		if err != nil {
			return
		}
		defer app.Close()
		stop := context.AfterFunc(ctx, func() {
			ui.Close()
			app.Close()
		})
		defer stop()

		linked, cancel := context.WithCancel(ctx)
		finished := make(chan struct{})
		link := uiLink{ctx: linked, shared: shared, permissions: permissions, resumed: resumed, missing: missing}
		go func() {
			defer close(finished)
			defer ui.Close()
			relay(ui, app, link.response)
		}()
		relay(app, ui, link.request)
		cancel()
		app.Close()
		ui.Close()
		<-finished
		if shared != nil {
			shared.detach()
		}
	})}
	go server.Serve(listener)
	return listener, nil
}

func relay(dst, src *websocket.Conn, transform func([]byte) []byte) {
	for {
		kind, data, err := src.ReadMessage()
		if err != nil {
			return
		}
		if kind == websocket.TextMessage {
			data = transform(data)
		}
		if dst.WriteMessage(kind, data) != nil {
			return
		}
	}
}

type selection struct {
	thread string
	seq    uint64
	turn   bool
}

type uiLink struct {
	ctx              context.Context
	shared           *Shared
	latest           atomic.Uint64
	permissions      Permissions
	resumed, missing func(string)
	pending          sync.Map // JSON-RPC request ID to selection
}

func (l *uiLink) request(data []byte) []byte {
	if !bytes.Contains(data, []byte("thread/")) && (l.shared == nil || !bytes.Contains(data, []byte("turn/start"))) {
		return data
	}
	var msg struct {
		ID     json.RawMessage
		Method string
		Params struct {
			ThreadID     string
			Ephemeral    bool
			ThreadSource string
		}
	}
	if json.Unmarshal(data, &msg) != nil || len(msg.ID) == 0 {
		return data
	}
	if msg.Method == "turn/start" && l.shared != nil {
		l.pending.Store(string(msg.ID), selection{thread: msg.Params.ThreadID, turn: true, seq: l.latest.Load()})
		return data
	}
	if msg.Method != "thread/start" && msg.Method != "thread/resume" {
		return data
	}
	// The UI also starts restricted helper threads, e.g. for titles.
	if msg.Params.Ephemeral || (msg.Params.ThreadSource != "" && msg.Params.ThreadSource != "user") {
		return data
	}
	if msg.Method == "thread/resume" && msg.Params.ThreadID == "" {
		return data
	}
	l.pending.Store(string(msg.ID), selection{thread: msg.Params.ThreadID, seq: l.latest.Add(1)})
	p := l.permissions
	if p == (Permissions{}) && l.shared == nil {
		return data
	}
	if p.InitialOnly {
		l.permissions = Permissions{}
	}
	// Preserve unknown fields and exact numeric IDs across CLI versions.
	var request, params map[string]json.RawMessage
	if json.Unmarshal(data, &request) != nil || json.Unmarshal(request["params"], &params) != nil || params == nil {
		return data
	}
	if l.shared != nil {
		cfg := map[string]json.RawMessage{}
		servers := map[string]json.RawMessage{}
		if raw := params["config"]; len(raw) > 0 && string(raw) != "null" {
			if json.Unmarshal(raw, &cfg) != nil || cfg == nil {
				return data
			}
		}
		if raw := cfg["mcp_servers"]; len(raw) > 0 {
			if json.Unmarshal(raw, &servers) != nil || servers == nil {
				return data
			}
		}
		servers["agentcrew"], _ = json.Marshal(map[string]any{"command": l.shared.Command, "args": []string{"mcp"}, "env": map[string]string{"AGENTCREW_TOOLS_SOCK": l.shared.Socket}, "default_tools_approval_mode": "approve"})
		cfg["mcp_servers"], _ = json.Marshal(servers)
		params["config"], _ = json.Marshal(cfg)
	}
	for key, value := range map[string]string{
		"sandbox":           p.Sandbox,
		"approvalPolicy":    p.ApprovalPolicy,
		"approvalsReviewer": p.ApprovalsReviewer,
	} {
		if value != "" {
			params[key], _ = json.Marshal(value)
		}
	}
	request["params"], _ = json.Marshal(params)
	out, _ := json.Marshal(request)
	return out
}

// The UI can resume without a thread/started notification. Only a
// successful response to its own request identifies the selected thread;
// thread/read results from browsing the picker do not count.
func (l *uiLink) response(data []byte) []byte {
	if !bytes.Contains(data, []byte(`"result"`)) && !bytes.Contains(data, []byte(`"error"`)) {
		if l.shared == nil || (!bytes.Contains(data, []byte("item/")) && !bytes.Contains(data, []byte("turn/completed"))) {
			return data
		}
	}

	var msg struct {
		ID             json.RawMessage
		Method         string
		Params, Result json.RawMessage
		Error          *struct {
			Code    int
			Message string
		}
	}
	if json.Unmarshal(data, &msg) != nil {
		return data
	}
	if msg.Method != "" {
		if l.shared != nil && len(msg.ID) == 0 {
			l.shared.notify(msg.Method, msg.Params)
		}
		return data
	}
	v, ok := l.pending.LoadAndDelete(string(msg.ID))
	if !ok {
		return data
	}
	want := v.(selection)
	if msg.Error != nil {
		if !want.turn && want.thread != "" && l.missing != nil && msg.Error.Code == -32600 && msg.Error.Message == "no rollout found for thread id "+want.thread {
			l.missing(want.thread)
		}
		return data
	}
	if want.turn {
		if want.seq == l.latest.Load() {
			_ = l.shared.started(want.thread, msg.Result)
		}
		return data
	}
	id, main := StartedThread(msg.Result)
	valid := main && (want.thread == "" || want.thread == id) && want.seq == l.latest.Load()
	if l.shared == nil {
		if valid && l.resumed != nil {
			l.resumed(id)
		}
		return data
	}
	var state struct {
		Thread struct{ Status struct{ Type string } }
	}
	if valid && json.Unmarshal(msg.Result, &state) == nil && state.Thread.Status.Type == "idle" && l.shared.selectThread(l.ctx, id, l.resumed) == nil {
		return data
	}
	// Do not let the UI start a prompt against a stale or missing bridge.
	failure, _ := json.Marshal(map[string]any{"id": msg.ID, "error": map[string]any{"code": -32000, "message": i18n.T("Cannot verify this conversation's agentcrew connection. Close other Codex windows and retry.")}})
	return failure
}
