package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/detach"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/pty"
)

// stateDir points the state directory at a short path of the test's own:
// a socket's address has no room for the usual test directory, nor, on
// macOS, for the system's directory for temporary files.
func stateDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "agcrew-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_STATE_HOME", dir)
	if err := os.MkdirAll(terminalsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	return terminalsDir()
}

// holdForTest holds a session that does nothing, as a launcher would have
// started it in the given directory.
func holdForTest(t *testing.T, name, cli, dir, codename string) {
	t.Helper()
	if !pty.Supported {
		t.Skip("no pseudo-terminals on this system")
	}
	t.Setenv("AGENTCREW_TOKEN", "test-login")
	t.Setenv("AGENTCREW_SERVER_URL", "https://chat.example")
	cfg, err := config.Require()
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(terminalsDir(), name+".sock")
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = detach.Serve(ctx, detach.Options{
			Socket:  socket,
			Command: exec.Command("sh", "-c", "sleep 60"),
			Info:    detach.Info{Name: name, CLI: cli, Dir: dir, LoginID: cfg.LoginID()},
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-ended
	})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := detach.Query(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the session never came up")
		}
	}
	if codename != "" {
		if err := detach.SetCodename(socket, codename); err != nil {
			t.Fatal(err)
		}
		// SetCodename closes after writing. A query on a different
		// connection can otherwise reach the holder before the label.
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if info, err := detach.Query(socket); err == nil && info.Codename == codename {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the session never reported its codename")
			}
		}
	}
}

func TestContinuesIsReadFromTheLaunchersArguments(t *testing.T) {
	if continues("codex", []string{"-c", "sandbox_mode=read-only", "resume", idB}) {
		t.Error("a config override would attach to the running session instead of resuming the given thread")
	}
	for _, c := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"--continue"}, true},
		{[]string{"-m", "x", "-c"}, true},
		{[]string{"--resume", "abc"}, false},
		// After --, the words are the CLI's first message.
		{[]string{"--", "--continue"}, false},
	} {
		if got := continues("claude", c.args); got != c.want {
			t.Errorf("%v: got %v", c.args, got)
		}
	}
}

func TestTerminalNameIsOneNoSessionIsHeldUnder(t *testing.T) {
	dir := stateDir(t)
	if name, err := terminalName(dir, "my project/子-claude"); err != nil || name != "my-project-claude" {
		t.Errorf("got %q, %v", name, err)
	}
	holdForTest(t, "work-claude", "claude", "/work/u/one", "")
	if name, err := terminalName(dir, "work-claude"); err != nil || name != "work-claude-2" {
		t.Errorf("with the name in use: got %q, %v", name, err)
	}
	// A name that would not fit in a socket's address is cut, not refused.
	long, err := terminalName(dir, strings.Repeat("x", 300))
	if err != nil || len(filepath.Join(dir, long+"-999.sock")) > 104 {
		t.Errorf("a long name: %q, %v", long, err)
	}
	if _, err := terminalName(filepath.Join(dir, strings.Repeat("d", 100)), "work"); err == nil {
		t.Error("a directory with no room for a socket was accepted")
	}
}

