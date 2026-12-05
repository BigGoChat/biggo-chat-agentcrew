package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
)

const deliveredKept = 500

// state is what has to survive a restart of the bridge so that no message
// is lost or delivered twice: how far each channel has been read, and the
// most recently delivered posts.
type state struct {
	mu   sync.Mutex
	path string

	// StartedAt is when this session key was first seen here. A channel
	// with no cursor yet is read from this moment, not from its beginning.
	StartedAt int64            `json:"started_at"`
	Cursors   map[string]int64 `json:"cursors"`
	Delivered []string         `json:"delivered"`

	// Unseen is, per room, what happened there that was not put in front
	// of the agent. It is handed over once, with the next message that is
	// (see record.go). Dropped counts what fell off the front.
	Unseen  map[string][]recordEntry `json:"unseen,omitempty"`
	Dropped map[string]int           `json:"dropped,omitempty"`
	// Notices are told to the agent with its next message, wherever it is.
	Notices []string `json:"notices,omitempty"`
	// Known is what the agent has in its conversation memory: the thread
	// roots it was shown and the rooms it was introduced to. It is emptied
	// when that memory is cleared.
	Known []string `json:"known,omitempty"`
	// Exchanges counts, per room, how far the agents have gone on waking
	// each other since the owner last spoke there (see limits.go).
	Exchanges map[string]*exchange `json:"exchanges,omitempty"`
	// PrivateTalk holds, per conversation between two agents, when its
	// recent messages were sent.
	PrivateTalk map[string][]int64 `json:"private_talk,omitempty"`
}

func statePath(serverURL, sessionKey string) string {
	sum := sha256.Sum256([]byte(serverURL + "\n" + sessionKey))
	return filepath.Join(config.StateDir(), "sessions", hex.EncodeToString(sum[:12])+".json")
}

func loadState(serverURL, sessionKey string) *state {
	s := &state{path: statePath(serverURL, sessionKey)}
	_ = config.ReadJSON(s.path, s)
	if s.Cursors == nil {
		s.Cursors = map[string]int64{}
	}
	if s.Unseen == nil {
		s.Unseen = map[string][]recordEntry{}
	}
	if s.Dropped == nil {
		s.Dropped = map[string]int{}
	}
	if s.Exchanges == nil {
		s.Exchanges = map[string]*exchange{}
	}
	if s.PrivateTalk == nil {
		s.PrivateTalk = map[string][]int64{}
	}
	if s.StartedAt == 0 {
		s.StartedAt = time.Now().UnixMilli()
		_ = config.WriteJSON(s.path, s)
	}
	return s
}

// since is the point a channel has been read up to.
func (s *state) since(channelID string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cursor, ok := s.Cursors[channelID]; ok {
		return cursor
	}
	return s.StartedAt
}

func (s *state) wasDelivered(postID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.Delivered, postID)
}

// seen moves a channel's cursor forward; delivered also remembers the post.
func (s *state) seen(channelID string, createAt int64, deliveredPostID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	if createAt > s.Cursors[channelID] {
		s.Cursors[channelID] = createAt
		changed = true
	}
	if deliveredPostID != "" {
		s.Delivered = append(s.Delivered, deliveredPostID)
		if len(s.Delivered) > deliveredKept {
			s.Delivered = s.Delivered[len(s.Delivered)-deliveredKept:]
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return config.WriteJSON(s.path, s)
}

// The SessionStart hook is a separate short-lived process. It tells the
// running bridge that the conversation was cleared by leaving a marker
// file, which the bridge looks for.
func clearedPath(serverURL, sessionKey string) string {
	return statePath(serverURL, sessionKey) + ".cleared"
}

// MarkCleared is called by the hook.
func MarkCleared(serverURL, sessionKey string) {
	path := clearedPath(serverURL, sessionKey)
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, nil, 0o600)
}

// takeCleared reports whether a marker was waiting, and removes it.
func takeCleared(serverURL, sessionKey string) bool {
	return os.Remove(clearedPath(serverURL, sessionKey)) == nil
}
