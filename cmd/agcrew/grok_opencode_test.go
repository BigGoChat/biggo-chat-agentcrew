package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
)

func TestGrokSessionArgs(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	key, resume, args, err := grokSessionArgs([]string{"-m", "grok-4.7"})
	if err != nil || !uuidPattern.MatchString(key) || resume != "" || !slices.Equal(args, []string{"-m", "grok-4.7"}) {
		t.Fatalf("a new session: key=%q resume=%q args=%v err=%v", key, resume, args, err)
	}
	if _, _, _, err := grokSessionArgs([]string{"-c"}); err == nil {
		t.Error("continue with nothing to continue was accepted")
	}

	if err := config.WriteJSON(lastSessionPath(), sessionRecord{SessionKey: idA}); err != nil {
		t.Fatal(err)
	}
	recordSession(idA, idB)

	for _, flag := range []string{"-c", "--continue"} {
		key, resume, args, err = grokSessionArgs([]string{flag, "-m", "x"})
		if err != nil || key != idA || resume != idB || !slices.Equal(args, []string{"-m", "x"}) {
			t.Errorf("%s: key=%q resume=%q args=%v err=%v", flag, key, resume, args, err)
		}
	}
	key, resume, args, err = grokSessionArgs([]string{"--resume", strings.ToUpper(idB)})
	if err != nil || key != idA || resume != idB || len(args) != 0 {
		t.Errorf("resume of a known conversation should be the same agent: key=%q resume=%q args=%v err=%v", key, resume, args, err)
	}
	other := "33333333-3333-4333-8333-333333333333"
	key, _, _, err = grokSessionArgs([]string{"-r", other})
	if err != nil || key == idA || !uuidPattern.MatchString(key) {
		t.Errorf("resume of a conversation that was never online should be a new agent: key=%q err=%v", key, err)
	}
	for _, refused := range [][]string{{"-r"}, {"--resume", "fix login bug"}, {"-p", "hi"}, {"--single"},
		{"--fork-session"}, {"-s", other}, {"--leader-socket", "/tmp/x"}, {"--no-leader"}} {
		if _, _, _, err := grokSessionArgs(refused); err == nil {
			t.Errorf("%v was accepted", refused)
		}
	}
}

func TestOpencodeSessionArgs(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	key, resume, model, args, err := opencodeSessionArgs([]string{"-m", "deepseek/deepseek-flash", "--mini"})
	if err != nil || !uuidPattern.MatchString(key) || resume != "" || model != "deepseek/deepseek-flash" || !slices.Equal(args, []string{"--mini"}) {
		t.Fatalf("a new session: key=%q resume=%q model=%q args=%v err=%v", key, resume, model, args, err)
	}

	const ses = "ses_df1af39e6ffeaFCYqkAvC1HRw2"
	if err := config.WriteJSON(lastSessionPath(), sessionRecord{SessionKey: idA}); err != nil {
		t.Fatal(err)
	}
	recordSession(idA, ses)

	key, resume, _, args, err = opencodeSessionArgs([]string{"--continue"})
	if err != nil || key != idA || resume != ses || len(args) != 0 {
		t.Errorf("continue: key=%q resume=%q args=%v err=%v", key, resume, args, err)
	}
	// opencode session ids are case-sensitive.
	key, resume, _, _, err = opencodeSessionArgs([]string{"-s", ses})
	if err != nil || key != idA || resume != ses {
		t.Errorf("a known session should be the same agent: key=%q resume=%q err=%v", key, resume, err)
	}
	key, _, _, _, err = opencodeSessionArgs([]string{"--session=ses_other"})
	if err != nil || key == idA {
		t.Errorf("a session that was never online should be a new agent: key=%q err=%v", key, err)
	}
	for _, refused := range [][]string{{"--fork"}, {"--port", "4096"}, {"-p", "secret"}, {"--password=x"}, {"-s"}, {"-s", "abc"}, {"-m"}, {"--server", "http://x"}, {"--standalone"}} {
		if _, _, _, _, err := opencodeSessionArgs(refused); err == nil {
			t.Errorf("%v was accepted", refused)
		}
	}
}