func TestPickHeldFindsTheSessionMeant(t *testing.T) {
	stateDir(t)
	here, err := workingDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pickHeld(nil, true); err == nil {
		t.Error("picked a session when none is running")
	}
	holdForTest(t, "shop-claude", "claude", here, "shop-k3f9q2")
	// The only one there is: found from anywhere when that is allowed.
	t.Chdir(t.TempDir())
	if got, err := pickHeld(nil, true); err != nil || got.Codename != "shop-k3f9q2" {
		t.Errorf("the only session: %+v, %v", got, err)
	}
	if _, err := pickHeld(nil, false); err == nil {
		t.Error("stop without a name took a session from another directory")
	}
	holdForTest(t, "shop-codex", "codex", "/work/u/shop", "shop-zz81ab")
	holdForTest(t, "docs-claude", "claude", "/work/u/docs", "")

	for want, args := range map[string][]string{
		"shop-k3f9q2": {"shop-k3f9q2"}, // the codename
		"shop-zz81ab": {"shop-z"},      // the start of it
		"docs-claude": {"docs"},        // not online yet: the name it was started under
	} {
		if got, err := pickHeld(args, true); err != nil || got.Label() != want {
			t.Errorf("%v: got %q, %v", args, got.Label(), err)
		}
	}
	for _, args := range [][]string{{"shop"}, {"nothing"}, {"a", "b"}, nil} {
		if got, err := pickHeld(args, true); err == nil {
			t.Errorf("%v: picked %q", args, got.Label())
		}
	}
	// With no name, the one running in this directory.
	t.Chdir(here)
	if got, err := pickHeld(nil, false); err != nil || got.Codename != "shop-k3f9q2" {
		t.Errorf("the session of this directory: %+v, %v", got, err)
	}
}

func TestOnlyTheLaunchersOwnQuestionIsAnsweredAndOnlyOnce(t *testing.T) {
	// What Claude Code draws: words placed by cursor movements, in colour.
	question := "\x1b[2J\x1b[1;1H\x1b[33mWARNING:\x1b[1CLoading\x1b[1Cdevelopment\x1b[1Cchannels\x1b[0m\r\n" +
		"\x1b[4;1H\x1b[36m❯\x1b[1C1.\x1b[1CI am using this for local development\x1b[0m\r\n" +
		"\x1b[5;3H2. Exit\r\n"
	answer := answerer(startupQuestions["claude"])
	if keys := answer([]byte("\x1b[1;1HDo you trust the files in this folder?\r\n❯ 1. Yes, I trust this folder\r\n")); keys != nil {
		t.Errorf("a question about trust was answered with %q", keys)
	}
	if keys := answer([]byte(question[:len(question)/2])); keys != nil {
		t.Errorf("half a question was answered with %q", keys)
	}
	elsewhere := strings.Replace(question, "❯\x1b[1C1.", " \x1b[1C1.", 1)
	if keys := answer([]byte(strings.Replace(elsewhere, "2. Exit", "❯ 2. Exit", 1))); keys != nil {
		t.Errorf("answered with %q while the cursor was on another choice", keys)
	}
	if keys := answer([]byte(question)); string(keys) != "\r" {
		t.Errorf("the question was answered with %q", keys)
	}
	if keys := answer([]byte(question)); keys != nil {
		t.Errorf("the question was answered a second time, with %q", keys)
	}
	if answerer(startupQuestions["codex"]) != nil {
		t.Error("a launcher without questions of its own has an answerer")
	}
}

func TestTargetKeySelectsOnlyTheIntendedSession(t *testing.T) {
	stateDir(t)
	t.Chdir(t.TempDir())
	if err := config.WriteJSON(lastSessionPath(), sessionRecord{SessionKey: idB}); err != nil {
		t.Fatal(err)
	}
	recordSession(idB, idA)
	held := []detach.Info{{CLI: "codex", SessionKey: idA}, {CLI: "codex", SessionKey: idB}}
	for _, args := range [][]string{{"--continue"}, {"resume", idA}, {"-c", "model=x", "resume", idA}} {
		key, err := targetKey("codex", args)
		if err != nil || key != idB {
			t.Fatalf("%v: %q, %v", args, key, err)
		}
		if _, ok := heldByKey(held[:1], key); ok {
			t.Fatal("attached to an unrelated session")
		}
		if h, ok := heldByKey(held, key); !ok || h.SessionKey != idB {
			t.Fatal("missed running target")
		}
	}
	key, err := targetKey("codex", []string{"-c", "model=x"})
	if err != nil || key == idB || key == idA {
		t.Fatalf("config selected a running session: %q %v", key, err)
	}
	lock, err := lockSession(key)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if another, err := lockSession(key); err == nil {
		another.Close()
		t.Fatal("two sign-ins acquired the same key")
	}
}
