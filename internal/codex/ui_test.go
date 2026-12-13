package codex

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestUIPermissions(t *testing.T) {
	link := uiLink{permissions: Permissions{Sandbox: "danger-full-access", ApprovalPolicy: "never"}}
	for _, method := range []string{"thread/start", "thread/resume"} {
		in := []byte(`{"id":9007199254740993,"method":"` + method + `","params":{"threadId":"x","sandbox":"workspace-write","threadSource":"user","future":true,"approvalsReviewer":"user"}}`)
		out := link.request(in)
		var msg struct {
			ID     int64
			Method string
			Params struct {
				ThreadID, Sandbox, ApprovalPolicy, ApprovalsReviewer string
				Future                                               bool
			}
		}
		if err := json.Unmarshal(out, &msg); err != nil {
			t.Fatal(err)
		}
		p := msg.Params
		if msg.ID != 9007199254740993 || msg.Method != method || p.ThreadID != "x" || p.Sandbox != "danger-full-access" || p.ApprovalPolicy != "never" || p.ApprovalsReviewer != "user" || !p.Future {
			t.Errorf("unexpected request: %s", out)
		}
	}
	for _, in := range []string{
		`{"id":1,"method":"thread/start","params":{"ephemeral":true,"permissions":":read-only"}}`,
		`{"id":2,"method":"thread/start","params":{"threadSource":"thread_title"}}`,
		`{"id":3,"method":"thread/read","params":{"threadId":"x"}}`,
		`{"id":4,"method":"turn/start","params":{"input":"thread/resume"}}`,
		`{"id":5,"result":{"decision":"decline"}}`,
	} {
		if got := link.request([]byte(in)); string(got) != in {
			t.Errorf("unrelated request changed: %s", got)
		}
	}
}

func TestUIFollowsOnlySuccessfulResumes(t *testing.T) {
	var selected []string
	link := uiLink{resumed: func(id string) { selected = append(selected, id) }}
	request := func(id string) {
		in := `{"id":` + id + `,"method":"thread/resume","params":{"threadId":"chosen"}}`
		if got := link.request([]byte(in)); string(got) != in {
			t.Fatalf("without overrides the request must pass through unchanged: %s", got)
		}
	}
	response := func(in string) {
		if got := link.response([]byte(in)); string(got) != in {
			t.Fatalf("response changed: %s", got)
		}
	}
	request("1")
	response(`{"id":1,"error":{"message":"no rollout"}}`)
	response(`{"id":1,"result":{"thread":{"id":"chosen"}}}`)
	request("2")
	response(`{"id":2,"result":{"thread":{"id":"wrong"}}}`)
	request("3")
	response(`{"id":3,"result":{"thread":{"id":"chosen","parentThreadId":"p"}}}`)
	request(`"next"`)
	response(`{"id":4,"result":{"thread":{"id":"chosen"}}}`)
	if len(selected) != 0 {
		t.Fatalf("unexpected switch: %v", selected)
	}
	response(`{"id":"next","result":{"thread":{"id":"chosen"}}}`)
	if !slices.Equal(selected, []string{"chosen"}) {
		t.Fatalf("selected %v", selected)
	}
}

func TestInitialReviewerDoesNotFollowLaterSwitches(t *testing.T) {
	link := uiLink{permissions: Permissions{ApprovalsReviewer: "auto_review", InitialOnly: true}}
	start := `{"id":1,"method":"thread/start","params":{}}`
	resume := `{"id":2,"method":"thread/resume","params":{"threadId":"chosen"}}`
	if string(link.request([]byte(start))) == start || string(link.request([]byte(resume))) != resume {
		t.Error("automatic review should apply to the first conversation only")
	}
}

// Exercise both directions, including a server request with the same ID
// as the outstanding resume. Only the response can select a thread.
func TestServeUI(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	upstream := filepath.Join(dir, "app.sock")
	listener, err := net.Listen("unix", upstream)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var upgrade websocket.Upgrader
	connected := make(chan *websocket.Conn, 1)
	go http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrade.Upgrade(w, r, nil)
		if err == nil {
			connected <- conn
		}
	}))
	selected := make(chan string, 1)
	socket := filepath.Join(dir, "ui.sock")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	proxy, err := ServeUI(ctx, socket, upstream, Permissions{Sandbox: "read-only"}, func(id string) { selected <- id }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	ui, err := dialSocket(ctx, socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ui.Close()
	var app *websocket.Conn
	select {
	case app = <-connected:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer app.Close()
	deadline, _ := ctx.Deadline()
	send := func(from, to *websocket.Conn, msg string) string {
		t.Helper()
		from.SetWriteDeadline(deadline)
		to.SetReadDeadline(deadline)
		if err := from.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
			t.Fatal(err)
		}
		_, got, err := to.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
	got := send(ui, app, `{"id":7,"method":"thread/resume","params":{"threadId":"saved"}}`)
	if !strings.Contains(got, `"sandbox":"read-only"`) {
		t.Fatalf("resume: %s", got)
	}
	for _, msg := range []string{
		`{"id":7,"method":"item/commandExecution/requestApproval","params":{}}`,
		`{"id":7,"result":{"thread":{"id":"saved"}}}`,
	} {
		if got := send(app, ui, msg); got != msg {
			t.Fatalf("changed response: %s", got)
		}
	}
	select {
	case id := <-selected:
		if id != "saved" {
			t.Fatal(id)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestMissingThreadRequiresExactResumeError(t *testing.T) {
	var got []string
	link := uiLink{missing: func(id string) { got = append(got, id) }}
	for _, response := range []string{
		`{"id":1,"error":{"code":-32600,"message":"no rollout found for thread id other"}}`,
		`{"id":2,"error":{"code":-32600,"message":"no rollout found for thread id original"}}`,
		`{"id":1,"error":{"code":-32600,"message":"cannot sign in"}}`,
		`{"id":1,"error":{"code":-32600,"message":"no rollout found for thread id original"}}`,
	} {
		link.request([]byte(`{"id":1,"method":"thread/resume","params":{"threadId":"original"}}`))
		link.response([]byte(response))
	}
	if !slices.Equal(got, []string{"original"}) {
		t.Fatal(got)
	}
}
