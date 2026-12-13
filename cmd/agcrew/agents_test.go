package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
)

func TestLaunchOptionsLeaveOutWhatChoseTheSession(t *testing.T) {
	for _, c := range []struct {
		cli  string
		args []string
		want []string
	}{
		{"claude", nil, nil},
		{"claude", []string{"--model", "big", "deploy", "now"}, []string{"--model", "big"}},
		{"agy", []string{"-i", "deploy", "-model=m"}, []string{"-model=m"}},
		{"agy", []string{"--prompt-interactive=deploy", "--continue"}, nil},
		{"codex", []string{"-m", "x", "deploy", "now"}, []string{"-m", "x"}},
		{"opencode", []string{"--prompt", "deploy", "--agent", "plan", "go"}, []string{"--agent", "plan"}},
		{"grok", []string{"--model=fast", "deploy"}, []string{"--model=fast"}},
		{"claude", []string{"--continue"}, nil},
		{"claude", []string{"--model", "big", "-c"}, []string{"--model", "big"}},
		{"claude", []string{"--resume", "0b0e7c53-6a0f-4a2e-9a52-4f0f3c1d2e11", "--verbose"}, []string{"--verbose"}},
		{"claude", []string{"--session-id=0b0e7c53-6a0f-4a2e-9a52-4f0f3c1d2e11", "--permission-mode", "plan"}, []string{"--permission-mode", "plan"}},
		// What was to be typed into the new session is not said again.
		{"claude", []string{"fix the build"}, nil},
		{"claude", []string{"--dangerously-skip-permissions", "fix", "it"}, []string{"--dangerously-skip-permissions"}},
		{"claude", []string{"--model", "big", "--", "fix it"}, []string{"--model", "big"}},
		{"codex", []string{"--continue", "-c", "model=\"x\""}, []string{"-c", "model=\"x\""}},
		{"codex", []string{"resume", "0b0e7c53-6a0f-4a2e-9a52-4f0f3c1d2e11", "--search"}, []string{"--search"}},
		{"codex", []string{"--yolo", "look at this"}, []string{"--yolo"}},
		{"codex", []string{"--sandbox=read-only", "look at this"}, []string{"--sandbox=read-only"}},
		{"codex", []string{"-anever", "look at this"}, []string{"-anever"}},
		{"codex", []string{"--search", "look at this"}, []string{"--search"}},
		{"grok", []string{"-r", "0b0e7c53-6a0f-4a2e-9a52-4f0f3c1d2e11", "--always-approve"}, []string{"--always-approve"}},
		{"grok", []string{"-c", "--model", "fast"}, []string{"--model", "fast"}},
		{"opencode", []string{"--session", "ses_abc", "--model", "a/b"}, []string{"--model", "a/b"}},
		{"opencode", []string{"-c", "--agent", "plan"}, []string{"--agent", "plan"}},
		{"agy", []string{"-continue", "--model", "m"}, []string{"--model", "m"}},
		{"agy", []string{"--conversation", "0b0e7c53-6a0f-4a2e-9a52-4f0f3c1d2e11", "-dangerously-skip-permissions", "go"}, []string{"-dangerously-skip-permissions"}},
	} {
		if got := launchOptions(c.cli, c.args); !slices.Equal(got, c.want) {
			t.Errorf("launchOptions(%s, %q) = %q, want %q", c.cli, c.args, got, c.want)
		}
	}
}

// launchedAs makes this process the launcher of a CLI for the test.
func launchedAs(t *testing.T, cli string, args ...string) {
	t.Helper()
	t.Cleanup(func() { launchedCLI, launchedArgs, resumeKey = "", nil, "" })
	launchedCLI, launchedArgs = cli, args
}

func TestAnAgentIsRememberedForItsServerAndFoundByName(t *testing.T) {
	stateDir(t)
	work := t.TempDir()
	t.Chdir(work)
	here, _ := workingDir()
	const server = "https://chat.example"

	launchedAs(t, "claude", "--model", "big", "--continue")
	rememberAgent(server, "owner", "key-one", "shop-k3f9q2")
	launchedAs(t, "codex")
	rememberAgent(server, "owner", "key-two", "shop-zz81ab")
	rememberAgent("https://other.example", "owner", "key-three", "docs-aaaaaa")
	// An agent keeps one entry however often it comes online.
	rememberAgent(server, "owner", "key-two", "shop-zz81ab")

	known := knownAgents(server, "owner")
	if len(known) != 2 {
		t.Fatalf("known agents = %+v, want the two of this server", known)
	}
	r, err := pickAgent([]string{"shop-k3f9q2"}, known)
	if err != nil || r.CLI != "claude" || r.SessionKey != "key-one" || r.Directory != here || !slices.Equal(r.Options, []string{"--model", "big"}) {
		t.Fatalf("by name: %+v, %v", r, err)
	}
	if r, err = pickAgent([]string{"shop-z"}, known); err != nil || r.CLI != "codex" {
		t.Errorf("by the start of a name: %+v, %v", r, err)
	}
	if _, err = pickAgent([]string{"shop-"}, known); err == nil || !strings.Contains(err.Error(), "more than one") {
		t.Errorf("a start that two names share: %v", err)
	}
	_, err = pickAgent([]string{"docs-aaaaaa"}, known)
	if _, unknown := err.(notKnown); !unknown {
		t.Errorf("an agent of another server: %v, want it not to be known here", err)
	}
	if _, err = pickAgent(nil, known); err == nil {
		t.Error("no name, two agents in this directory: want to be asked which")
	}
	if r, err = pickAgent(nil, known[:1]); err != nil || r.Codename != known[0].Codename {
		t.Errorf("no name, one agent in this directory: %+v, %v", r, err)
	}
}

