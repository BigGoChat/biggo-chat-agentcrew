package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/agy"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/plugin"
)

func TestAgySessionArgs(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	key, resume, args, err := agySessionArgs([]string{"--model", "x", "-i", "hello"})
	if err != nil || !uuidPattern.MatchString(key) || resume != "" || !slices.Equal(args, []string{"--model", "x", "-i", "hello"}) {
		t.Fatalf("a new session: key=%q resume=%q args=%v err=%v", key, resume, args, err)
	}
	if _, _, _, err := agySessionArgs([]string{"-c"}); err == nil {
		t.Error("continue with nothing to continue was accepted")
	}

	if err := config.WriteJSON(lastSessionPath(), sessionRecord{SessionKey: idA}); err != nil {
		t.Fatal(err)
	}
	recordSession(idA, idB)

	for _, flag := range []string{"-c", "--continue"} {
		key, resume, args, err = agySessionArgs([]string{flag, "--model", "x"})
		if err != nil || key != idA || resume != idB || !slices.Equal(args, []string{"--model", "x"}) {
			t.Errorf("%s: key=%q resume=%q args=%v err=%v", flag, key, resume, args, err)
		}
	}
	for _, given := range [][]string{{"--conversation", strings.ToUpper(idB)}, {"--conversation=" + idB}, {"--resume", idB}, {"-r", idB},
		{"-r=" + idB}, {"-conversation", idB}, {"-resume=" + idB}} {
		key, resume, args, err = agySessionArgs(given)
		if err != nil || key != idA || resume != idB || len(args) != 0 {
			t.Errorf("%v should be the same agent: key=%q resume=%q args=%v err=%v", given, key, resume, args, err)
		}
	}
	// A conversation agentcrew did not start has no agentcrew tools for a
	// message sent from outside; it would read chat and never answer.
	if _, _, _, err = agySessionArgs([]string{"--conversation", "33333333-3333-4333-8333-333333333333"}); err == nil {
		t.Error("a conversation that was never online was accepted")
	}
	// agy takes a flag with one dash or two, and its value after "=" too.
	for _, refused := range [][]string{{"-r"}, {"--resume"}, {"--conversation", "last week"}, {"-p", "hi"}, {"--print", "hi"},
		{"--prompt=hi"}, {"--input-format", "stream-json"}, {"--output-format=json"}, {"--remote-agent"}, {"--log-file", "/tmp/x"},
		{"-p=hi"}, {"-print", "hi"}, {"-log-file=/tmp/x"}, {"-json-schema", "{}"},
		{"changelog"}, {"--effort", "low", "changelog"}, {"--sandbox", "conversations", "list"}, {"--model=x", "mcp", "list"}} {
		if _, _, _, err := agySessionArgs(refused); err == nil {
			t.Errorf("%v was accepted", refused)
		}
	}
	// A word that is the value of a flag, or comes after the prompt has
	// begun, is no subcommand.
	for _, fine := range [][]string{{"--model", "update"}, {"-i", "update the changelog"}, {"--", "changelog"}} {
		if _, _, args, err := agySessionArgs(fine); err != nil || !slices.Equal(args, fine) {
			t.Errorf("%v: args=%v err=%v", fine, args, err)
		}
	}
}

func TestAgyFlag(t *testing.T) {
	for arg, want := range map[string][3]string{
		"--settings": {"settings", "", "plain"}, "-settings": {"settings", "", "plain"}, "-i=fix it": {"i", "fix it", "inline"},
		"--conversation=": {"conversation", "", "inline"}, "x": {}, "-": {}, "--": {}, "---x": {}, "-=x": {}, "": {},
	} {
		name, value, inline, ok := agyFlag(arg)
		kind := map[bool]string{true: "inline", false: "plain"}[inline]
		if !ok {
			kind = ""
		}
		if got := [3]string{name, value, kind}; got != want {
			t.Errorf("%q: %v, want %v", arg, got, want)
		}
	}
	if i, value, width := agyOption([]string{"--model", "m", "-settings={}", "--", "-i", "x"}, "settings"); i != 2 || value != "{}" || width != 1 {
		t.Errorf("settings: %d %q %d", i, value, width)
	}
	if agyHas([]string{"--", "-i", "x"}, "i", "prompt-interactive") || !agyHas([]string{"-prompt-interactive=x"}, "i", "prompt-interactive") {
		t.Error("the first prompt was not recognised, or was seen after --")
	}
}

