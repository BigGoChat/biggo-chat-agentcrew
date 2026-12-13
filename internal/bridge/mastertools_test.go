package bridge

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/master"
)

// anAgentMaster answers at a socket with what answer returns.
func anAgentMaster(t *testing.T, answer func(master.Request) master.Reply) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "bridge-")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "m.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = master.Serve(ctx, socket, answer, nil)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		os.RemoveAll(dir)
	})
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if conn, err := net.Dial("unix", socket); err == nil {
			conn.Close()
			return socket
		}
	}
	t.Fatal("nothing listens at the socket")
	return ""
}

func toolNames(b *Bridge) string {
	var names []string
	for _, tool := range b.tools() {
		names = append(names, tool.Name)
	}
	return strings.Join(names, " ")
}

func TestToolsForTheAgentMasterAreThereOnlyWithOne(t *testing.T) {
	b, _ := newAskBridge(t)
	if names := toolNames(b); strings.Contains(names, "wake_agent") || strings.Contains(names, "agent_status") {
		t.Errorf("without an AgentMaster to ask the tools are %s", names)
	}
	b.opt.Master = filepath.Join(t.TempDir(), "nobody.sock")
	if names := toolNames(b); !strings.Contains(names, "wake_agent") || !strings.Contains(names, "agent_status") {
		t.Errorf("with one the tools are %s", names)
	}
	_, err := b.toolWakeAgent(context.Background(), json.RawMessage(`{"codename":"api-9z8y7x"}`))
	if err == nil || !strings.Contains(err.Error(), "agcrew master") {
		t.Errorf("with none running: %v, want to be told how the owner starts it", err)
	}
}

func TestWakeAgentAsksForTheNamedAgentAndSaysHowItWent(t *testing.T) {
	b, _ := newAskBridge(t)
	var asked []master.Request
	result, detail := master.Online, ""
	b.opt.Master = anAgentMaster(t, func(r master.Request) master.Reply {
		asked = append(asked, r)
		return master.Reply{Result: result, Detail: detail, Host: "buildbox"}
	})
	wake := func(name string) (string, error) {
		raw, _ := json.Marshal(map[string]string{"codename": name})
		return b.toolWakeAgent(context.Background(), raw)
	}

	out, err := wake(" @API-9z8y7x ")
	if err != nil || !strings.Contains(out, "online again") || !strings.Contains(out, "@api-9z8y7x") {
		t.Fatalf("wake = %q, %v", out, err)
	}
	if len(asked) != 1 || asked[0].OwnerID != "owner" || asked[0].Do != master.DoWake || asked[0].Name != "api-9z8y7x" || asked[0].From != "web-1a2b3c" || asked[0].Server != b.opt.Config.ServerURL {
		t.Fatalf("the AgentMaster was asked %+v", asked)
	}
	if _, err := wake("web-1a2b3c"); err == nil || len(asked) != 1 {
		t.Errorf("waking itself: %v, asked %d times", err, len(asked))
	}

	for _, c := range []struct{ result, detail, want string }{
		{master.OnlineFresh, "", "new conversation"},
		{master.NotOnline, "", "agcrew attach api-9z8y7x"},
		{master.Running, master.StateOnline, "running already"},
		{master.Running, master.StateWaiting, "not online"},
	} {
		result, detail = c.result, c.detail
		if out, err := wake("api-9z8y7x"); err != nil || !strings.Contains(out, c.want) {
			t.Errorf("%s %s: %q, %v, want %q in it", c.result, c.detail, out, err, c.want)
		}
	}
	for _, c := range []struct{ result, detail, want string }{
		{master.Unknown, "", "agent_status"},
		{master.Limited, "", "refused"},
		{master.Full, "30", "30 sessions"},
		{master.Failed, "private log", "AgentMaster log"},
	} {
		result, detail = c.result, c.detail
		if out, err := wake("api-9z8y7x"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %q, %v, want an error with %q", c.result, out, err, c.want)
		}
	}
}

func TestAgentStatusListsTheSessionsOfThisComputer(t *testing.T) {
	b, _ := newAskBridge(t)
	b.opt.Master = anAgentMaster(t, func(r master.Request) master.Reply {
		if r.Do != master.DoStatus || r.OwnerID != "owner" {
			t.Errorf("asked %+v", r)
		}
		return master.Reply{Result: master.Listed, Host: "buildbox", Agents: []master.Agent{
			{Codename: "web-1a2b3c", CLI: "claude", Dir: "/work/u/web", State: master.StateOnline},
			{Codename: "api-9z8y7x", CLI: "codex", Dir: "/work/u/api", State: master.StateEnded},
		}}
	})
	out, err := b.toolAgentStatus(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"buildbox", "- web-1a2b3c (claude, /work/u/web): this session", "- api-9z8y7x (codex, /work/u/api): ended; wake_agent brings it back"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
}