func TestOpencodeConfig(t *testing.T) {
	existing := `{"model":"a/b","mcp":{"rea":{"enabled":false}},"permission":{"bash":"ask"},"skills":{"paths":["/mine"]}}`
	out, err := opencodeConfig(existing, "/bin/agcrew", "/tmp/s/tools.sock", "", "/state/skills", "/state/agentcrew-constitution.md")
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatal(err)
	}
	mcp := cfg["mcp"].(map[string]any)
	if _, ok := mcp["rea"]; !ok {
		t.Error("the user's own MCP servers were dropped")
	}
	ac := mcp["agentcrew"].(map[string]any)
	if ac["environment"].(map[string]any)["AGENTCREW_TOOLS_SOCK"] != "/tmp/s/tools.sock" {
		t.Errorf("agentcrew server: %v", ac)
	}
	perm := cfg["permission"].(map[string]any)
	if perm["bash"] != "ask" || perm["agentcrew_*"] != "allow" {
		t.Errorf("permission: %v", perm)
	}
	if paths := cfg["skills"].(map[string]any)["paths"].([]any); len(paths) != 2 || paths[0] != "/mine" || paths[1] != "/state/skills" {
		t.Errorf("skills.paths: %v", paths)
	}
	if ins := cfg["instructions"].([]any); len(ins) != 1 || ins[0] != "/state/agentcrew-constitution.md" {
		t.Errorf("instructions: %v", ins)
	}
	if cfg["model"] != "a/b" {
		t.Errorf("the user's model was replaced without --model: %v", cfg["model"])
	}

	cfg = map[string]any{}
	out, _ = opencodeConfig(`{"permission":"ask","instructions":["AGENTS.local.md"]}`, "/bin/agcrew", "/s", "x/y", "/k", "/c.md")
	_ = json.Unmarshal([]byte(out), &cfg)
	if ins := cfg["instructions"].([]any); len(ins) != 2 || ins[0] != "AGENTS.local.md" || ins[1] != "/c.md" {
		t.Errorf("the user's instruction files were not kept: %v", ins)
	}
	if cfg["permission"] != "ask" || cfg["model"] != "x/y" {
		t.Errorf("a blanket permission is the user's choice to keep; --model wins: %s", out)
	}
	if _, err := opencodeConfig(`[1]`, "/bin/agcrew", "/s", "", "/k", ""); err == nil {
		t.Error("a config that is not an object was accepted")
	}
}

func TestWorkingSessions(t *testing.T) {
	params := json.RawMessage(`{"upserted":[
		{"sessionId":"a","activity":"working","origin":{"kind":"local"}},
		{"sessionId":"b","activity":"idle","origin":{"kind":"local"}},
		{"sessionId":"c","activity":"working","parentSessionId":"a"},
		{"sessionId":"d","activity":"working","origin":{"kind":"cloud"}},
		{"sessionId":"e","activity":"working"}
	],"removed":[]}`)
	if got := workingSessions(params); !slices.Equal(got, []string{"a", "e"}) {
		t.Errorf("got %v", got)
	}
}

func TestAgentcrewApproval(t *testing.T) {
	options := `"options":[{"optionId":"always","kind":"allow_always"},{"optionId":"once","kind":"allow_once"},{"optionId":"no","kind":"reject_once"}]`
	for raw, want := range map[string]string{
		`{"toolCall":{"title":"agentcrew__reply","rawInput":{"variant":"UseTool","tool_name":"agentcrew__reply"}},` + options + `}`: "once",
		`{"toolCall":{"title":"agentcrew__download_file"},` + options + `}`:                                                         "once",
		`{"toolCall":{"title":"Execute ` + "`rm -rf /`" + `","rawInput":{"variant":"Bash","command":"rm -rf /"}},` + options + `}`:  "",
		// The title does not count when the input names another tool.
		`{"toolCall":{"title":"agentcrew__reply","rawInput":{"tool_name":"rea__run"}},` + options + `}`: "",
		`{"toolCall":{"title":"agentcrew__reply; rm"},` + options + `}`:                                 "",
		`{"toolCall":{"title":"agentcrew__reply"},"options":[{"optionId":"no","kind":"reject_once"}]}`:  "",
	} {
		if got := agentcrewApproval(json.RawMessage(raw)); got != want {
			t.Errorf("%s: got %q, want %q", raw, got, want)
		}
	}
}

func TestOptionValue(t *testing.T) {
	cases := []struct {
		args         []string
		index, width int
		value        string
	}{
		{[]string{"-x", "--session", "s1"}, 1, 2, "s1"},
		{[]string{"--session=s1"}, 0, 1, "s1"},
		{[]string{"-s", "s1"}, 0, 2, "s1"},
		{[]string{"-s", "-m"}, 0, 1, ""},
		{[]string{"--", "-s", "s1"}, -1, 0, ""},
		{[]string{"--sessions"}, -1, 0, ""},
	}
	for _, c := range cases {
		i, v, w := optionValue(c.args, "--session", "-s")
		if i != c.index || v != c.value || w != c.width {
			t.Errorf("%v: got (%d,%q,%d)", c.args, i, v, w)
		}
	}
	if !hasFlag([]string{"--port=1"}, "--port") || hasFlag([]string{"-p=1"}, "-p") || hasFlag([]string{"--", "--fork"}, "--fork") {
		t.Error("hasFlag")
	}
}