func TestAgySettings(t *testing.T) {
	rules := func(t *testing.T, settings, list string) []string {
		t.Helper()
		var parsed struct {
			Permissions map[string][]string `json:"permissions"`
		}
		if err := json.Unmarshal([]byte(settings), &parsed); err != nil {
			t.Fatalf("%q: %v", settings, err)
		}
		return parsed.Permissions[list]
	}

	settings, err := agySettings("", nil)
	if err != nil || !slices.Equal(rules(t, settings, "allow"), []string{agyToolsRule}) {
		t.Errorf("with nothing saved: %q %v", settings, err)
	}

	// The saved rules come along: a session must not lose a deny rule.
	saved := []byte(`{"model":"m","permissions":{"allow":["command(ls)"],"deny":["command(rm)"]},"trustedWorkspaces":["/w"]}`)
	settings, err = agySettings("", saved)
	if err != nil || !slices.Equal(rules(t, settings, "allow"), []string{"command(ls)", agyToolsRule}) || !slices.Equal(rules(t, settings, "deny"), []string{"command(rm)"}) {
		t.Errorf("with saved rules: %q %v", settings, err)
	}
	if strings.Contains(settings, "trustedWorkspaces") || strings.Contains(settings, `"model"`) {
		t.Errorf("more than the rules was taken from the saved settings: %q", settings)
	}

	// What the user passes wins over what is saved, and keeps its other keys.
	settings, err = agySettings(`{"model":"n","permissions":{"allow":["`+agyToolsRule+`"],"ask":["command(git push)"]}}`, saved)
	if err != nil || !slices.Equal(rules(t, settings, "allow"), []string{agyToolsRule}) || !slices.Equal(rules(t, settings, "ask"), []string{"command(git push)"}) ||
		len(rules(t, settings, "deny")) != 0 || !strings.Contains(settings, `"model":"n"`) {
		t.Errorf("with settings of the user's: %q %v", settings, err)
	}
	settings, err = agySettings(`{"model":"n"}`, saved)
	if err != nil || !slices.Equal(rules(t, settings, "deny"), []string{"command(rm)"}) || !strings.Contains(settings, `"model":"n"`) {
		t.Errorf("settings without rules still get the saved ones: %q %v", settings, err)
	}

	path := filepath.Join(t.TempDir(), "s.json")
	if err := os.WriteFile(path, []byte(`{"permissions":{"deny":["mcp(x/*)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	settings, err = agySettings(path, saved)
	if err != nil || !slices.Equal(rules(t, settings, "deny"), []string{"mcp(x/*)"}) || !slices.Equal(rules(t, settings, "allow"), []string{agyToolsRule}) {
		t.Errorf("settings from a file: %q %v", settings, err)
	}
	for _, bad := range []string{filepath.Join(t.TempDir(), "missing.json"), `{"permissions":`} {
		if _, err := agySettings(bad, saved); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestWriteAgyWorkspace(t *testing.T) {
	self := "/opt/my tools/agcrew"
	read := func(root string) map[string]string {
		t.Helper()
		files := map[string]string{}
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				data, _ := os.ReadFile(path)
				rel, _ := filepath.Rel(root, path)
				files[rel] = string(data)
			}
			return nil
		})
		return files
	}
	root := filepath.Join(t.TempDir(), "workspace")
	if err := writeAgyWorkspace(root, self); err != nil {
		t.Fatal(err)
	}
	var servers struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := config.ReadJSON(filepath.Join(root, ".agents", "mcp_config.json"), &servers); err != nil {
		t.Fatal(err)
	}
	if s := servers.MCPServers["agentcrew"]; s.Command != self || !slices.Equal(s.Args, []string{"mcp"}) {
		t.Errorf("mcp server: %+v", servers)
	}
	var hooks map[string]map[string][]struct {
		Type    string `json:"type"`
		Command string `json:"command"`
	}
	if err := config.ReadJSON(filepath.Join(root, ".agents", "hooks.json"), &hooks); err != nil {
		t.Fatal(err)
	}
	// One hook, at every model call. The command line goes through a
	// shell, so a path with a space in it has to be quoted.
	if got := hooks["agentcrew"]["PreInvocation"]; len(hooks) != 1 || len(hooks["agentcrew"]) != 1 || len(got) != 1 ||
		got[0].Type != "command" || got[0].Command != "'/opt/my tools/agcrew' hook agy" {
		t.Errorf("hooks: %+v", hooks)
	}
	files := read(root)
	if !strings.Contains(files[filepath.Join(".agents", "skills", plugin.SkillName, "SKILL.md")], "name: "+plugin.SkillName) {
		t.Errorf("skill missing: %v", files)
	}
	// Nothing of one run in it (the sockets come through the environment):
	// a resumed conversation needs it to be what it was.
	again := filepath.Join(t.TempDir(), "workspace")
	if err := writeAgyWorkspace(again, self); err != nil {
		t.Fatal(err)
	}
	for name, content := range read(again) {
		if files[name] != content || strings.Contains(content, ".sock") {
			t.Errorf("%s differs between runs or names a socket", name)
		}
	}
}

func TestAgyWorkspaceDir(t *testing.T) {
	base := t.TempDir()
	early, late := filepath.Join(base, "a"), filepath.Join(base, "z")
	for _, dir := range []string{early, late} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The first place where it sorts after the project, so that agy does
	// not run the agent's commands in it.
	project := filepath.Join(base, "m", "project")
	dir, err := agyWorkspaceDir(idA, project, []string{early, filepath.Join(base, "missing"), late})
	if err != nil || filepath.Dir(dir) != late || dir <= project {
		t.Fatalf("dir = %s, %v", dir, err)
	}
	// The same place for the same session every time, emptied of what an
	// earlier run or its agent left; another session gets its own.
	if err := os.MkdirAll(filepath.Join(dir, ".agents", "skills", "planted"), 0o700); err != nil {
		t.Fatal(err)
	}
	again, err := agyWorkspaceDir(idA, project, []string{early, late})
	if entries, _ := os.ReadDir(dir); err != nil || again != dir || len(entries) != 0 {
		t.Errorf("again = %s, %v, with %d entries left", again, err, len(entries))
	}
	if other, err := agyWorkspaceDir(idB, project, []string{early, late}); err != nil || other == dir {
		t.Errorf("another session: %s, %v", other, err)
	}
	// Nowhere sorts after the project: the first place that can be used.
	if dir, err := agyWorkspaceDir(idA, filepath.Join(base, "zz", "project"), []string{filepath.Join(base, "missing"), early}); err != nil || filepath.Dir(dir) != early {
		t.Errorf("without a place that sorts after: %s, %v", dir, err)
	}
	if _, err := agyWorkspaceDir(idA, project, []string{filepath.Join(base, "missing")}); err == nil {
		t.Error("a place that does not exist was used")
	}
	if note := agyWorkspaceNote(project, dir); !strings.Contains(note, project) || !strings.Contains(note, dir) {
		t.Errorf("note: %s", note)
	}
}

func TestEmptyOwnDirRefusesWhatIsNotThisUsersAlone(t *testing.T) {
	base := t.TempDir()
	// Open to others: someone else could have put files there.
	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	// A link in its place would send the files somewhere else.
	target, link := filepath.Join(base, "target"), filepath.Join(base, "link")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{open, link, file} {
		if err := emptyOwnDir(dir); err == nil {
			t.Errorf("%s was used", dir)
		}
	}
	if err := emptyOwnDir(target); err != nil {
		t.Errorf("a directory of this user's alone: %v", err)
	}
}

func TestAgyHookConversation(t *testing.T) {
	for payload, want := range map[string]string{
		`{"hookEventName":"PreInvocation","conversationId":"` + idA + `"}`:                     idA,
		`{"conversationId":"` + idB + `","rootConversationId":"` + strings.ToUpper(idA) + `"}`: idA,
		`{"conversationId":"../../etc"}`:                                                       "",
		`{"conversationId":"` + idA + ` and more"}`:                                            "",
		`not json`: "",
		``:         "",
	} {
		if got := agyHookConversation([]byte(payload)); got != want {
			t.Errorf("%s: %q", payload, got)
		}
	}
}

func TestAgyHooksReachTheLauncher(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "hook.sock")
	reported := make(chan string, 4)
	listener, err := serveAgyHooks(socket, func(id string) { reported <- id })
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for _, payload := range []string{"junk", `{"conversationId":"` + idA + `"}`} {
		conn, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, payload)
		conn.Close()
	}
	select {
	case id := <-reported:
		if id != idA {
			t.Errorf("reported %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing reported")
	}
	select {
	case id := <-reported:
		t.Errorf("junk was reported as %q", id)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestAgyAsksSettle(t *testing.T) {
	asks := &agyAsks{open: map[string]context.CancelFunc{}, seen: map[string]bool{}}
	if !asks.take("t:1") || asks.take("t:1") || !asks.take("t:2") {
		t.Fatal("a prompt is handled once")
	}
	cancelled := map[string]bool{}
	asks.add("t:1", func() { cancelled["t:1"] = true })
	asks.add("t:2", func() { cancelled["t:2"] = true })
	asks.settle(map[string]bool{"t:1": true, "t:2": true})
	if len(cancelled) != 0 || asks.take("t:1") {
		t.Fatalf("a prompt still waiting was withdrawn or taken again: %v", cancelled)
	}
	asks.settle(map[string]bool{"t:2": true})
	if !cancelled["t:1"] || cancelled["t:2"] {
		t.Fatalf("after t:1 was answered at the terminal: %v", cancelled)
	}
	asks.remove("t:1")
	// After a rewind a new prompt can come by the name of an old one.
	if !asks.take("t:1") {
		t.Error("a prompt by the name of one that is gone was not taken")
	}
	asks.settle(nil)
	if !cancelled["t:2"] {
		t.Error("a finished turn withdraws what it asked")
	}
	// A prompt that could not be dealt with is taken up again while it
	// still waits.
	if !asks.take("t:3") || asks.take("t:3") {
		t.Fatal("t:3")
	}
	asks.forget("t:3")
	if !asks.take("t:3") {
		t.Error("a forgotten prompt was not taken again")
	}
}

func TestAgyApproval(t *testing.T) {
	command := agy.Permission{TrajectoryID: "t", StepIndex: 5, Tool: "run_command", Action: "command", Target: "rm -rf build", Description: "Clean the build"}
	a := agyApproval(command)
	if a.Tool != "run_command" || a.Input != "rm -rf build" || !strings.Contains(a.Description, "Clean the build") || agyOwnTool(command) {
		t.Errorf("%+v", a)
	}
	if a := agyApproval(agy.Permission{Action: "mcp", Target: "other/tool"}); a.Tool != "mcp" || a.Input != "other/tool" {
		t.Errorf("without a tool name: %+v", a)
	}
	if !agyOwnTool(agy.Permission{Action: "mcp", Target: "agentcrew/reply"}) {
		t.Error("the agentcrew tools are the bridge's own")
	}
	// Only the MCP server by that name, not a command or a server that
	// merely looks like it.
	for _, p := range []agy.Permission{{Action: "command", Target: "agentcrew/reply"}, {Action: "mcp", Target: "agentcrew-evil/reply"}, {Action: "mcp", Target: "x/agentcrew/reply"}} {
		if agyOwnTool(p) {
			t.Errorf("%+v was taken for an agentcrew tool", p)
		}
	}
}

func TestAgyWaitingReadsOnlyTheLatestSteps(t *testing.T) {
	var mu sync.Mutex
	state, total, offsets, counted := agy.Running, 40, []int{}, true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/GetConversation") {
			_, _ = io.WriteString(w, `{"state":{"runState":"`+state+`"}}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/GetAllCascadeTrajectories") {
			if !counted {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, `{"trajectorySummaries":{"c1":{"stepCount":`+string(mustJSON(total))+`},"other":{}}}`)
			return
		}
		var asked struct {
			StepOffset int `json:"stepOffset"`
		}
		_ = json.NewDecoder(r.Body).Decode(&asked)
		offsets = append(offsets, asked.StepOffset)
		steps := []string{}
		for i := asked.StepOffset; i < total; i++ {
			step := `{"status":"CORTEX_STEP_STATUS_DONE"}`
			if i == total-1 {
				step = `{"status":"CORTEX_STEP_STATUS_WAITING","metadata":{"toolCall":{"name":"run_command"},"sourceTrajectoryStepInfo":{"trajectoryId":"t","stepIndex":` +
					strings.TrimSpace(string(mustJSON(i))) + `}},"requestedInteraction":{"permission":{"resource":{"action":"command","target":"ls"}}}}`
			}
			steps = append(steps, step)
		}
		if len(steps) == 0 {
			_, _ = io.WriteString(w, `{}`)
			return
		}
		_, _ = io.WriteString(w, `{"steps":[`+strings.Join(steps, ",")+`]}`)
	}))
	defer server.Close()
	client := agy.New(strings.TrimPrefix(server.URL, "http://"), "secret")
	seen := newAgySteps()
	set := func(s string, n int) { mu.Lock(); state, total = s, n; mu.Unlock() }
	look := func() []agy.Permission {
		t.Helper()
		waiting, _, ok := agyWaiting(context.Background(), client, "c1", seen, t.Logf)
		if !ok {
			t.Fatal("the server could not be asked")
		}
		return waiting
	}

	// Not even the first look reads a long conversation whole.
	if w := look(); len(w) != 1 || w[0].Key() != "t:39" {
		t.Fatalf("first look: %+v", w)
	}
	set(agy.Running, 43)
	if w := look(); len(w) != 1 || w[0].Key() != "t:42" {
		t.Fatalf("after three more steps: %+v", w)
	}
	// An idle conversation has nothing waiting and is not read at all.
	set("RUN_STATE_IDLE", 43)
	if w := look(); len(w) != 0 {
		t.Fatalf("idle: %+v", w)
	}
	// After a rewind the offset is past the end, and the steps are read
	// from the start again.
	set(agy.Running, 10)
	if w := look(); len(w) != 1 || w[0].Key() != "t:9" {
		t.Fatalf("after a rewind: %+v", w)
	}
	mu.Lock()
	if want := []int{40 - agyStepWindow, 40 - agyStepWindow, 43 - agyStepWindow, 0}; !slices.Equal(offsets, want) {
		t.Errorf("offsets asked for: %v, want %v", offsets, want)
	}
	// A server that does not say how many steps there are gets read whole.
	counted, offsets = false, nil
	mu.Unlock()
	seen = newAgySteps()
	if w := look(); len(w) != 1 || w[0].Key() != "t:9" {
		t.Fatalf("without a count: %+v", w)
	}
	mu.Lock()
	if !slices.Equal(offsets, []int{0}) {
		t.Errorf("without a count, offsets asked for: %v", offsets)
	}
	mu.Unlock()

	server.Close()
	if _, _, ok := agyWaiting(context.Background(), client, "c1", seen, t.Logf); ok {
		t.Error("a server that is gone says nothing about the prompts")
	}
}

