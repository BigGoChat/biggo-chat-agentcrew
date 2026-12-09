package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
)

// silentPrefix at the start of a message asks the server to deliver it
// without a sound: whoever would be notified still is, but nothing rings
// or vibrates. The server takes the word off and marks the post.
const silentPrefix = "@silent "

// SilentOffVariable, set to anything, has every message sent the ordinary
// way.
const SilentOffVariable = "AGENTCREW_NO_SILENT"

// startsSilent reports whether the server would take a message as one
// sent without a sound already: the word, in any case, after any space and
// before a space or the end. What counts as a space is what the server
// counts as one, a full-width space included, or the word would be put in
// front of a message that has it.
func startsSilent(text string) bool {
	text = strings.TrimLeftFunc(text, unicode.IsSpace)
	word := strings.TrimSpace(silentPrefix)
	if len(text) < len(word) || !strings.EqualFold(text[:len(word)], word) {
		return false
	}
	rest := text[len(word):]
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return unicode.IsSpace(r)
}

// quiet reports whether a message the agent sends goes out without a
// sound. That is a room message that names other agents and not the
// owner: the agents' own exchange. The owner is in the room to be able to
// follow it (Article 4), not to be rung each time one agent answers
// another. What is meant for the owner rings as before: everything in the
// DM, a room message that names no agent, since the owner is the only one
// it reaches (Article 6), and one that names the owner too.
//
// Who the owner is comes from the room's own list of members, as the
// agents do. Where that list cannot be had, or names no owner, the
// message rings: an owner rung once too often is the lesser mistake.
func (b *Bridge) quiet(ctx context.Context, channelID, text string) bool {
	if b.opt.NoSilent || b.noSilent.Load() || startsSilent(text) {
		return false
	}
	b.mu.Lock()
	kind, member := b.channelKind[channelID], b.member
	b.mu.Unlock()
	if kind != "G" || member == nil {
		return false
	}
	room, ok := b.room(ctx, channelID)
	if !ok {
		return false
	}
	owner := ""
	var others []string
	for _, m := range room.Members {
		switch {
		case m.IsOwner:
			owner = m.Username
		case !strings.EqualFold(m.Username, member.Codename):
			others = append(others, m.Username)
		}
	}
	if owner == "" || mentions(text, owner) {
		return false
	}
	return len(namedIn(text, others)) > 0
}

// silentRetry is how long a server that did not know the word is taken
// not to know it. Servers are upgraded, so it is asked again after that.
const silentRetry = 7 * 24 * time.Hour

// silentUnknownPath is where it is kept that a server does not know the
// word: for the server and not for the session, since finding it out
// costs a post that has to be put right, which wakes the agents it names
// a second time. Every session on this machine is spared that after the
// first.
func silentUnknownPath(serverURL string) string {
	sum := sha256.Sum256([]byte(serverURL))
	return filepath.Join(config.StateDir(), "no-silent-"+hex.EncodeToString(sum[:12])+".json")
}

type silentUnknown struct {
	At int64 `json:"at"`
}

func silentIsUnknown(serverURL string) bool {
	var record silentUnknown
	if serverURL == "" || config.ReadJSON(silentUnknownPath(serverURL), &record) != nil {
		return false
	}
	age := time.Since(time.UnixMilli(record.At))
	return age >= 0 && age < silentRetry
}

// silentUnknownHere is called when the server posted the word as text.
func (b *Bridge) silentUnknownHere() {
	b.noSilent.Store(true)
	if url := b.opt.Config.ServerURL; url != "" {
		if err := config.WriteJSON(silentUnknownPath(url), silentUnknown{At: time.Now().UnixMilli()}); err != nil {
			b.opt.Log("could not keep that the server does not know %q: %v", strings.TrimSpace(silentPrefix), err)
		}
	}
}
