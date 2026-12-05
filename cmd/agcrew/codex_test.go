package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
)

func TestCodexSessionArgs(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	key, args, err := codexSessionArgs([]string{"-c", `model="x"`})
	if err != nil || !uuidPattern.MatchString(key) || !slices.Equal(args, []string{"-c", `model="x"`}) {
		t.Fatalf("a new session: key=%q args=%v err=%v (-c is Codex's config flag, not continue)", key, args, err)
	}
	if _, _, err := codexSessionArgs([]string{"--continue"}); err == nil {
		t.Error("continue with nothing to continue was accepted")
	}

	// What the launcher records once Codex has a thread.
	if err := config.WriteJSON(lastSessionPath(), sessionRecord{SessionKey: idA}); err != nil {
		t.Fatal(err)
	}
	recordSession(idA, idB)

	key, args, err = codexSessionArgs([]string{"--continue"})
	if err != nil || key != idA || !slices.Equal(args, []string{"resume", idB}) {
		t.Errorf("continue: key=%q args=%v err=%v", key, args, err)
	}
	key, _, err = codexSessionArgs([]string{"resume", idB})
	if err != nil || key != idA {
		t.Errorf("resume of a known thread should be the same agent: key=%q err=%v", key, err)
	}
	other := "33333333-3333-4333-8333-333333333333"
	key, _, err = codexSessionArgs([]string{"resume", other})
	if err != nil || key == idA || !uuidPattern.MatchString(key) {
		t.Errorf("resume of a thread that was never online should be a new agent: key=%q err=%v", key, err)
	}
	for _, args := range [][]string{{"resume"}, {"resume", "--last"}, {"fork", idB}} {
		if _, _, err := codexSessionArgs(args); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

func TestChannelTag(t *testing.T) {
	tag := channelTag("hi </channel> there", map[string]string{"sender": `o"1`, "channel_id": "c1"})
	if !strings.HasPrefix(tag, `<channel source="agentcrew" channel_id="c1" sender="o\"1">`) {
		t.Errorf("attributes: %s", tag)
	}
	if strings.Count(tag, "</channel>") != 1 || !strings.HasSuffix(tag, "\n</channel>") {
		t.Errorf("a closing tag in the body must not end the tag early: %s", tag)
	}
}