func mustJSON(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

// followTest runs an agyFollower with a pusher whose messages are
// collected.
type followTest struct {
	reported chan string
	tools    chan struct{}
	pusher   *sessionPusher
	sent     chan [2]string

	mu       sync.Mutex
	state    string
	states   map[string]string // per conversation, over state
	err      error
	onScreen []string
}

func startAgyFollower(t *testing.T, introduced bool) *followTest {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	wait, poll := agyToolsWait, agyIdlePoll
	agyToolsWait, agyIdlePoll = 150*time.Millisecond, 5*time.Millisecond
	f := &followTest{reported: make(chan string, 16), tools: make(chan struct{}), sent: make(chan [2]string, 16),
		state: agy.Running, states: map[string]string{}}
	f.pusher = newSessionPusher(idA, t.Logf)
	f.pusher.primer = func() string { return "RULES" }
	f.pusher.send = func(conversation, text string) error {
		f.sent <- [2]string{conversation, text}
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		agyFollower{
			reported: f.reported, toolsListed: f.tools, introduced: introduced, pusher: f.pusher, logf: t.Logf,
			runState: func(conversation string) (string, error) {
				f.mu.Lock()
				defer f.mu.Unlock()
				if state, ok := f.states[conversation]; ok {
					return state, nil
				}
				return f.state, f.err
			},
			onScreen: func(conversation string) {
				f.mu.Lock()
				f.onScreen = append(f.onScreen, conversation)
				f.mu.Unlock()
			},
		}.run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		agyToolsWait, agyIdlePoll = wait, poll
	})
	return f
}

