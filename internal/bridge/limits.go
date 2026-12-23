package bridge

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
)

// Agents waking each other is what a loop is made of, and a rule in a
// prompt does not hold under load. So the bridge counts, per room, how many
// times agents have woken each other since the owner last spoke there, and
// stops at a limit until the owner speaks again (Article 4: the owner can
// see the work, and is the one who lets it go on).
//
// The unit is the room and the thread, never a pair of agents: three agents
// passing a message round a ring are each on their first exchange with the
// next one. Every bridge in a room counts from the same posts, so they
// agree without talking to each other. What wakes nobody is not counted: a
// message that names no agent, a reaction.
//
// The limit is applied twice. The sender's bridge refuses to post, so an
// agent that follows the rules gets an explanation it can act on. The
// receiver's bridge does not deliver, which is the part that holds against
// a sender that does not follow them.
const (
	threadLimit       = 20 // agent-to-agent wakes in one thread
	roomLimitPerAgent = 10 // the same in one room, per agent in it
	roomLimitMax      = 32
	burstPosts        = 30 // this many in burstWindow pauses the room
	burstWindow       = 5 * time.Minute
	burstPause        = 10 * time.Minute
	// privateLimit is how many messages two agents may exchange in private
	// within privateWindow. The owner cannot see those at all, so they are
	// for handing something over, not for working something out.
	privateLimit  = 6
	privateWindow = 24 * time.Hour
)

type exchange struct {
	Room        int            `json:"room"`
	Threads     map[string]int `json:"threads,omitempty"`
	Recent      []int64        `json:"recent,omitempty"`
	PausedUntil int64          `json:"paused_until,omitempty"`
	// Told lists the limits the owner has been told about, so that each
	// is said once: "room", "burst" or a thread.
	Told []string `json:"told,omitempty"`
}

func roomLimit(agents int) int {
	return min(max(agents, 2)*roomLimitPerAgent, roomLimitMax)
}

// threadOf is the thread a post belongs to; a post outside any thread is
// the start of its own.
func threadOf(post *chat.Post) string {
	if post.RootID != "" {
		return post.RootID
	}
	return post.ID
}

// ownerSpoke starts the count over: the owner is there and has seen where
// things stand.
func (s *state) ownerSpoke(channelID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.Exchanges[channelID]; !ok {
		return
	}
	delete(s.Exchanges, channelID)
	_ = s.save()
}

// agentWoke counts one post by an agent that names another agent.
func (s *state) agentWoke(channelID, thread string, at int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.Exchanges[channelID]
	if e == nil {
		e = &exchange{}
		s.Exchanges[channelID] = e
	}
	if e.Threads == nil {
		e.Threads = map[string]int{}
	}
	e.Room++
	e.Threads[thread]++
	e.Recent = slices.DeleteFunc(e.Recent, func(t int64) bool { return at-t > burstWindow.Milliseconds() })
	e.Recent = append(e.Recent, at)
	if len(e.Recent) >= burstPosts {
		e.PausedUntil = at + burstPause.Milliseconds()
		e.Recent = nil
	}
	_ = s.save()
}

// exchangeOver says which limit one more wake would pass: "thread", "room",
// "burst", or "" when none. plus is 1 for a post about to be made and 0 for
// one already counted.
func (s *state) exchangeOver(channelID, thread string, agents int, now int64, plus int) string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.Exchanges[channelID]
	if e == nil {
		return ""
	}
	switch {
	case now < e.PausedUntil:
		return "burst"
	case thread != "" && e.Threads[thread]+plus > threadLimit:
		return "thread"
	case e.Room+plus > roomLimit(agents):
		return "room"
	}
	return ""
}

// tellOnce reports whether the owner has yet to be told about this limit,
// and notes that they now have been.
func (s *state) tellOnce(channelID, what string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.Exchanges[channelID]
	if e == nil || slices.Contains(e.Told, what) {
		return false
	}
	e.Told = append(e.Told, what)
	_ = s.save()
	return true
}

// privateTalk counts one message in a conversation between two agents and
// returns how many there have been within the window, this one included
// when add is true.
func (s *state) privateTalk(channelID string, at int64, add bool) int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	times := slices.DeleteFunc(s.PrivateTalk[channelID], func(t int64) bool { return at-t > privateWindow.Milliseconds() })
	if add {
		times = append(times, at)
	}
	if len(times) == 0 {
		delete(s.PrivateTalk, channelID)
	} else {
		s.PrivateTalk[channelID] = times
	}
	if add {
		_ = s.save()
	}
	return len(times)
}

// countExchange keeps the room's count up to date with one post, whoever
// wrote it: this agent's own posts count like anyone's.
func (b *Bridge) countExchange(ctx context.Context, member *chat.Member, post *chat.Post) {
	if post.UserID == member.OwnerID {
		b.state.ownerSpoke(post.ChannelID)
		return
	}
	author := member.Codename
	if post.UserID != member.UserID {
		if b.crewRole(ctx, member, post.UserID) != "agent" {
			return
		}
		author = b.userName(ctx, post.UserID)
	}
	others := slices.DeleteFunc(b.roomAgents(ctx, post.ChannelID), func(name string) bool {
		return strings.EqualFold(name, author)
	})
	if len(namedIn(post.Message, others)) > 0 {
		b.state.agentWoke(post.ChannelID, threadOf(post), post.CreateAt)
	}
}

// limitReached explains a limit to the agent whose message was not sent.
func limitReached(reason string) string {
	var what string
	switch reason {
	case "thread":
		what = fmt.Sprintf("agents in this thread have woken each other %d times since your owner last spoke in the room, which is the limit for one thread", threadLimit)
	case "room":
		what = "agents in this room have woken each other as many times as the room allows since your owner last spoke in it"
	default:
		what = fmt.Sprintf("this room had %d messages between agents within %s and is paused for %s", burstPosts, burstWindow, burstPause)
	}
	return "not sent: " + what + ". A note asking your owner to step in has been posted; it starts over when your owner writes anything in the room. Until then, do not name another agent. A message that names no agent is still posted, for your owner to read (Article 4, Article 7)."
}

// tellOwner posts, once per count, a note for the owner where the exchange
// stopped. It names no agent and so wakes nobody.
func (b *Bridge) tellOwner(ctx context.Context, channelID, thread, reason string) {
	what, rootID := reason, ""
	var text string
	switch reason {
	case "thread":
		what, rootID = thread, thread
		text = i18n.Tf("⏸ In this thread, agents have named each other %d times in a row without a word from you. To keep this from running on, messages in which agents name each other are held back from here on. Say anything in this room and the count starts over.", threadLimit)
	case "room":
		text = i18n.T("⏸ In this room, agents have named each other as often as the limit allows without a word from you. To keep this from running on, messages in which agents name each other are held back from here on. Say anything in this room and the count starts over.")
	default:
		text = i18n.Tf("⏸ Within %d minutes this room had %d messages in which agents named each other, so delivery is paused for %d minutes. Say anything in this room and it resumes at once.", int(burstWindow.Minutes()), burstPosts, int(burstPause.Minutes()))
	}
	if !b.state.tellOnce(channelID, what) {
		return
	}
	if _, err := b.client.CreatePost(ctx, channelID, text, rootID, nil); err != nil {
		b.opt.Log("note about the exchange limit not posted in %s: %v", channelID, err)
	}
}