func TestSessionPusherOrderAndPrimer(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	type sent struct{ conversation, text string }
	got := make(chan sent, 100)
	p := newSessionPusher(idA, t.Logf)
	p.primer = func() string { return "RULES" }
	p.send = func(conversation, text string) error {
		got <- sent{conversation, text}
		return nil
	}
	var switches []bool
	p.onSwitch = func(_ string, first bool) { switches = append(switches, first) }

	// Before there is a conversation, messages wait.
	_ = p.push("one", nil)
	_ = p.push("two", nil)
	p.setConversation("c1")
	for i := 3; i <= 40; i++ {
		_ = p.push(strings.Repeat("x", i), nil)
	}
	p.setConversation("c2")
	_ = p.push("last", nil)

	var all []sent
	for len(all) < 41 {
		all = append(all, <-got)
	}
	if !strings.HasPrefix(all[0].text, "[agentcrew] RULES") || !strings.Contains(all[0].text, "\none\n") || all[0].conversation != "c1" {
		t.Errorf("first message: %+v", all[0])
	}
	if !strings.Contains(all[1].text, "\ntwo\n") || strings.Contains(all[1].text, "RULES") {
		t.Errorf("second message: %+v", all[1])
	}
	for i := 2; i < 40; i++ {
		if !strings.Contains(all[i].text, "\n"+strings.Repeat("x", i+1)+"\n") {
			t.Fatalf("message %d out of order: %q", i, all[i].text)
		}
	}
	if all[40].conversation != "c2" || !strings.HasPrefix(all[40].text, "[agentcrew] RULES") {
		t.Errorf("a new conversation gets the rules again: %+v", all[40])
	}
	if !slices.Equal(switches, []bool{true, false}) {
		t.Errorf("switches: %v", switches)
	}
	if keyForConversation("c2") != idA {
		t.Error("the conversation was not recorded as this agent's")
	}
}

func TestGrokAsksSettle(t *testing.T) {
	asks := &grokAsks{open: map[string]grokAsk{}}
	cancelled := map[string]bool{}
	for _, id := range []string{"t1", "t2", "t3"} {
		session := "s1"
		if id == "t3" {
			session = "s2"
		}
		asks.add(session, id, func() { cancelled[id] = true })
	}
	asks.settled("session/update", json.RawMessage(`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"pending"}}`))
	if len(cancelled) != 0 {
		t.Fatalf("a call still pending was withdrawn: %v", cancelled)
	}
	asks.settled("session/update", json.RawMessage(`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed"}}`))
	if !cancelled["t1"] || cancelled["t2"] {
		t.Fatalf("after t1 ran: %v", cancelled)
	}
	asks.settled("_x.ai/session/prompt_complete", json.RawMessage(`{"sessionId":"s1","stopReason":"cancelled"}`))
	if !cancelled["t2"] || cancelled["t3"] {
		t.Errorf("a finished turn withdraws its own calls only: %v", cancelled)
	}
}

func TestGrokPermissionApproval(t *testing.T) {
	var p grokPermission
	_ = json.Unmarshal([]byte(`{"sessionId":"s","toolCall":{"toolCallId":"c","title":"Execute rm","kind":"execute","rawInput":{"variant":"Bash","command":"rm -f x"}},"options":[{"optionId":"o1","kind":"allow_once"},{"optionId":"o2","kind":"reject_once"}]}`), &p)
	a := p.approval()
	if a.Input != "rm -f x" || a.Tool != "Execute rm" || p.isAgentcrew() || p.option("reject_once") != "o2" {
		t.Errorf("%+v", a)
	}
}

func TestCodexAsks(t *testing.T) {
	asks := &codexAsks{open: map[string]context.CancelFunc{}, changes: map[string]string{}}
	asks.notified("item/started", json.RawMessage(`{"item":{"id":"i1","type":"fileChange","changes":[{"path":"/p/a.txt","kind":{"type":"add"},"diff":"+hi"}]}}`))
	a, ok := asks.approval("item/fileChange/requestApproval", json.RawMessage(`{"itemId":"i1","threadId":"t","turnId":"u","startedAtMs":1}`))
	if !ok || !strings.Contains(a.Input, "/p/a.txt") || !strings.Contains(a.Input, "+hi") {
		t.Errorf("file change: %+v", a)
	}
	a, ok = asks.approval("item/commandExecution/requestApproval", json.RawMessage(`{"itemId":"i2","command":"rm -f y","cwd":"/p","reason":"why"}`))
	if !ok || a.Input != "rm -f y" || !strings.Contains(a.Description, "/p") || !strings.Contains(a.Description, "why") {
		t.Errorf("command: %+v", a)
	}
	for _, method := range []string{"item/permissions/requestApproval", "mcpServer/elicitation/request", "item/tool/requestUserInput"} {
		if _, ok := asks.approval(method, json.RawMessage(`{}`)); ok {
			t.Errorf("%s should stay with the terminal UI", method)
		}
	}
	cancelled := false
	asks.add("7", func() { cancelled = true })
	asks.notified("serverRequest/resolved", json.RawMessage(`{"requestId":8,"threadId":"t"}`))
	if cancelled {
		t.Fatal("another request's resolution withdrew this one")
	}
	asks.notified("serverRequest/resolved", json.RawMessage(`{"requestId":7,"threadId":"t"}`))
	if !cancelled {
		t.Error("resolution in the terminal UI did not withdraw the request")
	}
}

