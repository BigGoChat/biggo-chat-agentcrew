// Package masterroom is the AgentMaster's side of the owner's AgentMaster
// room in the chat. The room holds the owner and the AgentMaster of each of
// their computers; the server lets no ordinary agent in. There the owner
// sees the sessions of each computer and brings ended ones back by
// pressing a button, which is easier on a phone than typing commands.
//
// The AgentMaster reads only the owner's posts in that room and does only
// what is on a fixed list: show the sessions, bring one back. Nothing in a
// post is run or passed on, and other AgentMasters' posts are ignored, so
// two of them cannot set each other off.
package masterroom

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/master"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/report"
)

// Options are what the room needs from the AgentMaster.
type Options struct {
	// Config returns the effective login, including environment overrides.
	// It may be read concurrently while connected or waiting to reconnect.
	Config func() (config.Config, error)
	// Host is the computer's name, as the owner will read it.
	Host string
	// WorkName is what the server names the AgentMaster's member after.
	WorkName string
	// StatePath is the file the room keeps between runs.
	StatePath string
	// Agents is the sessions started on this computer for the server,
	// most recently online first.
	Agents func(serverURL, ownerID string) []master.Agent
	// ReportAgents reads names without probing the live terminal sockets.
	ReportAgents func(serverURL, ownerID string) []string
	CustomName   string
	// AllowLocal binds socket requests to an authenticated login. A server
	// without a room can still verify the owner during session exchange.
	AllowLocal func(check func(server, owner string) bool)
	// Wake brings one back for the owner.
	Wake func(serverURL, ownerID, codename string) (result, detail string)
	// In is told the codename once the AgentMaster is in the room, and ""
	// when it is out.
	In func(codename string)
	// Log takes one line for the AgentMaster's log, ending in a newline.
	Log func(line string)
	Now func() time.Time
}

const (
	// late is how old a request found on reconnecting may be and still be
	// carried out. Bringing a session back long after the owner asked would
	// surprise more than help.
	late = 10 * time.Minute
	// smallRoom is up to how many members a message that names no
	// AgentMaster is answered by every one of them. In a bigger room the
	// owner names the one they mean.
	smallRoom = 8
	// buttons is how many sessions a menu offers to bring back; one more
	// button shows the menu again.
	buttons = 7
	// listed is how many sessions a menu lists.
	listed = 20
	// cursorSlack is how far back a catch-up reads: posts of a cluster's
	// servers can arrive out of order by a few seconds.
	cursorSlack = 30 * time.Second
	menusKept   = 32
)

// refresh is the action of the button that shows the menu again.
const refresh = ""

// menu is one posted list with buttons: for each button, the session it
// brings back, or refresh.
type menu struct {
	PostID string `json:"post_id"`
	// Thread is where the answer goes: the thread the menu is in, or the
	// menu's own.
	Thread  string   `json:"thread"`
	Actions []string `json:"actions"`
}

type state struct {
	// SessionKey is the AgentMaster's own, made the first time. The same
	// key is the same member, and so the same codename, after a restart.
	SessionKey string                `json:"session_key"`
	Keys       map[string]string     `json:"keys,omitempty"`
	Channels   map[string]*roomState `json:"channels,omitempty"`
	// A legacy cursor can only be attributed when there was a single room.
	Rooms map[string]string `json:"rooms,omitempty"`
	roomState
}

type roomState struct {
	Joined  int64            `json:"joined,omitempty"`
	Cursor  int64            `json:"cursor,omitempty"`
	Handled []string         `json:"handled,omitempty"` // legacy IDs without timestamps
	Recent  map[string]int64 `json:"recent,omitempty"`
	Menus   []menu           `json:"menus,omitempty"`
}

// Room is the AgentMaster in its room.
type Room struct {
	opt Options

	sameLogin func() bool
	state     state
	current   *roomState
	server    string
	client    *chat.Client
	member    chat.Member
	channel   string
	members   int
	counted   time.Time
	loggedIn  string // the last thing logged about signing in, said once
}

