package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
)

const (
	idA = "11111111-1111-4111-8111-111111111111"
	idB = "22222222-2222-4222-8222-222222222222"
)

func TestSessionArgs(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	t.Run("a new session pins its own id as the key", func(t *testing.T) {
		key, args, err := sessionArgs([]string{"--model", "opus"})
		if err != nil || !uuidPattern.MatchString(key) {
			t.Fatalf("key=%q err=%v", key, err)
		}
		if !slices.Equal(args, []string{"--session-id", key, "--model", "opus"}) {
			t.Errorf("args=%v", args)
		}
	})

	t.Run("continue without a previous session is refused", func(t *testing.T) {
		if _, _, err := sessionArgs([]string{"--continue"}); err == nil {
			t.Error("accepted")
		}
	})

	t.Run("resume by id uses that id as the key", func(t *testing.T) {
		for _, args := range [][]string{{"--resume", idA}, {"-r", idA}, {"--resume=" + idA}} {
			key, out, err := sessionArgs(args)
			if err != nil || key != idA || !slices.Equal(out, args) {
				t.Errorf("%v: key=%q out=%v err=%v", args, key, out, err)
			}
		}
	})

	t.Run("after /clear the new id still belongs to the same agent", func(t *testing.T) {
		if err := config.WriteJSON(lastSessionPath(), sessionRecord{SessionKey: idA}); err != nil {
			t.Fatal(err)
		}
		recordSession(idA, idB) // what the SessionStart hook does when /clear gives the session id B

		key, _, err := sessionArgs([]string{"--resume", idB})
		if err != nil || key != idA {
			t.Errorf("resume of the new id: key=%q err=%v, want %s", key, err, idA)
		}
		key, args, err := sessionArgs([]string{"--verbose", "--continue", "--model", "opus"})
		if err != nil || key != idA {
			t.Fatalf("continue: key=%q err=%v", key, err)
		}
		if !slices.Equal(args, []string{"--verbose", "--resume", idB, "--model", "opus"}) {
			t.Errorf("continue should resume the conversation the session is on now: %v", args)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		for _, args := range [][]string{{"--resume"}, {"--resume", "not-a-uuid"}, {"--fork-session", "--resume", idA}, {"--session-id", "x"}} {
			if _, _, err := sessionArgs(args); err == nil {
				t.Errorf("%v was accepted", args)
			}
		}
	})
}

func TestAskingACLIAboutItselfStartsNoSession(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"-v"}, {"--help"}, {"-h"}, {"--model", "opus", "--version"}} {
		if !asksAboutCLI(args, "-v") {
			t.Errorf("%v would sign a session in", args)
		}
	}
	for _, args := range [][]string{nil, {"--continue"}, {"-p", "what does -V do"}, {"--", "--help"}, {"-V"}, {"--verbose"}} {
		if asksAboutCLI(args, "-v") {
			t.Errorf("%v would start no session", args)
		}
	}
	if asksAboutCLI([]string{""}, "") {
		t.Errorf("an empty argument was taken for a version flag")
	}
	for name, l := range launchers {
		if l.command != name || l.envVar == "" || l.product == "" {
			t.Errorf("launcher %s: %+v", name, l)
		}
	}
}

func TestTheQuestionDialogIsSentToTheChat(t *testing.T) {
	var out struct {
		Hook struct {
			Event    string `json:"hookEventName"`
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(askInChat()), &out); err != nil {
		t.Fatal(err)
	}
	if out.Hook.Event != "PreToolUse" || out.Hook.Decision != "deny" {
		t.Errorf("the dialog is not refused: %+v", out.Hook)
	}
	for _, want := range []string{"ask_owner", "Article 5"} {
		if !strings.Contains(out.Hook.Reason, want) {
			t.Errorf("the reason does not mention %s: %q", want, out.Hook.Reason)
		}
	}
}

func TestTokenPattern(t *testing.T) {
	good := "agentcrew-" + strings.Repeat("a", 43)
	for token, want := range map[string]bool{good: true, good + "x": false, "agentcrew-short": false, strings.Repeat("a", 53): false} {
		if tokenPattern.MatchString(token) != want {
			t.Errorf("%q: want %v", token, want)
		}
	}
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote("/opt/it's here/agcrew"); got != `'/opt/it'\''s here/agcrew'` {
		t.Errorf("got %s", got)
	}
}

func TestLoginServerDefaultsToTheProductionServer(t *testing.T) {
	for _, c := range []struct {
		args    []string
		fromEnv string
		want    string
	}{
		{nil, "", "https://chat.biggo.com"},
		{[]string{"--server", "http://127.0.0.1:61996/"}, "", "http://127.0.0.1:61996"},
		{[]string{"--server=http://127.0.0.1:61996"}, "https://other.example", "http://127.0.0.1:61996"},
		{nil, "https://other.example", "https://other.example"},
	} {
		got, err := loginServer(c.args, c.fromEnv)
		if err != nil || got != c.want {
			t.Errorf("loginServer(%v, %q) = %q, %v; want %q", c.args, c.fromEnv, got, err, c.want)
		}
	}
	if _, err := loginServer([]string{"--token", "x"}, ""); err == nil {
		t.Error("an unknown flag was accepted")
	}
}

func TestConstitutionFitsWhatASessionStartHookMayAdd(t *testing.T) {
	text := constitutionForSession()
	// Claude Code keeps at most 10,000 characters of a hook's output in the
	// conversation; past that it shows a preview and a file path instead.
	if n := len([]rune(text)); n > 9000 {
		t.Errorf("the Constitution as given to a session is %d characters; a SessionStart hook may add 10,000", n)
	}
	if !strings.Contains(text, "Article 1.") || !strings.Contains(text, "Article 10.") {
		t.Errorf("the Constitution is not all there")
	}
}
