package bridge

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestARequestAnsweredAtTheTerminalComesDown(t *testing.T) {
	b, s := newAskBridge(t)
	url := b.opt.Config.ServerURL
	// The preview Claude Code relays is laid out with spaces; a hook gets
	// the same input without them.
	preview := `{ "command": "touch alpha.txt", "description": "Create a file" }`
	ran := `{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"touch alpha.txt","description":"Create a file"},"tool_response":{"stdout":""}}`

	hook := func(input string) { HookSettled(url, "k", strings.NewReader(input), time.Now().Add(time.Second)) }
	var verdicts []bool
	ask := func(code, tool, input string) string {
		t.Helper()
		id := b.askOwner(context.Background(), code, Approval{Tool: tool, Input: input}, func(allow bool) { verdicts = append(verdicts, allow) })
		if id == "" {
			t.Fatal("request not relayed")
		}
		return id
	}
	closed := func(id string) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		got := askOf(map[string]any{"props": s.patched[id]})
		return got["closed"] == true && got["closed_reason"] == "answered_elsewhere"
	}

	// With nothing asked, a hook leaves nothing behind.
	hook(ran)
	if got := takeSettled(url, "k"); len(got) != 0 {
		t.Fatalf("a hook reported %v with no request out", got)
	}

	first := ask("abcde", "Bash", preview)
	other := ask("bcdef", "Bash", `{ "command": "rm -rf build" }`)
	if !asking(url, "k") {
		t.Fatalf("hooks are not told a request is out")
	}
	// Another tool call, a call that ran before the request, and a turn
	// that ended with work still going on in the background say nothing
	// about it.
	hook(`{"hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{"file_path":"alpha.txt"}}`)
	hook(`{"hook_event_name":"Stop","background_tasks":[{"id":"x"}]}`)
	hook(`{"hook_event_name":"Notification","notification_type":"permission_prompt"}`)
	b.settle(takeSettled(url, "k"))
	b.settle([]Settled{{At: time.Now().Add(-time.Minute).UnixMilli()}})
	if closed(first) || closed(other) {
		t.Fatalf("a request was withdrawn by a report that was not about it")
	}

	// The call ran: allowed at the terminal.
	hook(ran)
	b.settle(takeSettled(url, "k"))
	if !closed(first) || closed(other) {
		t.Fatalf("after the call ran: first closed=%v, other closed=%v", closed(first), closed(other))
	}
	s.mu.Lock()
	note := s.created[len(s.created)-1]
	s.mu.Unlock()
	if note["root_id"] != first || !strings.Contains(note["message"].(string), "at the terminal") {
		t.Errorf("no note under the request: %v", note)
	}
	// A reply that comes now is told so, and approves nothing.
	ownerSays(b, "o1", "yes abcde", "")
	s.mu.Lock()
	late := s.created[len(s.created)-1]
	pushed := len(s.pushed)
	s.mu.Unlock()
	if len(verdicts) != 0 || late["root_id"] != first || pushed != 0 {
		t.Errorf("a late reply: verdicts=%v, note=%v, delivered=%d", verdicts, late, pushed)
	}

	// A new turn began: whatever was asked before it is behind the terminal.
	hook(`{"hook_event_name":"UserPromptSubmit","prompt":"next"}`)
	b.settle(takeSettled(url, "k"))
	if !closed(other) {
		t.Errorf("a request left behind by the terminal kept its buttons")
	}
	if asking(url, "k") {
		t.Errorf("hooks are still told a request is out")
	}
	// The owner's answer still works for a request the terminal has not
	// touched.
	ask("cdefg", "Bash", preview)
	ownerSays(b, "o2", "no cdefg", "")
	if len(verdicts) != 1 || verdicts[0] {
		t.Errorf("verdicts=%v", verdicts)
	}
}

func TestAPreviewIsMatchedToTheInputThatRan(t *testing.T) {
	ran := squashInput(`{"command":"echo 你好 && ls -la","description":"List"}`)
	for preview, want := range map[string]bool{
		`{ "command": "echo 你好 && ls -la", "description": "List" }`: true,
		`{ "command": "echo 你好 && ls`:                               true, // cut short
		`{ "command": "echo 你好 && ls…`:                              true,
		`{"command":"echo 你好 && ls -la","description":"List"}`:      true,
		``:                                 true, // no preview: the tool's name is all there is
		`{ "command": "echo 再見" }`:         false,
		`{ "command": "echo 你好 && ls -lah`: false,
	} {
		if got := sameInput(preview, ran); got != want {
			t.Errorf("sameInput(%q) = %v", preview, got)
		}
	}
	long := strings.Repeat("長", 2*squashKept)
	if !sameInput(`{"content":"`+long+`"}`, squashInput(`{"content":"`+long+`"}`)) {
		t.Errorf("an input longer than what is compared did not match itself")
	}
}