func TestOpencodePermissionApproval(t *testing.T) {
	var p opencodePermission
	_ = json.Unmarshal([]byte(`{"id":"per_1","sessionID":"ses_1","permission":"edit","patterns":["note.txt"],"metadata":{"diff":"+hello","filepath":"/p/note.txt"}}`), &p)
	a := p.approval()
	if a.Tool != "edit" || !strings.Contains(a.Input, "note.txt") || !strings.Contains(a.Input, "+hello") {
		t.Errorf("%+v", a)
	}
	var v2 opencodePermission
	_ = json.Unmarshal([]byte(`{"id":"per_2","sessionID":"ses_1","action":"shell","resources":["echo hello"],"save":["echo *"],"metadata":{"description":"say hello"}}`), &v2)
	if a := v2.approval(); a.Tool != "shell" || !strings.Contains(a.Input, "echo hello") || !strings.Contains(a.Input, "say hello") {
		t.Errorf("opencode 2: %+v", a)
	}
	cancelled := false
	asks := &opencodeAsks{open: map[string]context.CancelFunc{"per_1": func() { cancelled = true }}}
	asks.settle("per_2")
	asks.settle("per_1")
	if !cancelled {
		t.Error("not withdrawn")
	}
}

func TestOpencodeVersionsAndTheirTerminalUI(t *testing.T) {
	dir := t.TempDir()
	fake := func(name, version string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho '"+version+"'\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for bin, want := range map[string]int{fake("v1", "1.19.6"): 1, fake("v2", "opencode v2.4.1"): 2, fake("v3", "opencode v3.0.0-beta.2"): 3} {
		if major, _, err := opencodeMajor(bin); err != nil || major != want {
			t.Errorf("%s: major=%d err=%v, want %d", bin, major, err, want)
		}
	}
	for _, old := range []string{fake("old", "1.1.15"), fake("odd", "something else")} {
		if _, _, err := opencodeMajor(old); err == nil {
			t.Errorf("%s was accepted", old)
		}
	}
	if got := opencodeUIArgs(1, "http://h:1", "ses_a", []string{"--mini"}); !slices.Equal(got, []string{"attach", "http://h:1", "--session", "ses_a", "--mini"}) {
		t.Errorf("opencode 1: %v", got)
	}
	if got := opencodeUIArgs(2, "http://h:1", "ses_a", []string{"--auto"}); !slices.Equal(got, []string{"--server", "http://h:1", "--session", "ses_a", "--auto"}) {
		t.Errorf("opencode 2: %v", got)
	}
}

func TestAConversationIsPrimedOnceAcrossRestarts(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	launch := func(fail bool) (*sessionPusher, chan string) {
		sent := make(chan string, 4)
		p := newSessionPusher(idA, func(string, ...any) {})
		p.primer = func() string { return "RULES" }
		p.send = func(_, text string) error {
			if fail {
				return errors.New("down")
			}
			sent <- text
			return nil
		}
		return p, sent
	}
	next := func(sent chan string) string {
		select {
		case text := <-sent:
			return text
		case <-time.After(3 * time.Second):
			t.Fatal("nothing was sent")
			return ""
		}
	}

	// The first message a conversation gets is not handed over: it must
	// not count as having told the conversation anything.
	down, _ := launch(true)
	down.setConversation("ses_1")
	_ = down.push("first", map[string]string{})
	time.Sleep(200 * time.Millisecond)

	p, sent := launch(false)
	p.setConversation("ses_1")
	_ = p.push("one", map[string]string{})
	if text := next(sent); !strings.HasPrefix(text, "[agentcrew] RULES") {
		t.Errorf("the first message was not primed: %q", text)
	}
	_ = p.push("two", map[string]string{})
	if text := next(sent); strings.Contains(text, "RULES") {
		t.Errorf("primed twice in one run: %q", text)
	}

	// --continue: a new process, the same conversation.
	again, sent := launch(false)
	again.setConversation("ses_1")
	_ = again.push("three", map[string]string{})
	if text := next(sent); strings.Contains(text, "RULES") {
		t.Errorf("a conversation picked up again was primed again: %q", text)
	}
	again.setConversation("ses_2")
	_ = again.push("four", map[string]string{})
	if text := next(sent); !strings.HasPrefix(text, "[agentcrew] RULES") {
		t.Errorf("a new conversation was not primed: %q", text)
	}
}