func New(opt Options) *Room {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.In == nil {
		opt.In = func(string) {}
	}
	r := &Room{opt: opt}
	_ = config.ReadJSON(opt.StatePath, &r.state)
	if r.state.SessionKey == "" {
		r.state.SessionKey = newMasterKey()
	}
	if r.state.Keys == nil {
		r.state.Keys = map[string]string{}
	}
	if r.state.Channels == nil {
		r.state.Channels = map[string]*roomState{}
	}
	return r
}

func newMasterKey() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "agentmaster-" + hex.EncodeToString(b[:])
}

// selectRoom runs before the listener starts. A cluster's clock skew
// allowance must never extend reception back past our first join.
func (r *Room) selectRoom() bool {
	key := r.server + "\n" + r.member.OwnerID + "\n" + r.channel
	r.current = r.state.Channels[key]
	if r.current != nil {
		return false
	}
	now := r.member.LastConnectAt
	if now == 0 {
		now = r.opt.Now().UnixMilli()
	}
	first := true
	r.current = &roomState{Joined: now, Cursor: now}
	if len(r.state.Rooms) == 1 && r.state.Rooms[r.server] == r.channel {
		*r.current = r.state.roomState
		first = false
		r.state.roomState = roomState{}
		r.state.Rooms = nil
	}
	r.state.Channels[key] = r.current
	r.save()
	return first
}

// The session owns the state until listen hands it to its single worker.
// listen joins that worker before returning ownership to the next session.
func (r *Room) save() {
	if err := config.WriteJSON(r.opt.StatePath, r.state); err != nil {
		r.opt.Log(i18n.Tf("agcrew: cannot save %[1]s: %[2]v\n", r.opt.StatePath, err))
	}
}

// Treat a missing or unreadable login as signed out. Never keep using
// credentials from an earlier successful read.
func (r *Room) login() config.Config {
	cfg, err := r.opt.Config()
	if err != nil || cfg.Token == "" {
		return config.Config{}
	}
	return cfg
}

// Run binds the socket, all HTTP requests and reconnect timers to the
// same login. Polling also handles an idle socket and a long retry delay.
// Sensitive operations check again at the point of use.
func (r *Room) Run(ctx context.Context) {
	for ctx.Err() == nil {
		cfg := r.login()
		loginCtx, stop := context.WithCancel(ctx)
		current := func() bool {
			if loginCtx.Err() != nil {
				return false
			}
			if r.login() != cfg {
				stop()
				return false
			}
			return loginCtx.Err() == nil
		}
		var watcher sync.WaitGroup
		watcher.Go(func() {
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-loginCtx.Done():
					return
				case <-tick.C:
					if !current() {
						return
					}
				}
			}
		})
		r.runLogin(loginCtx, cfg, current)
		stop()
		watcher.Wait()
		if ctx.Err() != nil {
			return
		}
		// Keep the per-site member keys, but never replay requests made
		// while this machine was signed into another account.
		r.state.Channels = map[string]*roomState{}
		r.state.Rooms, r.state.roomState = nil, roomState{}
		r.current, r.client, r.sameLogin = nil, nil, nil
		r.save()
	}
}