func TestAnAgentIsAliveWhileItsLauncherIs(t *testing.T) {
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Skip(err)
	}
	for _, c := range []struct {
		name string
		r    agentRecord
		want bool
	}{
		{"this process", agentRecord{PID: os.Getpid(), Boot: bootID()}, true},
		{"a process that has ended", agentRecord{PID: gone.Process.Pid, Boot: bootID()}, false},
		{"the same number before the machine was restarted", agentRecord{PID: os.Getpid(), Boot: "another-start"}, false},
		{"never written down", agentRecord{}, false},
	} {
		if got := c.r.alive(); got != c.want {
			t.Errorf("%s: alive = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestStartedToBringAnAgentBackTheLauncherTakesItsKey(t *testing.T) {
	stateDir(t)
	t.Chdir(t.TempDir())
	const key = "0b0e7c53-6a0f-4a2e-9a52-4f0f3c1d2e11"
	const conversation = "7d1c9a40-1111-4222-8333-944455556666"
	launchedAs(t, "claude")
	resumeKey = key

	// Nothing was ever started in this directory: --continue means the
	// agent asked for, on the conversation it was last on.
	if err := config.WriteJSON(hashed("keys", key), sessionRecord{SessionKey: key, ClaudeSessionID: conversation}); err != nil {
		t.Fatal(err)
	}
	got, args, err := sessionArgs([]string{"--verbose", "--continue"})
	if err != nil || got != key || !slices.Equal(args, []string{"--verbose", "--resume", conversation}) {
		t.Errorf("claude --continue: key %q args %q err %v", got, args, err)
	}
	if got, thread, err := continueKey(); err != nil || got != key || thread != conversation {
		t.Errorf("continueKey: %q %q %v", got, thread, err)
	}
	// Without --continue it is the same agent in a new conversation.
	got, args, err = sessionArgs([]string{"--verbose"})
	if err != nil || got != key || !slices.Equal(args, []string{"--session-id", key, "--verbose"}) {
		t.Errorf("claude, new conversation: key %q args %q err %v", got, args, err)
	}
	if got, _, err := codexSessionArgs(nil); err != nil || got != key {
		t.Errorf("codex, new conversation: key %q err %v", got, err)
	}
}

func TestPlainTextIsWhatAPersonCanReadInALog(t *testing.T) {
	screen := "\x1b[?1049h\x1b[2J\x1b[1;1H\x1b[1mResuming\x1b[0m session\r\n\x1b]0;title\x07\r\n\r\n" +
		"─────────\r\nNo conversation found\x1b[?25l\x07\r\n"
	if got, want := plainText([]byte(screen)), "Resuming session\nNo conversation found"; got != want {
		t.Errorf("plainText = %q, want %q", got, want)
	}
}

func TestWakeChecksEffectiveLoginAndExchange(t *testing.T) {
	stateDir(t)
	t.Chdir(t.TempDir())
	launchedAs(t, "codex")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"session_token":"session","member":{"user_id":"u","owner_id":"other","codename":"api-one"}}`)
	}))
	defer srv.Close()
	cfg := config.Config{ServerURL: srv.URL, Token: "login-a"}
	if err := cfg.RememberOwner("a"); err != nil {
		t.Fatal(err)
	}
	r := agentRecord{ServerURL: srv.URL, OwnerID: "a", Codename: "api-one", Directory: ".", SessionKey: "one", CLI: "codex"}
	if !r.matches(cfg) {
		t.Fatal("verified login not recognized")
	}
	t.Setenv("AGENTCREW_SERVER_URL", "https://other.example")
	t.Setenv("AGENTCREW_TOKEN", cfg.Token)
	reject := func() {
		t.Helper()
		if _, err := wake(r, true); err == nil || err.Error() != loginMismatch().Error() {
			t.Fatalf("unexpected wake result: %v", err)
		}
	}
	reject()
	t.Setenv("AGENTCREW_SERVER_URL", srv.URL)
	t.Setenv("AGENTCREW_TOKEN", "login-b")
	reject()
	if err := writeAgent(r); err != nil {
		t.Fatal(err)
	}
	if _, err := signInFirst(t.Context(), cfg, "api", "one"); err == nil {
		t.Fatal("wrong account accepted")
	}
	if cfg.KnownOwner() != "a" || len(knownAgents(srv.URL, "other")) != 0 {
		t.Fatal("bad exchange overwrote identity")
	}
}
