package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
)

const deliveredKept = 500

// cursorSlack is how far behind a channel's cursor a post is still looked
// at, in milliseconds. The servers of a cluster stamp posts with their own
// clocks, so of two posts made at nearly the same moment the one that
// arrives second can carry the earlier time. Taking the cursor for a line
// nothing new comes from behind would lose that post.
const cursorSlack = 30_000

// handledPost is a post within cursorSlack of its channel's cursor that
// has been dealt with. One without an id is a line instead: everything
// before it was dealt with (how a cursor from an older state file is read).
type handledPost struct {
	ID string `json:"id,omitempty"`
	At int64  `json:"at"`
}

type voiceWait struct {
	ChannelID   string   `json:"channel_id"`
	ChannelType string   `json:"channel_type"`
	At          int64    `json:"at"`
	Recorded    bool     `json:"recorded,omitempty"`
	AskIDs      []string `json:"ask_ids"`
}

// state is what has to survive a restart of the bridge so that no message
// is lost or delivered twice: how far each channel has been read, and the
// most recently delivered posts.
type state struct {
	mu   sync.Mutex
	path string

	// New state starts with a greeting due. Older state files have already
	// been online, so upgrading the CLI does not greet an existing DM.
	GreetingPending bool   `json:"greeting_pending,omitempty"`
	GreetingMember  string `json:"greeting_member,omitempty"`

	// StartedAt is when this session key was first seen here. A channel
	// with no cursor yet is read from this moment, not from its beginning.
	StartedAt int64            `json:"started_at"`
	Cursors   map[string]int64 `json:"cursors"`
	Delivered []string         `json:"delivered"`
	// Recent is, per channel, the posts near its cursor that were dealt
	// with, delivered or not: what tells them from a post that is new but
	// carries an earlier time.
	Recent map[string][]handledPost `json:"recent,omitempty"`

	// WaitingVoice keeps outstanding posts eligible even after the cursor passes them.
	WaitingVoice map[string]voiceWait `json:"waiting_voice,omitempty"`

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
	// Asks are the questions put to the owner with ask_owner whose buttons
	// may still be up (see ask.go).
	Asks []openAsk `json:"asks,omitempty"`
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
	if s.Recent == nil {
		s.Recent = map[string][]handledPost{}
	}
	for channelID, cursor := range s.Cursors {
		if _, tracked := s.Recent[channelID]; !tracked {
			s.Recent[channelID] = []handledPost{{At: cursor}}
		}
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
		s.GreetingPending = true
		s.StartedAt = time.Now().UnixMilli()
		_ = config.WriteJSON(s.path, s)
	}
	return s
}

// since is the point a channel has to be read from: a little before its
// cursor (see cursorSlack), or for a channel without one, the moment the
// session started.
func (s *state) since(channelID string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cursor, ok := s.Cursors[channelID]; ok {
		return max(cursor-cursorSlack, 0)
	}
	return s.StartedAt
}

// handled reports whether a post was already dealt with, or is from before
// what this session reads.
func (s *state) handled(channelID, postID string, createAt int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if wait, ok := s.WaitingVoice[postID]; ok && wait.ChannelID == channelID {
		return false
	}
	if slices.Contains(s.Delivered, postID) {
		return true
	}
	cursor, ok := s.Cursors[channelID]
	if !ok {
		return createAt < s.StartedAt
	}
	if createAt < cursor-cursorSlack {
		return true
	}
	for _, r := range s.Recent[channelID] {
		if r.ID == postID || (r.ID == "" && createAt < r.At) {
			return true
		}
	}
	return false
}

// Save the room placeholder and the questions open at arrival together with
// the wait. A replay after a restart must not take a second snapshot.
func (s *state) waitForVoice(post *chat.Post, kind string, entry *recordEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.WaitingVoice == nil {
		s.WaitingVoice = make(map[string]voiceWait)
	}
	wait, known := s.WaitingVoice[post.ID]
	if !known {
		wait = voiceWait{ChannelID: post.ChannelID, At: post.CreateAt, AskIDs: []string{}}
		for _, ask := range s.Asks {
			if ask.matches(post) && ask.At <= post.CreateAt {
				wait.AskIDs = append(wait.AskIDs, ask.PostID)
			}
		}
	}
	if known && (kind == "" || kind == wait.ChannelType) && (entry == nil || wait.Recorded) {
		return nil
	}
	if kind != "" {
		wait.ChannelType = kind
	}
	if entry != nil && !wait.Recorded {
		s.appendUnseen(post.ChannelID, *entry)
		wait.Recorded = true
	}
	s.WaitingVoice[post.ID] = wait
	return s.save()
}

func (s *state) waitingVoice(id string) (voiceWait, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wait, ok := s.WaitingVoice[id]
	return wait, ok
}

func (s *state) voiceWaits() map[string]voiceWait {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.WaitingVoice)
}

func (s *state) wasDelivered(postID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.Delivered, postID)
}

// seen notes that a post was dealt with and moves its channel's cursor
// forward; delivered also remembers it as one the agent was given.
func (s *state) seen(channelID, postID string, createAt int64, delivered bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.WaitingVoice, postID)
	if createAt > s.Cursors[channelID] {
		s.Cursors[channelID] = createAt
	}
	// Only what is within the slack of the cursor can come up again.
	from := s.Cursors[channelID] - cursorSlack
	recent := s.Recent[channelID][:0:0]
	for _, r := range append(s.Recent[channelID], handledPost{ID: postID, At: createAt}) {
		if r.At >= from {
			recent = append(recent, r)
		}
	}
	s.Recent[channelID] = recent
	if delivered {
		s.Delivered = append(s.Delivered, postID)
		if len(s.Delivered) > deliveredKept {
			s.Delivered = s.Delivered[len(s.Delivered)-deliveredKept:]
		}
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
