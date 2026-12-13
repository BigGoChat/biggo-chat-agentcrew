package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/detach"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/master"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/masterroom"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/pty"
)

// The AgentMaster is the one process of an account on a computer that
// brings ended sessions back when an agent asks: agcrew master. It is a
// program that does what is on a short list and nothing else; it has no
// model, and no way to be told to run something.

// masterSock is where the sessions of this account find it.
func masterSock() string { return filepath.Join(config.StateDir(), "master.sock") }

// What an agent may ask for, and how much may run. An agent that is being
// misled, or two that keep starting each other, are stopped here.
const (
	wakesPerAgent      = 6
	wakeWindow         = 10 * time.Minute
	defaultMaxSessions = 30
	maxSessionsEnv     = "AGENTCREW_MASTER_MAX_SESSIONS"
	masterNameEnv      = "AGENTCREW_MASTER_NAME"
)

type agentMaster struct {
	started time.Time
	host    string
	service bool // started by the system's service manager
	// maxSessions is how many sessions may be held before a request to
	// start another is refused.
	maxSessions int
	// bring starts a session and waits for it to be online; bringBack.
	bring func(agentRecord) (online, fresh bool, err error)
	now   func() time.Time
	log   func(line string)

	mu      sync.Mutex
	asked   map[string][]time.Time // by the agent that asked
	waking  map[string]bool        // by the agent being started
	allowed func(server, owner string) bool
	room    string // its codename in the AgentMaster room
}

func newAgentMaster() *agentMaster {
	host, _ := os.Hostname()
	limit := defaultMaxSessions
	if n, err := strconv.Atoi(os.Getenv(maxSessionsEnv)); err == nil && n > 0 {
		limit = n
	}
	service := os.Getenv(serviceEnv) != ""
	// Not for the sessions it starts: a person who runs agcrew master in
	// one of them is not the service manager.
	os.Unsetenv(serviceEnv)
	return &agentMaster{
		started: time.Now(), host: host, service: service, maxSessions: limit,
		bring: bringBack, now: time.Now,
		log: func(line string) {
			if service && runtime.GOOS != "linux" {
				// Into a file of its own, where nothing else marks the time.
				line = time.Now().Format("2006-01-02 15:04:05 ") + line
			}
			fmt.Fprint(os.Stderr, line)
		},
		asked:  map[string][]time.Time{},
		waking: map[string]bool{},
	}
}

func (m *agentMaster) allowLocal(check func(string, string) bool) {
	m.mu.Lock()
	m.allowed = check
	m.mu.Unlock()
}

func (m *agentMaster) handle(request master.Request) master.Reply {
	m.mu.Lock()
	room, allowed := m.room, m.allowed
	m.mu.Unlock()
	reply := master.Reply{Host: m.host, PID: os.Getpid(), Started: m.started, Service: m.service, Room: room}
	switch request.Do {
	case master.DoStatus:
		reply.Result = master.Listed
		if allowed != nil && allowed(request.Server, request.OwnerID) {
			reply.Agents = localAgents(request.Server, request.OwnerID)
		} else if request.OwnerID != "" {
			reply.Room = ""
		}
	case master.DoWake:
		reply.Room = ""
		reply.Result, reply.Detail = m.wake(request)
	default:
		reply.Result, reply.Detail = master.Failed, "unknown request"
	}
	return reply
}

// localAgents is the agents of the server whose sessions were started on
// this computer, and how each stands.
func localAgents(serverURL, ownerID string) []master.Agent {
	held := detach.List(terminalsDir())
	var agents []master.Agent
	for _, r := range knownAgents(serverURL, ownerID) {
		agents = append(agents, master.Agent{Codename: r.Codename, CLI: r.CLI, Dir: r.Directory, State: r.state(held)})
	}
	return agents
}

// state is how the agent's session stands.
func (r agentRecord) state(held []detach.Info) string {
	switch h, ok := r.heldAs(held); {
	case ok && h.Online:
		return master.StateOnline
	case ok:
		return master.StateWaiting
	case r.alive():
		return master.StateOwn
	}
	return master.StateEnded
}

