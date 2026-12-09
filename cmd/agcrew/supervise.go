package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/bridge"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
)

// What the launchers of CLIs without channels (Codex, Grok, opencode, agy)
// have in common. Each one is a supervisor that stays running: it runs the
// bridge itself, starts the CLI's own server (agy's is part of its
// terminal UI), talks to that server as a second client next to the CLI's
// terminal UI, and runs the terminal UI in the foreground. A chat message becomes a user message in the
// conversation on screen.

// channelTag wraps a chat event the way Claude Code shows a channel event,
// so every CLI sees chat in the same shape.
func channelTag(content string, meta map[string]string) string {
	keys := make([]string, 0, len(meta))
	for k := range meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	sb.WriteString(`<channel source="agentcrew"`)
	for _, k := range keys {
		fmt.Fprintf(&sb, " %s=%q", k, meta[k])
	}
	sb.WriteString(">\n")
	// The closing tag in a message body would end the tag early.
	sb.WriteString(strings.ReplaceAll(content, "</channel>", "</ channel>"))
	sb.WriteString("\n</channel>")
	return sb.String()
}

// sessionPusher delivers chat events to the conversation the user has open
// in the terminal UI. The CLI's own conversation id (a Codex thread, a Grok
// or opencode session, an agy conversation) changes when the user starts a
// new conversation;
// the agent, and so the session key, does not.
//
// Messages go out one at a time, in the order they came, from one
// goroutine, so that two posts a moment apart cannot overtake each other.
type sessionPusher struct {
	sessionKey string
	primer     func() string
	// send gives a conversation a user message. It must return once the
	// message is handed over, not when the turn it starts is over: the
	// next message waits for it.
	send func(conversation, text string) error
	// onSwitch runs when chat moves to another conversation; first is true
	// for the first one. It must not block for long when setConversation
	// is called from a read loop.
	onSwitch func(id string, first bool)
	logf     func(string, ...any)

	mu      sync.Mutex
	current string
	primed  map[string]bool
	// pending holds messages until there is a conversation; outbox holds
	// them until the sender gets to them.
	pending []string
	outbox  []delivery
	wake    chan struct{}
}

type delivery struct{ conversation, text string }

func newSessionPusher(sessionKey string, logf func(string, ...any)) *sessionPusher {
	p := &sessionPusher{sessionKey: sessionKey, primed: map[string]bool{}, logf: logf, wake: make(chan struct{}, 1)}
	go p.sender()
	return p
}

// conversation is the one receiving chat now, or "" before there is one.
func (p *sessionPusher) conversation() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current
}

// setConversation makes a conversation the one that receives chat.
func (p *sessionPusher) setConversation(id string) {
	p.mu.Lock()
	if p.current == id {
		p.mu.Unlock()
		return
	}
	first := p.current == ""
	p.current = id
	for _, text := range p.pending {
		p.outbox = append(p.outbox, delivery{id, text})
	}
	p.pending = nil
	p.mu.Unlock()
	p.poke()

	recordSession(p.sessionKey, id)
	if p.onSwitch != nil {
		p.onSwitch(id, first)
	}
}

// markPrimed notes that a conversation was told about the chat by other
// means, so that its first message goes without the explanation.
func (p *sessionPusher) markPrimed(id string) {
	p.mu.Lock()
	p.primed[id] = true
	p.mu.Unlock()
}

func (p *sessionPusher) push(content string, meta map[string]string) error {
	text := channelTag(content, meta)
	p.mu.Lock()
	if p.current == "" {
		p.pending = append(p.pending, text)
	} else {
		p.outbox = append(p.outbox, delivery{p.current, text})
	}
	p.mu.Unlock()
	p.poke()
	return nil
}

func (p *sessionPusher) poke() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *sessionPusher) sender() {
	for range p.wake {
		for {
			p.mu.Lock()
			if len(p.outbox) == 0 {
				p.mu.Unlock()
				break
			}
			d := p.outbox[0]
			p.outbox = p.outbox[1:]
			p.mu.Unlock()
			p.deliver(d)
		}
	}
}

// primedPath records that a conversation was given the instructions. It
// outlives this process: a conversation picked up again with --continue
// still has them in its history, and sending them again would only cost
// the tokens.
func primedPath(conversation string) string { return hashed("primed", conversation) }

func (p *sessionPusher) deliver(d delivery) {
	p.mu.Lock()
	primed := p.primed[d.conversation]
	p.mu.Unlock()
	if !primed {
		var mark struct {
			At int64 `json:"at"`
		}
		primed = config.ReadJSON(primedPath(d.conversation), &mark) == nil && mark.At > 0
	}
	text := d.text
	if !primed {
		// A conversation knows nothing about the chat until told. The
		// first message it gets carries the explanation.
		text = "[agentcrew] " + p.primer() + "\n\n" + text
	}
	if err := p.send(d.conversation, text); err != nil {
		// Not handed over, so not told either: the next message tries again.
		p.logf("message not delivered to %s: %v", d.conversation, err)
		return
	}
	p.mu.Lock()
	p.primed[d.conversation] = true
	p.mu.Unlock()
	if !primed {
		_ = config.WriteJSON(primedPath(d.conversation), map[string]int64{"at": time.Now().UnixMilli()})
	}
}