func (r *Room) runLogin(ctx context.Context, cfg config.Config, current func() bool) {
	if cfg.Token == "" {
		r.say(i18n.T("agcrew: not in the AgentMaster room: this computer is not signed in to the chat (agcrew login)\n"))
		<-ctx.Done()
		return
	}
	if r.opt.AllowLocal != nil {
		defer r.opt.AllowLocal(nil)
	}
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		began := r.opt.Now()
		wait := r.session(ctx, cfg, current, backoff)
		r.opt.In("")
		if ctx.Err() != nil {
			return
		}
		if r.opt.Now().Sub(began) > time.Minute {
			backoff = 5 * time.Second
		} else if wait == backoff {
			backoff = min(backoff*2, 5*time.Minute)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// say logs a line about signing in, unless it was the last one logged:
// a server that keeps refusing is said once, not every few minutes.
func (r *Room) say(line string) {
	repeated := r.loggedIn == line
	r.loggedIn = line
	if !repeated {
		r.opt.Log(line)
	}
}

// session signs in, joins the room and listens until the connection
// breaks; it returns how long to wait before trying again.
func (r *Room) session(parent context.Context, cfg config.Config, current func() bool, backoff time.Duration) time.Duration {
	ctx, stop := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer stop()
	sameLogin := func() bool { return ctx.Err() == nil && current() }
	key := r.state.Keys[cfg.ServerURL]
	if key == "" {
		key = r.state.SessionKey
	}
	signIn := func(ctx context.Context) (*chat.Session, error) {
		if !sameLogin() {
			return nil, context.Canceled
		}
		return chat.ExchangeAs(ctx, cfg.ServerURL, cfg.Token, r.opt.WorkName, key, chat.KindMaster)
	}
	// An old server may have silently registered the key as an ordinary
	// member. Rotate only on an explicit permanent conflict, once per login.
	if err := config.WriteJSON(r.opt.StatePath, r.state); err != nil {
		return r.refused(err, backoff)
	}
	session, err := signIn(ctx)
	if !sameLogin() {
		return 0
	}
	if chat.KindMismatch(err) {
		key = newMasterKey()
		r.state.Keys[cfg.ServerURL] = key
		if err := config.WriteJSON(r.opt.StatePath, r.state); err != nil {
			return r.refused(err, backoff)
		}
		session, err = signIn(ctx)
	}
	if !sameLogin() {
		return 0
	}
	if err != nil {
		if r.opt.AllowLocal != nil && (chat.StatusOf(err) == 401 || chat.StatusOf(err) == 403) {
			r.opt.AllowLocal(nil)
		}
		return r.refused(err, backoff)
	}
	if r.opt.AllowLocal != nil {
		verified := session.Member.OwnerID
		r.opt.AllowLocal(func(server, owner string) bool {
			return verified != "" && server == cfg.ServerURL && owner == verified && current()
		})
	}
	if session.Member.Kind != chat.KindMaster || session.Member.OwnerID == "" {
		return r.refused(&chat.APIError{Status: 404}, backoff)
	}
	if err := cfg.RememberOwner(session.Member.OwnerID); err != nil {
		return r.refused(err, backoff)
	}
	client := &chat.Client{ServerURL: cfg.ServerURL}
	status := report.Master(r.opt.CustomName, config.StateDir(), sameLogin, func() []string {
		return r.opt.ReportAgents(cfg.ServerURL, session.Member.OwnerID)
	})
	client.SetToken(session.SessionToken)
	client.Reauth = func(ctx context.Context) bool {
		if !sameLogin() {
			return false
		}
		again, err := signIn(ctx)
		if err != nil || !sameLogin() || again.Member.Kind != chat.KindMaster || again.Member.UserID != session.Member.UserID || again.Member.OwnerID != session.Member.OwnerID {
			return false
		}
		client.SetToken(again.SessionToken)
		status.Refresh()
		return true
	}
	channel, err := client.JoinMasterRoom(ctx)
	if !sameLogin() {
		return 0
	}
	if err != nil {
		return r.refused(err, backoff)
	}

	if r.opt.ReportAgents != nil {
		status.Refresh()
		workers.Go(func() { status.Run(ctx, client) })
	}
	r.sameLogin = sameLogin
	r.server, r.client, r.member, r.channel = cfg.ServerURL, client, session.Member, channel
	r.counted = time.Time{}
	first := r.selectRoom()
	r.say(i18n.Tf("agcrew: in the AgentMaster room as %s\n", session.Member.Codename))
	r.opt.In(session.Member.Codename)
	if first {
		r.introduce(ctx)
	}

	if !sameLogin() {
		return 0
	}
	err = r.listen(ctx)
	if ctx.Err() != nil {
		return 0
	}
	if err != nil && !errors.Is(err, chat.ErrSocketAuth) {
		r.say(i18n.Tf("agcrew: the connection to the AgentMaster room broke: %v\n", err))
	}
	return backoff
}

// refused says why the AgentMaster is not in its room, and how long to
// wait: a refusal stays a while, a network error may not.
func (r *Room) refused(err error, backoff time.Duration) time.Duration {
	switch chat.StatusOf(err) {
	case 0:
		r.say(i18n.Tf("agcrew: cannot reach the chat for the AgentMaster room: %v\n", err))
		return backoff
	case 404, 405:
		r.say(i18n.T("agcrew: not in the AgentMaster room: this chat server has none\n"))
	default:
		r.say(i18n.Tf("agcrew: not in the AgentMaster room: %v\n", err))
	}
	return 30 * time.Minute
}

// One worker owns the cursor. Reconnect on overflow or a failed catch-up
// so a live event can never skip the gap in the durable post history.
func (r *Room) listen(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	var worker sync.WaitGroup
	defer func() { cancel(); worker.Wait() }()
	posts := make(chan *chat.Post, 256)
	return chat.Listen(ctx, r.server, r.client.Token(), 0, func() {
		worker.Go(func() {
			if !r.catchUp(ctx) {
				cancel()
				return
			}
			for {
				select {
				case <-ctx.Done():
					return
				case post := <-posts:
					if ctx.Err() != nil {
						return
					}
					r.consider(ctx, post, false)
				}
			}
		})
	}, func(e *chat.Event) {
		if e.Event != "posted" || e.Broadcast.ChannelID != r.channel {
			return
		}
		if post, _, ok := e.PostedPost(); ok {
			select {
			case posts <- post:
			default:
				cancel()
			}
		}
	})
}

// catchUp reads what was posted while the AgentMaster was not listening.
func (r *Room) catchUp(ctx context.Context) bool {
	client, channel, since := r.client, r.channel, r.current.Cursor-cursorSlack.Milliseconds()
	list, err := client.PostsSince(ctx, channel, max(since, 0))
	if err != nil {
		r.opt.Log(i18n.Tf("agcrew: cannot read the AgentMaster room: %v\n", err))
		return false
	}
	posts := make([]*chat.Post, 0, len(list.Posts))
	for _, post := range list.Posts {
		posts = append(posts, post)
	}
	sort.Slice(posts, func(i, j int) bool { return posts[i].CreateAt < posts[j].CreateAt })
	for _, post := range posts {
		if ctx.Err() != nil {
			return false
		}
		r.consider(ctx, post, r.opt.Now().Sub(time.UnixMilli(post.CreateAt)) > late)
	}
	return true
}

// first reports whether the post has not been considered before, and
// notes it.
func (r *Room) first(post *chat.Post) bool {
	s := r.current
	if post.CreateAt < s.Joined || post.CreateAt < s.Cursor-cursorSlack.Milliseconds() {
		return false
	}
	if s.Recent == nil {
		s.Recent = make(map[string]int64)
		for _, id := range s.Handled {
			s.Recent[id] = s.Cursor
		}
		s.Handled = nil
	}
	if _, seen := s.Recent[post.ID]; seen {
		return false
	}
	s.Cursor = max(s.Cursor, post.CreateAt)
	s.Recent[post.ID] = post.CreateAt
	for id, at := range s.Recent {
		if at < s.Cursor-cursorSlack.Milliseconds() {
			delete(s.Recent, id)
		}
	}
	r.save()
	return true
}

// consider acts on a post in the room, if it is the owner's and is for
// this AgentMaster. old is set for one found on reconnecting that is too
// old to carry out.
func (r *Room) consider(ctx context.Context, post *chat.Post, old bool) {
	me, owner, channel := r.member, r.member.OwnerID, r.channel
	if ctx.Err() != nil || r.sameLogin != nil && !r.sameLogin() || post.ChannelID != channel || post.DeleteAt != 0 || !r.first(post) {
		return
	}
	// Only the owner's own posts. The server writes the user id; a post
	// cannot claim to be someone else's.
	if post.UserID != owner || post.Type != "" {
		return
	}
	if question := answerTo(post); question != "" {
		m, ok := r.takeMenu(question)
		if !ok {
			return // another AgentMaster's question
		}
		selected := selectedOption(post)
		if selected < 0 || selected >= len(m.Actions) {
			return
		}
		if old {
			r.post(ctx, m.Thread, r.tooLate()+"\n\n")
			return
		}
		r.act(ctx, post, m.Thread, m.Actions[selected])
		return
	}

	thread := post.RootID
	if !r.addressed(ctx, post, me) {
		return
	}
	if old {
		r.post(ctx, thread, r.tooLate()+"\n\n")
		return
	}
	// A codename on its own is a request to bring that session back.
	words := strings.Fields(strings.ReplaceAll(strings.ToLower(post.Message), "@"+me.Codename, " "))
	if len(words) == 1 {
		name := strings.TrimPrefix(words[0], "@")
		for _, a := range r.opt.Agents(r.server, owner) {
			if a.Codename == name {
				r.act(ctx, post, thread, name)
				return
			}
		}
	}
	r.post(ctx, thread, "")
}

// addressed reports whether an owner's typed message is for this
// AgentMaster: it names it, it is in a thread the AgentMaster started, or
// it names no one in a room small enough for every AgentMaster to answer.
func (r *Room) addressed(ctx context.Context, post *chat.Post, me chat.Member) bool {
	if chat.Mentions(post.Message, me.Codename) {
		return true
	}
	if post.RootID != "" {
		client := r.client
		root, err := client.GetPost(ctx, post.RootID)
		return err == nil && root.UserID == me.UserID
	}
	return len(chat.AtNames(post.Message)) == 0 && r.roomSize(ctx) <= smallRoom
}

func (r *Room) roomSize(ctx context.Context) int {
	if r.opt.Now().Sub(r.counted) < time.Minute {
		return r.members
	}
	client, channel := r.client, r.channel
	ids, err := client.ChannelMemberIDs(ctx, channel)
	if err != nil {
		return smallRoom + 1
	}
	r.members, r.counted = len(ids), r.opt.Now()
	return len(ids)
}

// act carries out one request of the owner's and answers in the thread:
// what happened, then the menu again.
func (r *Room) act(ctx context.Context, request *chat.Post, thread, action string) {
	if action == refresh {
		r.post(ctx, thread, "")
		return
	}
	client, me := r.client, r.member.UserID
	// Bringing a session back takes up to a minute; this says it arrived.
	_ = client.AddReaction(ctx, me, request.ID, "eyes")
	if ctx.Err() != nil || r.sameLogin != nil && !r.sameLogin() {
		return
	}
	result, detail := r.opt.Wake(r.server, r.member.OwnerID, action)
	r.post(ctx, thread, r.outcome(action, result, detail)+"\n\n")
}

func (r *Room) outcome(name, result, detail string) string {
	code := "`" + name + "`"
	switch result {
	case master.Online:
		return i18n.Tf("%s is back online, on the conversation it was on.", code)
	case master.OnlineFresh:
		return i18n.Tf("%s is back online, in a new conversation: the one it was on could not be continued.", code)
	case master.NotOnline:
		return i18n.Tf("%[1]s was started but is not online yet. It may be waiting for an answer: agcrew attach %[2]s on %[3]s shows it.", code, name, r.opt.Host)
	case master.Running:
		return i18n.Tf("%s is running already.", code)
	case master.Unknown:
		return i18n.Tf("No session called %[1]s was started on %[2]s.", code, r.opt.Host)
	case master.Full:
		return i18n.Tf("%[1]s was not started: %[2]s sessions run on %[3]s, the most this AgentMaster starts.", code, detail, r.opt.Host)
	}
	return i18n.Tf("%s could not be started. Check the AgentMaster log on this computer.", code)
}

func (r *Room) tooLate() string {
	return i18n.Tf("This was asked while the AgentMaster on %s was not connected, more than ten minutes ago, so nothing was done. Ask again if it is still wanted.", r.opt.Host)
}

// introduce is the first post in a room the AgentMaster has not been in.
func (r *Room) introduce(ctx context.Context) {
	r.post(ctx, "", i18n.Tf("The AgentMaster of %s is here. Write to it here to see this list again.", r.opt.Host)+"\n\n")
}

// post answers in the thread (the main conversation when it is "") with
// lead, then the list of sessions and their buttons.
func (r *Room) post(ctx context.Context, thread, lead string) {
	client, channel, server := r.client, r.channel, r.server
	text, actions := r.menu(server)
	if ctx.Err() != nil || r.sameLogin != nil && !r.sameLogin() {
		return
	}
	text = lead + text
	if len(actions) < 2 {
		if _, err := client.CreatePost(ctx, channel, text, thread, nil); err != nil {
			r.opt.Log(i18n.Tf("agcrew: cannot post in the AgentMaster room: %v\n", err))
		}
		return
	}
	labels := make([]string, len(actions))
	for i, action := range actions {
		if action == refresh {
			labels[i] = i18n.T("Show the list again")
		} else {
			labels[i] = i18n.Tf("Bring back %s", action)
		}
	}
	post, err := client.CreatePostWithProps(ctx, channel, text, thread, map[string]any{
		"agentcrew": map[string]any{"ask": map[string]any{"kind": "choice", "multiple": false, "options": labels}},
	})
	if err != nil {
		r.opt.Log(i18n.Tf("agcrew: cannot post in the AgentMaster room: %v\n", err))
		return
	}
	root := thread
	if root == "" {
		root = post.ID
	}
	r.current.Menus = append(r.current.Menus, menu{PostID: post.ID, Thread: root, Actions: actions})
	if over := len(r.current.Menus) - menusKept; over > 0 {
		r.current.Menus = r.current.Menus[over:]
	}
	r.save()
}

// menu is the list of this computer's sessions, and the buttons under it.
func (r *Room) menu(server string) (string, []string) {
	agents := r.opt.Agents(server, r.member.OwnerID)
	if len(agents) == 0 {
		return i18n.Tf("No session has been started on %s yet.", r.opt.Host), nil
	}
	var sb strings.Builder
	sb.WriteString(i18n.Tf("Sessions on %s:", r.opt.Host))
	var ended []string
	for i, a := range agents {
		if a.State == master.StateEnded {
			ended = append(ended, a.Codename)
		}
		if i < listed {
			fmt.Fprintf(&sb, "\n- `%s` · %s · %s", a.Codename, a.CLI, stateLabel(a.State))
		}
	}
	if len(agents) > listed {
		sb.WriteString("\n- " + i18n.Tf("and %d more", len(agents)-listed))
	}
	if len(ended) == 0 {
		sb.WriteString("\n\n" + i18n.T("None of them has ended."))
		return sb.String(), nil
	}
	sb.WriteString("\n\n" + i18n.T("Press a button to bring an ended session back, or write its codename here."))
	actions := append(slices.Clone(ended[:min(len(ended), buttons)]), refresh)
	return sb.String(), actions
}

func stateLabel(state string) string {
	switch state {
	case master.StateOnline:
		return i18n.T("online")
	case master.StateWaiting:
		return i18n.T("not online")
	case master.StateOwn:
		return i18n.T("running in a terminal")
	}
	return i18n.T("ended")
}

// takeMenu finds and forgets a menu of this AgentMaster's: its buttons have
// been pressed, and the server lets them be pressed only once.
func (r *Room) takeMenu(postID string) (menu, bool) {
	i := slices.IndexFunc(r.current.Menus, func(m menu) bool { return m.PostID == postID })
	if i < 0 {
		return menu{}, false
	}
	m := r.current.Menus[i]
	r.current.Menus = slices.Delete(r.current.Menus, i, i+1)
	r.save()
	return m, true
}

// answerTo is the question a post answers, when the owner answered with a
// button. Only the server writes that mark.
func answerTo(post *chat.Post) string {
	crew, _ := post.Props["agentcrew"].(map[string]any)
	answer, _ := crew["answer"].(map[string]any)
	id, _ := answer["post_id"].(string)
	return id
}

// selectedOption is the button that was pressed, -1 when it cannot be told.
func selectedOption(post *chat.Post) int {
	crew, _ := post.Props["agentcrew"].(map[string]any)
	answer, _ := crew["answer"].(map[string]any)
	selected, _ := answer["selected"].([]any)
	if len(selected) != 1 {
		return -1
	}
	n, ok := selected[0].(float64)
	if !ok || n != float64(int(n)) {
		return -1
	}
	return int(n)
}