func (f *followTest) set(state string, err error) {
	f.mu.Lock()
	f.state, f.err = state, err
	f.mu.Unlock()
}

func (f *followTest) setFor(conversation, state string) {
	f.mu.Lock()
	f.states[conversation] = state
	f.mu.Unlock()
}

func (f *followTest) expectHeld(t *testing.T, why string) {
	t.Helper()
	select {
	case got := <-f.sent:
		t.Fatalf("%s, yet chat went to %s", why, got[0])
	case <-time.After(60 * time.Millisecond):
	}
}

func (f *followTest) expectSent(t *testing.T) [2]string {
	t.Helper()
	select {
	case got := <-f.sent:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("chat was not sent")
		return [2]string{}
	}
}

// expectOn waits for chat to be on the conversation.
func (f *followTest) expectOn(t *testing.T, conversation string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for f.pusher.conversation() != conversation {
		if time.Now().After(deadline) {
			t.Fatalf("chat is on %q, not %q", f.pusher.conversation(), conversation)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAgyChatWaitsForTheToolsAndTheFirstTurn(t *testing.T) {
	f := startAgyFollower(t, true)
	_ = f.pusher.push("hello", nil)
	f.reported <- idA
	f.expectHeld(t, "agy does not have the tools")
	close(f.tools)
	f.expectHeld(t, "the first turn is still running")
	f.set("", errors.New("busy"))
	f.expectHeld(t, "the state is not known")
	// A turn that was cancelled is not over until it has wound up.
	f.set(agy.Cancelling, nil)
	f.expectHeld(t, "the first turn is being cancelled")
	// The conversation is known before chat is let into it: its first
	// turn can ask for permission too.
	f.mu.Lock()
	if !slices.Equal(f.onScreen, []string{idA}) {
		t.Errorf("on screen: %v", f.onScreen)
	}
	f.mu.Unlock()
	f.set("RUN_STATE_IDLE", nil)
	got := f.expectSent(t)
	// The introduction was this conversation's first prompt.
	if got[0] != idA || strings.Contains(got[1], "RULES") || !strings.Contains(got[1], "hello") {
		t.Errorf("first message: %q", got)
	}

	// From then on a conversation is followed as soon as it is reported,
	// running or not, and is told the rules with its first message.
	f.set(agy.Running, nil)
	f.reported <- idB
	f.expectOn(t, idB)
	_ = f.pusher.push("again", nil)
	if got := f.expectSent(t); got[0] != idB || !strings.HasPrefix(got[1], "[agentcrew] RULES") {
		t.Errorf("after a new conversation: %q", got)
	}
}

func TestAgyChatGoesInWhenTheToolsNeverCome(t *testing.T) {
	f := startAgyFollower(t, false)
	f.set("RUN_STATE_IDLE", nil)
	_ = f.pusher.push("hello", nil)
	// Before any turn there is no conversation to send to, however long
	// that takes.
	f.expectHeld(t, "no conversation was reported")
	f.reported <- idA
	f.expectHeld(t, "the wait for the tools has only begun")
	got := f.expectSent(t)
	// No introduction went first here, so the rules go with the message.
	if got[0] != idA || !strings.HasPrefix(got[1], "[agentcrew] RULES") {
		t.Errorf("message: %q", got)
	}
}

func TestAgyChatFollowsTheLatestConversationReportedWhileWaiting(t *testing.T) {
	f := startAgyFollower(t, true)
	f.set("RUN_STATE_IDLE", nil)
	_ = f.pusher.push("hello", nil)
	f.reported <- idA
	f.reported <- idB
	time.Sleep(20 * time.Millisecond)
	close(f.tools)
	if got := f.expectSent(t); got[0] != idB {
		t.Errorf("chat went to %s", got[0])
	}
}

func TestAgyChatStaysOffAConversationTheUserHasLeft(t *testing.T) {
	f := startAgyFollower(t, true)
	f.set("RUN_STATE_IDLE", nil)
	close(f.tools)
	f.reported <- idA
	f.expectOn(t, idA)

	// A turn is running in A (chat started it after the user cleared the
	// screen) when the user types into B. The hook goes on naming A for
	// every model call of that turn; chat must not follow it back.
	f.setFor(idA, agy.Running)
	f.reported <- idB
	f.expectOn(t, idB)
	for range 3 {
		f.reported <- idA
	}
	time.Sleep(40 * time.Millisecond)
	if on := f.pusher.conversation(); on != idB {
		t.Fatalf("chat went back to %s", on)
	}
	// Once that turn is over, a report from A is the user having gone
	// back to it.
	f.setFor(idA, "RUN_STATE_IDLE")
	time.Sleep(40 * time.Millisecond)
	f.reported <- idA
	f.expectOn(t, idA)
	// Leaving a conversation that is idle needs no such care.
	f.reported <- idB
	f.expectOn(t, idB)
	f.reported <- idA
	f.expectOn(t, idA)
}