// openBridgeLog opens the file a supervisor writes its remarks to: the
// terminal belongs to the CLI.
func openBridgeLog(name string) (*os.File, func(string, ...any), error) {
	path := filepath.Join(config.StateDir(), name)
	if err := os.MkdirAll(config.StateDir(), 0o700); err != nil {
		return nil, nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, nil, err
	}
	logf := func(format string, a ...any) {
		fmt.Fprintf(f, time.Now().Format("2006-01-02 15:04:05 ")+format+"\n", a...)
	}
	return f, logf, nil
}

// signInFirst exchanges the token once before anything takes over the
// terminal, so that a wrong token or an unreachable server is said
// plainly, and remembers the session as this directory's latest.
func signInFirst(ctx context.Context, cfg config.Config, name, sessionKey string) (*chat.Session, error) {
	exchangeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	session, err := chat.Exchange(exchangeCtx, cfg.ServerURL, cfg.Token, name, sessionKey)
	cancel()
	if err != nil {
		return nil, i18n.Errorf("cannot sign in to %s: %w", cfg.ServerURL, err)
	}
	cwd, _ := os.Getwd()
	if err := config.WriteJSON(lastSessionPath(), sessionRecord{SessionKey: sessionKey, Directory: cwd}); err != nil {
		return nil, err
	}
	fmt.Fprint(os.Stderr, i18n.Tf("agcrew: this session is online as %s\n", session.Member.Codename))
	return session, nil
}

// serveTools makes the bridge's tools available on a Unix socket. Every
// `agcrew mcp` the CLI starts is a pipe to it (see pipeToTools), so
// however many MCP processes the CLI runs, there is one bridge. listed,
// when given, runs each time the CLI has been handed the list of tools.
func serveTools(ctx context.Context, b *bridge.Bridge, socket string, listed func()) (net.Listener, error) {
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				server := b.ToolServer()
				server.OnToolsList = listed
				_ = server.Serve(ctx, conn, conn)
			}()
		}
	}()
	return listener, nil
}

// announceNewConversation tells the owner that the agent's memory was
// emptied: a new conversation in the same terminal is the same agent, the
// counterpart of /clear in Claude Code.
func announceNewConversation(ctx context.Context, b *bridge.Bridge, codename string) {
	announceCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	b.MemoryCleared(announceCtx, i18n.Tf("— `%s` started a new conversation, which does not have the memory of the earlier one. It does not remember what it was told before; explain again if needed, or ask it to read the chat history. —", codename))
}

// runTerminalUI runs the CLI's terminal UI in the foreground until it
// exits. It gets the terminal's signals itself; this process only waits,
// and takes it down when the terminal goes away or this process is told
// to stop.
func runTerminalUI(bin string, args, env []string) error {
	signal.Ignore(syscall.SIGINT, syscall.SIGQUIT)
	ui := exec.Command(bin, args...)
	ui.Stdin, ui.Stdout, ui.Stderr = os.Stdin, os.Stdout, os.Stderr
	ui.Env = env
	if err := ui.Start(); err != nil {
		return i18n.Errorf("cannot start %s: %w", filepath.Base(bin), err)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGHUP, syscall.SIGTERM)
	go func() {
		<-stop
		_ = ui.Process.Signal(syscall.SIGTERM)
	}()
	err := ui.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		// Not an error of ours: the CLI ended the way it ended.
		return nil
	}
	return err
}

// findCLI is the path of a CLI, from its override variable or PATH.
func findCLI(name, envVar, product string) (string, error) {
	if bin := os.Getenv(envVar); bin != "" {
		return bin, nil
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		return "", i18n.Errorf("the %s command was not found; install %s first", name, product)
	}
	return bin, nil
}

// optionValue finds an option in a CLI's arguments, in the forms
// `--long value`, `--long=value` and `-s value`. It returns the index of
// the option, its value, and how many arguments it took (0 if absent).
func optionValue(args []string, long, short string) (index int, value string, width int) {
	for i, a := range args {
		if a == "--" {
			break
		}
		if long != "" && strings.HasPrefix(a, long+"=") {
			return i, strings.TrimPrefix(a, long+"="), 1
		}
		if (a == long || (short != "" && a == short)) && a != "" {
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				return i, args[i+1], 2
			}
			return i, "", 1
		}
	}
	return -1, "", 0
}

// hasFlag reports whether any of the given flags is among the arguments.
func hasFlag(args []string, flags ...string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		for _, f := range flags {
			if a == f || (strings.HasPrefix(f, "--") && strings.HasPrefix(a, f+"=")) {
				return true
			}
		}
	}
	return false
}

// continueKey is "continue the last session in this directory": the agent
// started last here, and the conversation it was last on.
func continueKey() (sessionKey, conversation string, err error) {
	var last, current sessionRecord
	if config.ReadJSON(lastSessionPath(), &last) != nil || last.SessionKey == "" {
		return "", "", errors.New(i18n.T("there is no session started with agentcrew in this directory to continue"))
	}
	if config.ReadJSON(hashed("keys", last.SessionKey), &current) != nil || current.ClaudeSessionID == "" {
		return "", "", errors.New(i18n.T("the last session left no conversation to continue"))
	}
	return last.SessionKey, current.ClaudeSessionID, nil
}

// keyForConversation is the agent a CLI conversation belongs to. A
// conversation that was never online becomes a new agent.
func keyForConversation(id string) string {
	var alias sessionRecord
	if config.ReadJSON(hashed("aliases", id), &alias) == nil && alias.SessionKey != "" {
		return alias.SessionKey
	}
	return newUUID()
}
