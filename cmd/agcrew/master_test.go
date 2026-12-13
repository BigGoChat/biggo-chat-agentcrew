package main

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/master"
)

// writeAgent puts a changed record back where rememberAgent wrote it.
func writeAgent(r agentRecord) error {
	return config.WriteJSON(agentPath(r.ServerURL, r.OwnerID, r.SessionKey), r)
}

// aMaster is an AgentMaster that starts nothing: it notes what it was
// asked to bring back and answers as told.
func aMaster(t *testing.T) (*agentMaster, *[]string) {
	t.Helper()
	var brought []string
	m := newAgentMaster()
	m.allowLocal(func(string, string) bool { return true })
	m.log = func(string) {}
	m.bring = func(r agentRecord) (bool, bool, error) {
		brought = append(brought, r.Codename)
		return true, false, nil
	}
	return m, &brought
}

func TestTheAgentMasterBringsBackOnlyWhatWasOnlineFromHere(t *testing.T) {
	stateDir(t)
	t.Chdir(t.TempDir())
	const server = "https://chat.example"
	launchedAs(t, "codex")
	rememberAgent(server, "owner", "key-one", "api-9z8y7x")
	rememberAgent("https://other.example", "owner", "key-two", "docs-aaaaaa")
	// Its launcher is this very process: it runs.
	rememberAgent(server, "owner", "key-three", "web-1a2b3c")
	ended := func(codename string) {
		for _, r := range knownAgents(server, "owner") {
			if r.Codename == codename {
				r.PID = 0
				if err := writeAgent(r); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	ended("api-9z8y7x")

	m, brought := aMaster(t)
	ask := func(name string) master.Reply {
		return m.handle(master.Request{Do: master.DoWake, OwnerID: "owner", Server: server, Name: name, From: "web-1a2b3c"})
	}
	if reply := ask("@API-9z8y7x"); reply.Result != master.Online || len(*brought) != 1 || (*brought)[0] != "api-9z8y7x" {
		t.Fatalf("an ended agent: %+v, brought back %v", reply, *brought)
	}
	if reply := ask("api-9"); reply.Result != master.Unknown {
		t.Errorf("the start of a codename: %+v, want it not to be known", reply)
	}
	if reply := ask("docs-aaaaaa"); reply.Result != master.Unknown {
		t.Errorf("an agent of another server: %+v", reply)
	}
	if reply := ask("web-1a2b3c"); reply.Result != master.Running || reply.Detail != master.StateOwn {
		t.Errorf("an agent whose launcher runs: %+v", reply)
	}
	if len(*brought) != 1 {
		t.Errorf("brought back %v, want only the ended one", *brought)
	}

	status := m.handle(master.Request{Do: master.DoStatus, OwnerID: "owner", Server: server})
	states := map[string]string{}
	for _, agent := range status.Agents {
		states[agent.Codename] = agent.CLI + " " + agent.State
	}
	if status.Result != master.Listed || len(states) != 2 || states["api-9z8y7x"] != "codex "+master.StateEnded || states["web-1a2b3c"] != "codex "+master.StateOwn {
		t.Errorf("status = %+v", status)
	}

	m.bring = func(agentRecord) (bool, bool, error) { return false, false, errors.New("the directory is gone") }
	if reply := ask("api-9z8y7x"); reply.Result != master.Failed || reply.Detail != "" {
		t.Errorf("one that cannot be started: %+v", reply)
	}
	m.bring = func(agentRecord) (bool, bool, error) { return false, false, nil }
	if reply := ask("api-9z8y7x"); reply.Result != master.NotOnline {
		t.Errorf("one that does not come online: %+v", reply)
	}
	m.bring = func(agentRecord) (bool, bool, error) { return true, true, nil }
	if reply := ask("api-9z8y7x"); reply.Result != master.OnlineFresh {
		t.Errorf("one that comes back in a new conversation: %+v", reply)
	}
}

func TestAnAgentMayOnlyAskSoOften(t *testing.T) {
	stateDir(t)
	t.Chdir(t.TempDir())
	const server = "https://chat.example"
	launchedAs(t, "codex")
	rememberAgent(server, "owner", "key-one", "api-9z8y7x")
	for _, r := range knownAgents(server, "owner") {
		r.PID = 0
		if err := writeAgent(r); err != nil {
			t.Fatal(err)
		}
	}
	m, brought := aMaster(t)
	now := time.Now()
	m.now = func() time.Time { return now }
	ask := func(from string) string {
		return m.handle(master.Request{Do: master.DoWake, OwnerID: "owner", Server: server, Name: "api-9z8y7x", From: from}).Result
	}
	for i := range wakesPerAgent {
		if result := ask("web-1a2b3c"); result != master.Online {
			t.Fatalf("request %d: %s", i+1, result)
		}
	}
	if result := ask("web-1a2b3c"); result != master.Limited {
		t.Errorf("one more than may be asked: %s", result)
	}
	if result := ask("docs-aaaaaa"); result != master.Online {
		t.Errorf("another agent's first request: %s", result)
	}
	now = now.Add(wakeWindow + time.Second)
	if result := ask("web-1a2b3c"); result != master.Online {
		t.Errorf("after the wait: %s", result)
	}
	if want := wakesPerAgent + 2; len(*brought) != want {
		t.Errorf("brought back %d times, want %d", len(*brought), want)
	}

	m.maxSessions = 0
	if reply := m.handle(master.Request{Do: master.DoWake, OwnerID: "owner", Server: server, Name: "api-9z8y7x", From: "new-000000"}); reply.Result != master.Full || reply.Detail != fmt.Sprint(0) {
		t.Errorf("with as many sessions as may run: %+v", reply)
	}
}

func TestMasterScopesStatusAndWakeToOwner(t *testing.T) {
	stateDir(t)
	const server = "https://chat.example"
	for _, r := range []agentRecord{
		{ServerURL: server, OwnerID: "a", SessionKey: "one", Codename: "api-one", CLI: "codex"},
		{ServerURL: server, OwnerID: "b", SessionKey: "two", Codename: "api-two", CLI: "codex"},
		{ServerURL: server, SessionKey: "old", Codename: "api-old", CLI: "codex"},
	} {
		if err := writeAgent(r); err != nil {
			t.Fatal(err)
		}
	}
	m, brought := aMaster(t)
	for _, id := range []string{"", "a", "b"} {
		got := m.handle(master.Request{Do: master.DoStatus, Server: server, OwnerID: id}).Agents
		if id == "" && len(got) != 0 || id != "" && (len(got) != 1 || got[0].Codename != map[string]string{"a": "api-one", "b": "api-two"}[id]) {
			t.Fatalf("owner %q got %+v", id, got)
		}
	}
	for _, name := range []string{"api-old", "api-one"} {
		if result, _ := m.ownerWake(server, "b", name); result != master.Unknown {
			t.Fatal(result)
		}
		if reply := m.handle(master.Request{Do: master.DoWake, Server: server, OwnerID: "b", Name: name}); reply.Result != master.Unknown {
			t.Fatal(reply)
		}
	}
	if len(*brought) != 0 {
		t.Fatal(*brought)
	}
}

func TestMasterReservesLastSlotUntilBringReturns(t *testing.T) {
	stateDir(t)
	const server = "https://chat.example"
	for _, key := range []string{"one", "two"} {
		if err := writeAgent(agentRecord{ServerURL: server, OwnerID: "a", SessionKey: key, Codename: key, CLI: "codex"}); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := aMaster(t)
	m.maxSessions = 1
	entered, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	m.bring = func(r agentRecord) (bool, bool, error) {
		if r.SessionKey == "one" {
			close(entered)
			<-finish
		}
		return false, false, errors.New("private output")
	}
	go func() { defer close(done); m.ownerWake(server, "a", "one") }()
	<-entered
	result, _ := m.ownerWake(server, "a", "two")
	close(finish)
	<-done
	if result != master.Full {
		t.Fatalf("second request = %s", result)
	}
	if result, detail := m.ownerWake(server, "a", "two"); result != master.Failed || detail != "" {
		t.Fatalf("failed launch held a slot or leaked output: %q %q", result, detail)
	}
}

func TestMasterReportsOnlyThisOwnersLocalSessions(t *testing.T) {
	stateDir(t)
	t.Chdir(t.TempDir())
	const site = "https://chat.example"
	launchedAs(t, "codex")
	rememberAgent(site, "owner", "k1", "live-123456")
	rememberAgent(site, "other", "k1", "other-123456")
	rememberAgent("https://other.example", "owner", "k3", "elsewhere-123456")
	for _, name := range []string{"live-123456", "legacy-123456"} {
		if err := config.WriteJSON(hashed("agents", site+"\n"+name), agentRecord{ServerURL: site, SessionKey: name, Codename: name, CLI: "codex", Directory: "."}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pickAgent([]string{"live-123456"}, knownAgents(site, "owner")); err != nil {
		t.Fatal(err)
	}
	if err := writeAgent(agentRecord{ServerURL: site, OwnerID: "owner", SessionKey: "k5", Codename: "ended-123456", Directory: ".", CLI: "codex"}); err != nil {
		t.Fatal(err)
	}
	names := reportAgents(site, "owner")
	if len(names) != 2 || names[0] != "live-123456" || names[1] != "ended-123456" || len(reportAgents(site, "")) != 0 {
		t.Fatal(names)
	}
	m, brought := aMaster(t)
	if result, _ := m.ownerWake(site, "other", "ended-123456"); result != master.Unknown || len(*brought) != 0 {
		t.Fatal(result)
	}
}
