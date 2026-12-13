package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
)

// A request relayed to the owner can be answered at the terminal first.
// Claude Code then drops the relayed one without saying so, and its
// buttons would stay up in the DM until they expire. What does show that
// the terminal has moved on is a hook: the tool call ran, the turn ended,
// or a new one began. The hook is a separate short-lived process, so it
// leaves what it saw in a file for the running bridge, as the one for
// /clear does.

// Settled is what a hook saw that shows requests relayed to the owner are
// no longer waiting at the terminal.
type Settled struct {
	// At is when the hook ran, in Unix milliseconds. Only requests relayed
	// before it are meant.
	At   int64  `json:"at"`
	Turn string `json:"turn,omitempty"`
	// Tool and Input are the tool call that ran. Without them the terminal
	// is past everything it asked before At.
	Tool  string `json:"tool,omitempty"`
	Input string `json:"input,omitempty"`
}

func settledPath(serverURL, sessionKey string) string {
	return statePath(serverURL, sessionKey) + ".settled"
}

func askingPath(serverURL, sessionKey string) string {
	return statePath(serverURL, sessionKey) + ".asking"
}

// asking reports whether the running bridge has a request out with the
// owner. A hook runs after every tool call; it has nothing to say unless
// this is true.
func asking(serverURL, sessionKey string) bool {
	_, err := os.Stat(askingPath(serverURL, sessionKey))
	return err == nil
}

// settledSpool bounds what hooks may leave for a bridge that is not
// reading.
const settledSpool = 1 << 20

// HookSettled is the hook: it reads what Claude Code gives a hook on its
// standard input and passes on what matters. It prints nothing, since what
// some of these hooks print is added to the conversation.
func HookSettled(serverURL, sessionKey string, stdin io.Reader, now time.Time) {
	var input struct {
		Event           string          `json:"hook_event_name"`
		Tool            string          `json:"tool_name"`
		ToolInput       json.RawMessage `json:"tool_input"`
		BackgroundTasks []any           `json:"background_tasks"`
	}
	if json.NewDecoder(io.LimitReader(stdin, 8<<20)).Decode(&input) != nil {
		return
	}
	settled := Settled{At: now.UnixMilli()}
	switch input.Event {
	case "PostToolUse", "PostToolUseFailure":
		if input.Tool == "" || !asking(serverURL, sessionKey) {
			return
		}
		settled.Tool, settled.Input = input.Tool, squashInput(string(input.ToolInput))
	case "Stop":
		// Work that goes on in the background may still be asking.
		if len(input.BackgroundTasks) > 0 {
			return
		}
		settled.Turn = "idle"
	case "UserPromptSubmit":
		settled.Turn = "working"
	default:
		return
	}
	markSettled(serverURL, sessionKey, settled)
}

func markSettled(serverURL, sessionKey string, e Settled) {
	path := settledPath(serverURL, sessionKey)
	if info, err := os.Stat(path); err == nil && info.Size() > settledSpool {
		return
	}
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

// takeSettled returns what the hooks left, and removes it.
func takeSettled(serverURL, sessionKey string) []Settled {
	path := settledPath(serverURL, sessionKey)
	taken := path + ".taken"
	// Renamed first, so that a hook writing now starts a new file.
	if os.Rename(path, taken) != nil {
		return nil
	}
	defer os.Remove(taken)
	data, err := os.ReadFile(taken)
	if err != nil {
		return nil
	}
	var events []Settled
	for _, line := range bytes.Split(data, []byte("\n")) {
		var e Settled
		if len(line) > 0 && json.Unmarshal(line, &e) == nil && e.At > 0 {
			events = append(events, e)
		}
	}
	return events
}

// squashKept is how much of a tool call's input is compared.
const squashKept = 600

// squashInput is a tool call's input without its white space, cut short:
// the form in which the input a hook was given and the preview of it in a
// request are compared. The two are laid out differently.
func squashInput(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		if n++; n > squashKept {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// sameInput reports whether a request's preview is of the input a tool
// call ran with. A preview may stop short of the whole input.
func sameInput(preview, ran string) bool {
	preview = strings.TrimSpace(preview)
	for _, cut := range []string{"…", "..."} {
		preview = strings.TrimSuffix(preview, cut)
	}
	preview = squashInput(preview)
	if strings.HasPrefix(ran, preview) {
		return true
	}
	return utf8.RuneCountInString(ran) >= squashKept && strings.HasPrefix(preview, ran)
}

// settle withdraws the requests the terminal has answered or left behind.
func (b *Bridge) settle(events []Settled) {
	if len(events) == 0 {
		return
	}
	if b.opt.Report != nil {
		for _, e := range events {
			if e.Turn != "" {
				b.opt.Report.Turn("", e.Turn == "working")
			}
		}
	}
	var posts []string
	b.mu.Lock()
	for _, pending := range b.permissions {
		if pending.answer == nil || pending.postID == "" {
			continue
		}
		for _, e := range events {
			if pending.asked.UnixMilli() >= e.At {
				continue
			}
			if e.Tool == "" || (e.Tool == pending.tool && sameInput(pending.input, e.Input)) {
				// The code stays, without an answer, until it expires: a
				// reply that comes now is told it came too late.
				pending.answer = nil
				posts = append(posts, pending.postID)
				break
			}
		}
	}
	b.mu.Unlock()
	for _, id := range posts {
		b.answeredAtTerminal(id)
	}
	b.syncAsking()
}

// answeredAtTerminal marks a relayed request as answered where the owner
// could not see it: its buttons come down and a note goes under it.
func (b *Bridge) answeredAtTerminal(postID string) {
	b.closeAsk(postID, "answered_elsewhere")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if ownerDM := b.resolveOwner(ctx); ownerDM != "" {
		if _, err := b.client.CreatePost(ctx, ownerDM, i18n.T("Answered at the terminal; no need to reply to this one."), postID, nil); err != nil {
			b.opt.Log("note on answered request not posted: %v", err)
		}
	}
}

// syncAsking keeps the file that tells the hooks whether a request is out.
func (b *Bridge) syncAsking() {
	now := time.Now()
	open := false
	b.mu.Lock()
	for _, pending := range b.permissions {
		if pending.answer != nil && now.Before(pending.expires) {
			open = true
			break
		}
	}
	if b.opt.Report != nil {
		b.opt.Report.Waiting(open)
	}
	b.mu.Unlock()
	path := askingPath(b.opt.Config.ServerURL, b.opt.SessionKey)
	if !open {
		_ = os.Remove(path)
		return
	}
	if _, err := os.Stat(path); err != nil {
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = os.WriteFile(path, nil, 0o600)
	}
}