// wake brings one agent's session back for the agent that asks.
func (m *agentMaster) wake(request master.Request) (result, detail string) {
	from := request.From
	if from == "" {
		from = "?"
	}
	return m.bringFor(request.Server, request.OwnerID, request.Name, from, true)
}

// ownerWake brings one back because the owner pressed a button in the
// AgentMaster room. The owner is not limited to so many requests: the
// limit is there for agents that are misled or that keep starting each
// other. It is not reachable through the socket, which any process of the
// account can write to.
func (m *agentMaster) ownerWake(serverURL, ownerID, name string) (result, detail string) {
	return m.bringFor(serverURL, ownerID, name, i18n.T("the owner (AgentMaster room)"), false)
}

func (m *agentMaster) bringFor(serverURL, ownerID, name, from string, limited bool) (result, detail string) {
	m.mu.Lock()
	allowed := m.allowed
	m.mu.Unlock()
	if allowed == nil || !allowed(serverURL, ownerID) {
		return master.Unknown, ""
	}
	name = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	var record *agentRecord
	for _, r := range knownAgents(serverURL, ownerID) {
		// The whole codename: an agent that guesses does not get the
		// nearest one.
		if r.Codename == name && ownerID != "" && ownerID == r.OwnerID {
			record = &r
			break
		}
	}
	if record == nil {
		return master.Unknown, ""
	}
	m.mu.Lock()
	held := detach.List(terminalsDir())
	if state := record.state(held); state != master.StateEnded {
		m.mu.Unlock()
		return master.Running, state
	}

	// A newly started holder already counts, even before it has a
	// codename. Count reservations only until their sockets appear.
	occupied := len(held)
	for key := range m.waking {
		if !slices.ContainsFunc(held, func(h detach.Info) bool { return h.SessionKey == key }) {
			occupied++
		}
	}
	key := record.SessionKey
	switch {
	case m.waking[key]:
		m.mu.Unlock()
		return master.Running, master.StateWaiting
	case occupied >= m.maxSessions:
		m.mu.Unlock()
		m.log(i18n.Tf("agcrew: %[1]s asked for %[2]s and was refused: %[3]d sessions are running, the most this AgentMaster starts\n", from, name, occupied))
		return master.Full, strconv.Itoa(m.maxSessions)
	}
	if limited {
		now := m.now()
		recent := m.asked[from][:0]
		for _, at := range m.asked[from] {
			if now.Sub(at) < wakeWindow {
				recent = append(recent, at)
			}
		}
		if len(recent) >= wakesPerAgent {
			m.asked[from] = recent
			m.mu.Unlock()
			m.log(i18n.Tf("agcrew: %[1]s asked for %[2]s and was refused: it has asked too often\n", from, name))
			return master.Limited, ""
		}
		m.asked[from] = append(recent, now)
	}
	m.waking[key] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.waking, key)
		m.mu.Unlock()
	}()

	// Probing terminal sockets may take time. Recheck the same login.
	if !allowed(serverURL, ownerID) {
		return master.Unknown, ""
	}
	online, fresh, err := m.bring(*record)
	switch {
	case err != nil:
		m.log(i18n.Tf("agcrew: %[1]s asked for %[2]s, which could not be started: %[3]v\n", from, name, err))
		return master.Failed, ""
	case !online:
		m.log(i18n.Tf("agcrew: %[1]s asked for %[2]s, which was started but is not online yet. It may be waiting for an answer: agcrew attach %[2]s shows it\n", from, name))
		return master.NotOnline, ""
	case fresh:
		m.log(i18n.Tf("agcrew: %[1]s asked for %[2]s, which is online again, in a new conversation\n", from, name))
		return master.OnlineFresh, ""
	}
	m.log(i18n.Tf("agcrew: %[1]s asked for %[2]s, which is online again\n", from, name))
	return master.Online, ""
}

