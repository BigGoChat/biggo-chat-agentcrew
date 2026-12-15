package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/bridge"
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

func TestCodexUIArgs(t *testing.T) {
	const cwd = "/work/project one"
	for _, tc := range []struct {
		args     []string
		explicit bool
	}{
		{nil, false},
		{[]string{"resume", idB}, false},
		{[]string{"-c", "model=x", "--add-dir", "/work/other"}, false},
		{[]string{"--", "-Cprompt"}, false},
		{[]string{"--", "--cd=/work/prompt"}, false},
		{[]string{"-C", "/work/other"}, true},
		{[]string{"-C/work/other"}, true},
		{[]string{"-C=../other", "resume", idB}, true},
		{[]string{"--cd=/work/other"}, true},
		{[]string{"resume", idB, "--cd", "../other"}, true},
		{[]string{"--cd"}, true}, // Let Codex report the missing value.
	} {
		want := []string{"--remote", "unix:///work/ui.sock"}
		if !tc.explicit {
			want = append(want, "-C", cwd)
		}
		want = append(want, tc.args...)
		if got := codexUIArgs("/work/ui.sock", cwd, tc.args); !slices.Equal(got, want) {
			t.Errorf("args %q: got %q, want %q", tc.args, got, want)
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

func TestCodexQuestionsAreReadAndAnswered(t *testing.T) {
	params := `{"threadId":"t","turnId":"u","itemId":"i","isBlocking":true,"questions":[
		{"id":"database","header":"資料庫","question":"用哪一種？","isOther":true,"isSecret":false,
		 "options":[{"label":"PostgreSQL (Recommended)","description":"多人"},{"label":"SQLite","description":"單檔"}]},
		{"id":"name","header":"名稱","question":"叫什麼？","options":null}]}`
	questions, ids, ok := codexQuestions("item/tool/requestUserInput", json.RawMessage(params))
	if !ok || len(questions) != 2 || ids[0] != "database" || ids[1] != "name" {
		t.Fatalf("questions = %+v, ids = %v, ok = %v", questions, ids, ok)
	}
	if q := questions[0]; q.Header != "資料庫" || q.Text != "用哪一種？" || len(q.Options) != 2 || q.Options[1].Label != "SQLite" || q.Options[0].Description != "多人" {
		t.Errorf("first question: %+v", q)
	}
	out, _ := json.Marshal(codexAnswers(ids, questions, []bridge.QuestionAnswer{{Picked: []int{1}}, {Typed: "atlas"}}))
	if string(out) != `{"answers":{"database":{"answers":["SQLite"]},"name":{"answers":["atlas"]}}}` {
		t.Errorf("response = %s", out)
	}
	// A secret is not put in the chat (Article 3), and nothing else is a question.
	secret := `{"questions":[{"id":"token","header":"h","question":"API key?","isSecret":true}]}`
	if _, _, ok := codexQuestions("item/tool/requestUserInput", json.RawMessage(secret)); ok {
		t.Errorf("a secret question would be relayed")
	}
	if _, _, ok := codexQuestions("item/commandExecution/requestApproval", json.RawMessage(params)); ok {
		t.Errorf("an approval was read as a question")
	}
}

func TestCodexBridgeStatusIdentifiesTheExactThread(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("AGENTCREW_SERVER_URL", "https://chat.example")
	t.Setenv("AGENTCREW_TOKEN", "test")
	t.Chdir(t.TempDir())
	cfg, err := config.Require()
	if err != nil {
		t.Fatal(err)
	}
	recordSession(idA, idB)
	t.Setenv("CODEX_THREAD_ID", idB)
	if status := codexBridgeStatus(cfg); status != "" {
		t.Errorf("no history for this server: %s", status)
	}
	if err := config.WriteJSON(hashed("sessions", cfg.ServerURL+"\n"+idA), map[string]int{"started_at": 1}); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteJSON(lastSessionPath(), sessionRecord{SessionKey: newUUID()}); err != nil {
		t.Fatal(err)
	}
	if status := codexBridgeStatus(cfg); !strings.Contains(status, "agcrew codex resume "+idB) {
		t.Fatalf("missing exact resume hint: %s", status)
	}
	recordSession(idA, newUUID())
	if status := codexBridgeStatus(cfg); status != "" {
		t.Errorf("stale alias matched after a thread switch: %s", status)
	}
}