// cmdMaster is agcrew master: the AgentMaster itself; with "status"
// whether one is running, with "enable" and "disable" whether the system
// starts it.
func cmdMaster(args []string) error {
	switch {
	case len(args) == 1 && args[0] == "status":
		return masterStatus()
	case len(args) == 1 && args[0] == "enable":
		return enableMaster()
	case len(args) == 1 && args[0] == "disable":
		return disableMaster()
	case len(args) > 0:
		return errors.New(i18n.T("usage: agcrew master [status|enable|disable]"))
	}
	if !pty.Supported {
		return errors.New(i18n.T("on this system a session runs on the terminal it is started in, so there is nothing an AgentMaster could start"))
	}
	if err := os.MkdirAll(config.StateDir(), 0o700); err != nil {
		return err
	}
	// Nothing hangs up on it: it is meant to outlive the terminal it was
	// started from, the way the sessions it starts do.
	signal.Ignore(syscall.SIGHUP)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	m := newAgentMaster()
	var rooms sync.WaitGroup
	defer rooms.Wait()
	defer stop()
	err := master.Serve(ctx, masterSock(), m.handle, func() {
		fmt.Fprint(os.Stderr, i18n.T("agcrew: the AgentMaster of this account is running. It brings a session that has ended back online when an agent asks for it, or when you press a button in the AgentMaster room of the chat. Ctrl-C ends it; the sessions it started keep running\n"))
		// Only the account's one AgentMaster signs in: each sign-in ends
		// the session of the one before.
		rooms.Go(func() { m.inRoom(ctx) })
	})
	if errors.Is(err, master.ErrRunning) {
		if m.service {
			// Not a failure to start again from: one runs, in a terminal.
			fmt.Fprint(os.Stderr, i18n.T("agcrew: an AgentMaster is running for this account already, so this one ends\n"))
			return nil
		}
		return errors.New(i18n.T("an AgentMaster is running for this account already; agcrew master status shows it"))
	}
	return err
}

// inRoom keeps the AgentMaster in the owner's AgentMaster room, where the
// owner sees this computer's sessions and brings them back with a button.
func (m *agentMaster) inRoom(ctx context.Context) {
	// The name the owner tells the computers apart by, in the codename
	// and in what it posts.
	name := masterWorkName(m.host)
	room := masterroom.New(masterroom.Options{
		Config:       config.Load,
		Host:         name,
		WorkName:     name,
		StatePath:    filepath.Join(config.StateDir(), "master-room.json"),
		Agents:       localAgents,
		ReportAgents: reportAgents,
		CustomName:   os.Getenv(masterNameEnv),
		AllowLocal:   m.allowLocal,
		Wake:         m.ownerWake,
		In: func(codename string) {
			m.mu.Lock()
			m.room = codename
			m.mu.Unlock()
		},
		Log: m.log,
	})
	room.Run(ctx)
}

// masterWorkName is what the AgentMaster is called in the room: the
// computer's name, which is what the owner needs to tell them apart.
func masterWorkName(host string) string {
	if name := strings.TrimSpace(os.Getenv(masterNameEnv)); name != "" {
		return name
	}
	if short, _, _ := strings.Cut(host, "."); short != "" {
		return short
	}
	return "agentmaster"
}

func masterStatus() error {
	setUp := serviceSetUp()
	reply, running := runningMaster()
	switch {
	case running && reply.Service:
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: the AgentMaster of this account is running (process %[1]d, since %[2]s) and starts by itself\n", reply.PID, reply.Started.Local().Format("2006-01-02 15:04")))
	case running:
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: the AgentMaster of this account is running in a terminal (process %[1]d, since %[2]s)\n", reply.PID, reply.Started.Local().Format("2006-01-02 15:04")))
	case setUp:
		return i18n.Errorf("the AgentMaster is set up to start by itself but is not running; %s says why", masterLogHint())
	default:
		return errors.New(i18n.T("no AgentMaster is running for this account. agcrew master starts it here; agcrew master enable has it start by itself"))
	}
	if running && reply.Room != "" {
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: it is in the AgentMaster room as %s\n", reply.Room))
	}
	return nil
}
