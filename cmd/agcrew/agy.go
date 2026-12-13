package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/agy"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/bridge"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/plugin"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/report"
)

// How the Antigravity CLI (agy) is put online. agy has no channels, so
// this process runs its terminal UI with one more workspace directory
// whose .agents/ carries the agentcrew tools (an MCP server), the chat
// skill and a hook; learns from the hook, which runs at every model call,
// which conversation the terminal UI is on; sends chat as user messages
// into that conversation; and relays the permission prompts it finds
// waiting there to the owner.
//
// A message sent this way runs with the settings of the conversation's
// last turn, so a new conversation has to have had a turn from the
// terminal UI first. And agy starts its MCP servers only when the terminal
// UI begins its first turn: a turn that starts before they are up has no
// tools to answer chat with. Every session therefore opens with an
// introduction as the terminal UI's first prompt, a resumed one too, and
// chat is held back until agy has listed the agentcrew tools and that
// first turn is over (see followAgyConversations).

// agy reads its flags the way Go's flag package does: with one dash or
// two, and the value after "=" or as the next argument. agyFlag splits one
// argument that way; ok is false for what is not a flag.
func agyFlag(arg string) (name, value string, inline, ok bool) {
	if len(arg) < 2 || arg[0] != '-' || arg == "--" {
		return "", "", false, false
	}
	rest := strings.TrimPrefix(arg[1:], "-")
	if rest == "" || rest[0] == '-' || rest[0] == '=' {
		return "", "", false, false
	}
	name, value, inline = strings.Cut(rest, "=")
	return name, value, inline, true
}

// agyOption finds a flag by any of its names, given without dashes. It
// returns the index of the flag, its value, and how many arguments it took
// (0 if absent).
func agyOption(args []string, names ...string) (index int, value string, width int) {
	for i, a := range args {
		if a == "--" {
			break
		}
		name, v, inline, ok := agyFlag(a)
		if !ok || !slices.Contains(names, name) {
			continue
		}
		if inline {
			return i, v, 1
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			return i, args[i+1], 2
		}
		return i, "", 1
	}
	return -1, "", 0
}

func agyHas(args []string, names ...string) bool {
	_, _, width := agyOption(args, names...)
	return width > 0
}

// agy's subcommands, and its flags that take no value (a word after one
// of those is not its value). From `agy --help` of 1.5.24.
var (
	agySubcommands = []string{"acp", "agent", "agents", "changelog", "conversations", "help", "install", "mcp",
		"mic-serve", "models", "plugin", "plugins", "remote-control", "update"}
	agyBoolFlags = []string{"c", "continue", "dangerously-skip-permissions", "disable-slash-commands", "new-project",
		"remote-agent", "remote-control", "sandbox"}
)

// agySubcommand is the subcommand the arguments run, if they run one
// instead of the terminal UI.
func agySubcommand(args []string) string {
	for i, a := range args {
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		if i > 0 {
			if name, _, inline, ok := agyFlag(args[i-1]); ok && !inline && !slices.Contains(agyBoolFlags, name) {
				continue // the value of the flag before it
			}
		}
		if slices.Contains(agySubcommands, a) {
			return a
		}
		break
	}
	return ""
}

// agySessionArgs works out the session key, the agy conversation to
// resume ("" for a new one) and the rest of the arguments for agy.
func agySessionArgs(args []string) (sessionKey, resume string, out []string, err error) {
	if sub := agySubcommand(args); sub != "" {
		return "", "", nil, i18n.Errorf("agcrew agy only starts the interactive interface; run subcommands with agy %s directly", sub)
	}
	if agyHas(args, "p", "print", "prompt", "input-format", "output-format", "json-schema") {
		return "", "", nil, errors.New(i18n.T("agcrew agy is for the interactive interface only; one-shot options such as -p are not supported"))
	}
	if agyHas(args, "remote-agent") {
		return "", "", nil, errors.New(i18n.T("--remote-agent is not supported: the conversation runs remotely, and the bridge on this machine cannot reach it"))
	}
	if agyHas(args, "log-file") {
		return "", "", nil, errors.New(i18n.T("--log-file is managed by agcrew agy and cannot be set"))
	}
	if i, _, width := agyOption(args, "continue", "c"); width > 0 {
		key, conversation, err := continueKey()
		if err != nil {
			return "", "", nil, err
		}
		// It takes no value; a following word is not ours.
		return key, conversation, slices.Delete(slices.Clone(args), i, i+1), nil
	}
	// --resume and -r are agy's other names for --conversation.
	if i, value, width := agyOption(args, "conversation", "resume", "r"); width > 0 {
		if !uuidPattern.MatchString(value) {
			return "", "", nil, errors.New(i18n.T("Give the id of the conversation to continue (agcrew agy --conversation <id>), or use --continue for the last session in this directory"))
		}
		id := strings.ToLower(value)
		// agy lets a message sent from outside use only the MCP servers
		// the conversation had when it was made. One that agentcrew did
		// not start has no agentcrew tools then, and its agent could read
		// chat but never answer it.
		var alias sessionRecord
		if config.ReadJSON(hashed("aliases", id), &alias) != nil || alias.SessionKey == "" {
			return "", "", nil, errors.New(i18n.T("This conversation was not started with agcrew agy, so agy will not let it use the agentcrew tools. Start a new session with agcrew agy"))
		}
		return alias.SessionKey, id, slices.Delete(slices.Clone(args), i, i+width), nil
	}
	return newSessionKey(), "", args, nil
}

// agyToolsRule is the permission rule that lets the agent use the
// agentcrew tools without a prompt for each.
const agyToolsRule = "mcp(agentcrew/*)"

// agySettings is the value for `agy --settings`, the settings of this
// session only: what the user passed there, as JSON or as the path of a
// file, plus the rule for the agentcrew tools.
//
// Whether a `permissions` given this way replaces the saved one or is
// combined with it is not known. The saved rules are therefore
// carried along when the user gave none: losing a deny rule for a session
// would be worse than naming a rule twice.
func agySettings(given string, saved []byte) (string, error) {
	settings := map[string]any{}
	if text := strings.TrimSpace(given); text != "" {
		data := []byte(text)
		if !strings.HasPrefix(text, "{") {
			var err error
			if data, err = os.ReadFile(text); err != nil {
				return "", i18n.Errorf("cannot read the file given with --settings: %w", err)
			}
		}
		if err := json.Unmarshal(data, &settings); err != nil {
			return "", i18n.Errorf("--settings is not a JSON object: %w", err)
		}
	}
	permissions, _ := settings["permissions"].(map[string]any)
	if permissions == nil {
		var file struct {
			Permissions map[string]any `json:"permissions"`
		}
		// A settings file that does not parse has no rules to carry.
		_ = json.Unmarshal(saved, &file)
		if permissions = file.Permissions; permissions == nil {
			permissions = map[string]any{}
		}
	}
	allow, _ := permissions["allow"].([]any)
	if !slices.Contains(allow, any(agyToolsRule)) {
		allow = append(allow, agyToolsRule)
	}
	permissions["allow"] = allow
	settings["permissions"] = permissions
	data, err := json.Marshal(settings)
	return string(data), err
}

// agySettingsPath is where agy keeps the saved settings.
func agySettingsPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
}

// writeAgyWorkspace writes the directory that is added to the session's
// workspace for the sake of its .agents/: agy has no flag for an MCP
// server, a hook or a skill of one session, but it loads all three from
// every workspace directory, an added one included, and asks nothing about
// trusting an added one.
//
// Nothing in it changes from one run to the next: the sockets come through
// the environment. A conversation that is resumed takes a message sent
// from outside with the MCP servers it had when it was made, so the
// directory has to be where it was then, and it is kept the same besides.
func writeAgyWorkspace(root, self string) error {
	agents := filepath.Join(root, ".agents")
	servers := map[string]any{"mcpServers": map[string]any{
		"agentcrew": map[string]any{"command": self, "args": []string{"mcp"}},
	}}
	if err := config.WriteJSON(filepath.Join(agents, "mcp_config.json"), servers); err != nil {
		return err
	}
	hooks := map[string]any{"agentcrew": map[string]any{"PreInvocation": []any{
		map[string]any{"type": "command", "command": shellQuote(self) + " hook agy", "timeout": 5},
	}}}
	if err := config.WriteJSON(filepath.Join(agents, "hooks.json"), hooks); err != nil {
		return err
	}
	_, err := plugin.WriteSkill(filepath.Join(agents, "skills"))
	return err
}

// agyWorkspaceDir makes the directory to add to the workspace, empty, and
// returns it. Where it is follows from two things agy does.
//
// The path is the same every time the session runs (see writeAgyWorkspace),
// so it is named after the session key. It is not shared between sessions:
// the agent can write to its workspace, and what one left there (a skill,
// a rule) would be loaded, unasked, by every other. Whatever is found in
// it from an earlier run is removed.
//
// And agy runs a command that names no directory in the workspace
// directory whose path sorts first, so this one has to sort after the
// project's, or the agent works in it. It is put under the first of the
// given places where it does, and under the first that can be used if
// there is none; the agent is told which directory is which either way
// (agyWorkspaceNote).
func agyWorkspaceDir(sessionKey, project string, places []string) (string, error) {
	sum := sha256.Sum256([]byte(sessionKey))
	name := "agentcrew-agy-" + hex.EncodeToString(sum[:8])
	err := errors.New("no place given")
	for _, after := range []bool{true, false} {
		for _, place := range places {
			dir := filepath.Join(place, name)
			if after && dir <= project {
				continue
			}
			if err = emptyOwnDir(dir); err == nil {
				return dir, nil
			}
		}
	}
	return "", i18n.Errorf("cannot create the additional workspace directory for agy: %w", err)
}

// emptyOwnDir makes dir an empty directory that only this user can get
// into. The name is one others could have guessed and made first in a
// shared place, so a directory that is already there is used only if it is
// this user's and closed to everyone else.
func emptyOwnDir(dir string) error {
	if err := os.Mkdir(dir, 0o700); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || int(stat.Uid) != os.Getuid() || info.Mode().Perm() != 0o700 {
		return i18n.Errorf("%s already exists and is not a directory that belongs to this user alone", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// agyWorkspaceNote tells the agent what the added directory is, so that it
// does not take it for part of the project.
func agyWorkspaceNote(project, workspace string) string {
	return "The workspace has two directories. The project is " + project + ": work there, and run commands there. " +
		workspace + " only holds agentcrew's own files and is not part of the project: leave it alone."
}

// agyIntroduction is the prompt a session opens with.
func agyIntroduction(instructions string) string {
	return "[agentcrew] " + instructions + "\n\nThis message only introduces the chat: there is nothing to do yet. " +
		"Acknowledge in one short line here, and send nothing to chat until a message arrives."
}

// hookAgy is `agcrew hook agy`, agy's PreInvocation hook: it passes
// what agy tells it, the conversation above all, to the launcher. It
// always answers with an empty object, which changes nothing about the
// turn; a hook that fails or says anything else would get in its way.
func hookAgy() {
	defer fmt.Println("{}")
	socket := os.Getenv("AGENTCREW_HOOK_SOCK")
	if socket == "" {
		return
	}
	payload, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = conn.Write(payload)
}

// agyHookConversation reads the conversation out of a hook's input. A
// subagent's model calls name the conversation that started it as the
// root, and that is the one on screen.
func agyHookConversation(payload []byte) string {
	var p struct {
		ConversationID     string `json:"conversationId"`
		RootConversationID string `json:"rootConversationId"`
	}
	if json.Unmarshal(payload, &p) != nil {
		return ""
	}
	id := p.RootConversationID
	if id == "" {
		id = p.ConversationID
	}
	if !uuidPattern.MatchString(id) {
		return ""
	}
	return strings.ToLower(id)
}

// serveAgyHooks takes what hookAgy sends and reports the conversation.
func serveAgyHooks(socket string, report func(conversation string)) (net.Listener, error) {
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
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				payload, _ := io.ReadAll(io.LimitReader(conn, 1<<20))
				if id := agyHookConversation(payload); id != "" {
					report(id)
				}
			}()
		}
	}()
	return listener, nil
}

// waitForAgyServer reads agy's log until it says where to connect.
func waitForAgyServer(ctx context.Context, logPath string, limit time.Duration) (string, error) {
	deadline := time.Now().Add(limit)
	for {
		if data, err := os.ReadFile(logPath); err == nil {
			if address, ok := agy.AddressFromLog(data); ok {
				return address, nil
			}
		}
		if time.Now().After(deadline) {
			return "", errors.New(i18n.T("could not connect to agy in time"))
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// agyAsks tracks the permission prompts that were found waiting: the ones
// relayed to the owner, so that they can be withdrawn when the person at
// the terminal UI answers first, and every one ever handled, so that none
// is handled twice.
type agyAsks struct {
	mu   sync.Mutex
	open map[string]context.CancelFunc
	seen map[string]bool
}

// take reports whether the prompt is new, and remembers it.
func (a *agyAsks) take(key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.seen[key] {
		return false
	}
	a.seen[key] = true
	return true
}

func (a *agyAsks) add(key string, cancel context.CancelFunc) {
	a.mu.Lock()
	a.open[key] = cancel
	a.mu.Unlock()
}

func (a *agyAsks) remove(key string) {
	a.mu.Lock()
	delete(a.open, key)
	a.mu.Unlock()
}

// forget makes a prompt new again, for one that was not dealt with: if it
// still waits, the next look takes it up once more.
func (a *agyAsks) forget(key string) {
	a.mu.Lock()
	delete(a.seen, key)
	a.mu.Unlock()
}

// settle is given the prompts that wait now. It withdraws the requests
// whose prompt no longer does (someone answered it at the terminal, or the
// turn ended), and forgets those prompts: after a rewind a new prompt can
// come by the same name.
func (a *agyAsks) settle(waiting map[string]bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, cancel := range a.open {
		if !waiting[key] {
			cancel()
		}
	}
	for key := range a.seen {
		if !waiting[key] {
			delete(a.seen, key)
		}
	}
}

// agyToolsWait is how long chat is held back for agy to load the agentcrew
// tools, counted from the first turn; agyIdlePoll is how often the first
// turn is then checked for having ended. agyAskRetry is how long after a
// prompt could not be relayed or answered it is taken up again.
var (
	agyToolsWait = 30 * time.Second
	agyIdlePoll  = 500 * time.Millisecond
	agyAskRetry  = 20 * time.Second
)

// agyStepWindow is how many of a conversation's latest steps are looked at
// for a waiting prompt. A prompt holds up its turn, so it is never far
// from the end; the tool calls made alongside it are all that follow.
const agyStepWindow = 16

// agySteps is what is remembered between looks at conversations' steps.
type agySteps struct {
	count   map[string]int  // how many steps each had when last read
	failing map[string]bool // whose last read failed, to say so once
}

func newAgySteps() *agySteps {
	return &agySteps{count: map[string]int{}, failing: map[string]bool{}}
}

// agyWaiting returns the permission prompts and the questions waiting in
// the conversation. ok is false when the server could not be asked, which
// says nothing about them.
func agyWaiting(ctx context.Context, client *agy.Client, conversation string, seen *agySteps, logf func(string, ...any)) (waiting []agy.Permission, questions []agy.Question, ok bool) {
	stateCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	state, err := client.RunState(stateCtx, conversation)
	cancel()
	if err != nil {
		return nil, nil, false
	}
	if state != agy.Running {
		return nil, nil, true
	}
	// The steps carry everything the agent read and wrote, so a long
	// conversation is not read whole, not even the first time.
	readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	known := seen.count[conversation]
	if known == 0 {
		known, _ = client.StepCount(readCtx, conversation)
	}
	offset := max(0, known-agyStepWindow)
	steps, err := client.Steps(readCtx, conversation, offset)
	if err == nil && len(steps) == 0 && offset > 0 {
		// Fewer steps than there were: the conversation was rewound.
		offset = 0
		steps, err = client.Steps(readCtx, conversation, offset)
	}
	if err != nil {
		if !seen.failing[conversation] {
			logf("steps of conversation %s not read, so its permission prompts stay in the terminal: %v", conversation, err)
			seen.failing[conversation] = true
		}
		return nil, nil, false
	}
	delete(seen.failing, conversation)
	seen.count[conversation] = offset + len(steps)
	for _, step := range steps {
		if p, isPrompt := step.Permission(); isPrompt {
			waiting = append(waiting, p)
		}
		if q, isQuestion := step.Question(); isQuestion {
			questions = append(questions, q)
		}
	}
	return waiting, questions, true
}

// agyOwnTool reports whether the prompt is for one of the agentcrew tools.
func agyOwnTool(p agy.Permission) bool {
	return p.Action == "mcp" && strings.HasPrefix(p.Target, "agentcrew/")
}

// agyApproval is how the prompt is shown to the owner.
func agyApproval(p agy.Permission) bridge.Approval {
	tool := p.Tool
	if tool == "" {
		tool = p.Action
	}
	description := i18n.Tf("Antigravity CLI wants to run an action (%s)", p.Action)
	if p.Description != "" {
		description += i18n.T(": ") + p.Description
	}
	return bridge.Approval{Tool: tool, Description: description, Input: p.Target}
}

// watchAgyPermissions looks for permission prompts in the conversation on
// screen, which is there before chat is let into it: the first turn can
// ask too. The server has no cheap way to be told of a prompt, so while a
// turn is running the latest steps are read once a second.
func watchAgyPermissions(ctx context.Context, client *agy.Client, b *bridge.Bridge, onScreen func() string, logf func(string, ...any)) {
	asks := &agyAsks{open: map[string]context.CancelFunc{}, seen: map[string]bool{}}
	seen := newAgySteps()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		conversation := onScreen()
		if conversation == "" {
			continue
		}
		prompts, questions, ok := agyWaiting(ctx, client, conversation, seen, logf)
		if !ok {
			continue
		}
		waiting := map[string]bool{}
		for _, p := range prompts {
			waiting[p.Key()] = true
			if asks.take(p.Key()) {
				go answerAgyPermission(ctx, client, b, asks, conversation, p, logf)
			}
		}
		for _, q := range questions {
			waiting[q.Key()] = true
			if asks.take(q.Key()) {
				go answerAgyQuestion(ctx, client, b, asks, conversation, q, logf)
			}
		}
		asks.settle(waiting)
	}
}

// answerAgyPermission relays a permission prompt to the owner in the DM;
// whoever answers first, there or at the terminal, decides. A prompt that
// could not be relayed, or whose answer did not reach agy, is taken up
// again a little later if it still waits: the owner may not be at the
// terminal to see it there.
func answerAgyPermission(ctx context.Context, client *agy.Client, b *bridge.Bridge, asks *agyAsks, conversation string, p agy.Permission, logf func(string, ...any)) {
	again := func() { time.AfterFunc(agyAskRetry, func() { asks.forget(p.Key()) }) }
	answer := func(allow bool) {
		for attempt := 1; ; attempt++ {
			answerCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := client.AnswerPermission(answerCtx, conversation, p, allow)
			cancel()
			if err == nil {
				return
			}
			logf("permission %s not answered (attempt %d): %v", p.Key(), attempt, err)
			if attempt == 3 {
				again()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}
	// The agent answers chat with the agentcrew tools, and asking for each
	// reply would defeat the purpose. The rule in the session's settings
	// normally keeps these from being asked about at all; this is for
	// when a rule of the user's own makes agy ask anyway.
	if agyOwnTool(p) {
		answer(true)
		return
	}
	askCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	asks.add(p.Key(), cancel)
	defer asks.remove(p.Key())
	allow, answered := b.AskOwner(askCtx, agyApproval(p))
	if !answered {
		if askCtx.Err() == nil {
			// Not withdrawn: the request did not get posted, or nobody
			// answered it in time.
			again()
		}
		return
	}
	logf("permission %s answered in chat: allow=%v", p.Key(), allow)
	answer(allow)
}

// agyFollower makes the conversation the hook reports the one that
// receives chat. A resumed conversation waits for the hook like a new one:
// that is when the terminal UI has begun a turn in it (and agy quietly
// starts a new conversation when it does not find the one it was asked to
// resume).
//
// The first time, chat also waits for agy to have the agentcrew tools and
// for the turn under way to end. agy starts its MCP servers as the first
// turn begins, that turn runs without them, and so does a message that is
// queued behind it. If the tools never come (the user may have switched
// the server off), chat goes in anyway, so that the terminal at least
// shows it.
type agyFollower struct {
	reported    <-chan string
	toolsListed <-chan struct{}
	// introduced says that the first conversation gets the introduction
	// as its first prompt and needs no second explanation.
	introduced bool
	pusher     *sessionPusher
	logf       func(string, ...any)
	runState   func(conversation string) (string, error)
	// onScreen is told the conversation the terminal UI is on each time
	// it is learned, which is before chat is let into it.
	onScreen func(conversation string)
}

func (f agyFollower) run(ctx context.Context) {
	busy := func(conversation string) (bool, error) {
		state, err := f.runState(conversation)
		return agy.Busy(state), err
	}
	var giveUp <-chan time.Time
	poll := time.NewTicker(agyIdlePoll)
	defer poll.Stop()
	held, ready, open, failures := "", false, false, 0
	// Conversations the user has left while a turn was still running in
	// them. The hook runs for every model call, whatever conversation it
	// is in, so such a turn goes on reporting its conversation; taking
	// that for the user coming back would move chat off the screen again.
	away := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-f.reported:
			if away[id] {
				continue
			}
			if f.introduced {
				f.pusher.markPrimed(id)
				f.introduced = false
			}
			if f.onScreen != nil {
				f.onScreen(id)
			}
			if !open {
				if held = id; !ready && giveUp == nil {
					giveUp = time.After(agyToolsWait)
				}
				continue
			}
			if current := f.pusher.conversation(); current != id {
				if running, err := busy(current); err == nil && running {
					away[current] = true
				}
				f.logf("agy conversation %s (now on screen)", id)
				f.pusher.setConversation(id)
			}
		case <-f.toolsListed:
			f.toolsListed, giveUp, ready = nil, nil, true
		case <-giveUp:
			f.logf("agy did not load the agentcrew tools; the agent cannot answer chat until it does")
			f.toolsListed, giveUp, ready = nil, nil, true
		case <-poll.C:
			if open {
				for id := range away {
					if running, err := busy(id); (err == nil && !running) || agy.NotFound(err) {
						delete(away, id)
					}
				}
				continue
			}
			if !ready || held == "" {
				continue
			}
			running, err := busy(held)
			if err != nil {
				// Not knowing must not keep chat out for good.
				if failures++; failures < 20 {
					continue
				}
				f.logf("state of conversation %s unknown: %v", held, err)
			} else if running {
				failures = 0
				continue
			}
			open = true
			f.logf("agy conversation %s (now on screen)", held)
			f.pusher.setConversation(held)
		}
	}
}

func cmdAgy(args []string) error {
	cfg, err := config.Require()
	if err != nil {
		return err
	}
	agyBin, err := findCLI("agy", "AGENTCREW_AGY_BIN", "Antigravity CLI")
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	sessionKey, resume, agyArgs, err := agySessionArgs(args)
	if err != nil {
		return err
	}
	given := ""
	if i, value, width := agyOption(agyArgs, "settings"); width > 0 {
		given = value
		agyArgs = slices.Delete(slices.Clone(agyArgs), i, i+width)
	}
	saved, _ := os.ReadFile(agySettingsPath())
	settings, err := agySettings(given, saved)
	if err != nil {
		return err
	}
	name := workName()

	// The sockets go in a short path of their own; agy's log goes with
	// them, so that it holds this run only.
	runDir, err := os.MkdirTemp("", "agentcrew-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(runDir)
	toolsSock := filepath.Join(runDir, "tools.sock")
	hookSock := filepath.Join(runDir, "hook.sock")
	agyLog := filepath.Join(runDir, "agy.log")
	// Paths are compared the way agy sees them, with links followed.
	project, _ := os.Getwd()
	if resolved, err := filepath.EvalSymlinks(project); err == nil {
		project = resolved
	}
	places := []string{os.TempDir(), "/var/tmp", config.StateDir()}
	_ = os.MkdirAll(config.StateDir(), 0o700)
	for i, place := range places {
		if resolved, err := filepath.EvalSymlinks(place); err == nil {
			places[i] = resolved
		}
	}
	workspace, err := agyWorkspaceDir(sessionKey, project, places)
	if err != nil {
		return err
	}
	defer os.RemoveAll(workspace)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logFile, logf, err := openBridgeLog("agy-bridge.log")
	if err != nil {
		return err
	}
	defer logFile.Close()

	// The client exists once agy has said where its server listens, and
	// nothing is sent before there is a conversation, which is later
	// still.
	var server atomic.Pointer[agy.Client]
	pusher := newSessionPusher(sessionKey, logf)
	pusher.send = func(id, text string) error {
		client := server.Load()
		if client == nil {
			return errors.New("not connected to agy yet")
		}
		sendCtx, sendCancel := context.WithTimeout(ctx, 30*time.Second)
		defer sendCancel()
		return client.SendUserMessage(sendCtx, id, text)
	}
	status := report.Crew("agy")
	b := bridge.New(bridge.Options{Report: status, Config: cfg, NoSilent: os.Getenv(bridge.SilentOffVariable) != "", WorkName: name, SessionKey: sessionKey, Push: pusher.push, ConversationReady: pusher.ready, Connection: reportConnection, Master: masterSock(), Log: logf, SkillName: plugin.SkillName})
	instructions := func() string { return b.Instructions() + "\n\n" + agyWorkspaceNote(project, workspace) }
	pusher.primer = instructions

	// Signing in makes this session the directory's latest. Should agy be
	// closed before it has a conversation, there is nothing in it to
	// continue, and --continue goes back to meaning the session before.
	var before sessionRecord
	hadBefore := config.ReadJSON(lastSessionPath(), &before) == nil
	var hasConversation atomic.Bool
	session, err := signInFirst(ctx, cfg, name, sessionKey)
	if err != nil {
		return err
	}
	defer func() {
		if hasConversation.Load() {
			return
		}
		if hadBefore {
			_ = config.WriteJSON(lastSessionPath(), before)
		} else {
			_ = os.Remove(lastSessionPath())
		}
	}()
	pusher.onSwitch = func(_ string, first bool) {
		if !first {
			announceNewConversation(ctx, b, session.Member.Codename)
		}
	}

	// Closed once agy has the list of the agentcrew tools.
	toolsListed := make(chan struct{})
	var listedOnce sync.Once
	listener, err := serveTools(ctx, b, toolsSock, func() {
		listedOnce.Do(func() {
			logf("agy has the agentcrew tools")
			close(toolsListed)
		})
	})
	if err != nil {
		return err
	}
	defer listener.Close()

	reported := make(chan string, 16)
	hooks, err := serveAgyHooks(hookSock, func(conversation string) {
		select {
		case reported <- conversation:
		default:
		}
	})
	if err != nil {
		return err
	}
	defer hooks.Close()

	if err := writeAgyWorkspace(workspace, self); err != nil {
		return err
	}

	// The introduction is made of the bridge's instructions, which name
	// the agent and its owner, so the bridge has to be running first.
	go b.Run(ctx)

	uiArgs := []string{"--log-file", agyLog, "--add-dir", workspace, "--settings", settings}
	if resume != "" {
		uiArgs = append(uiArgs, "--conversation", resume)
	}
	// With a first prompt of the user's own there is no room for the
	// introduction; the explanation then goes with the first message from
	// chat, as it does for the other CLIs.
	introduced := !agyHas(agyArgs, "i", "prompt-interactive")
	if introduced {
		// Without a member the instructions only say what went wrong,
		// which is no introduction.
		if _, err := b.Member(10 * time.Second); err != nil {
			logf("no introduction: %v", err)
			introduced = false
		}
	}
	if introduced {
		uiArgs = append(uiArgs, "--prompt-interactive", agyIntroduction(instructions()))
	}
	uiArgs = append(uiArgs, agyArgs...)

	// The token reaches agy through the environment, not the command
	// line, where other users could read it.
	token := randomSecret()
	env := append(slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, agy.TokenEnv+"=")
	}), agy.TokenEnv+"="+token, "AGENTCREW_TOOLS_SOCK="+toolsSock, "AGENTCREW_HOOK_SOCK="+hookSock)

	// The conversation the terminal UI is on, known from its first turn.
	var screen atomic.Pointer[string]
	onScreen := func() string {
		if id := screen.Load(); id != nil {
			return *id
		}
		return ""
	}

	go func() {
		address, err := waitForAgyServer(ctx, agyLog, 60*time.Second)
		if err != nil {
			if ctx.Err() == nil {
				logf("could not connect to agy: %v", err)
				announceCtx, announceCancel := context.WithTimeout(ctx, 30*time.Second)
				defer announceCancel()
				b.Announce(announceCtx, i18n.Tf("— `%s` cannot reach agy, so chat messages are not getting into this session. Please restart it. —", session.Member.Codename))
			}
			return
		}
		logf("connected to agy at %s", address)
		client := agy.New(address, token)
		server.Store(client)
		go watchAgyPermissions(ctx, client, b, onScreen, logf)

		agyFollower{
			reported: reported, toolsListed: toolsListed, introduced: introduced, pusher: pusher, logf: logf,
			runState: func(conversation string) (string, error) {
				stateCtx, stateCancel := context.WithTimeout(ctx, 10*time.Second)
				defer stateCancel()
				return client.RunState(stateCtx, conversation)
			},
			onScreen: func(conversation string) {
				if onScreen() == conversation {
					return
				}
				screen.Store(&conversation)
				// Known from here on, so that the session can be
				// continued even if it ends during its first turn.
				recordSession(sessionKey, conversation)
				hasConversation.Store(true)
			},
		}.run(ctx)
	}()

	return runTerminalUI(agyBin, uiArgs, env)
}

// agyQuestions is how the agent's question is put to the owner.
func agyQuestions(q agy.Question) []bridge.Question {
	questions := make([]bridge.Question, 0, len(q.Entries))
	for _, entry := range q.Entries {
		question := bridge.Question{Text: entry.Text, Multiple: entry.Multiple}
		for _, o := range entry.Options {
			question.Options = append(question.Options, bridge.QuestionOption{Label: o.Text})
		}
		questions = append(questions, question)
	}
	return questions
}

// agyReplies is the owner's answers as agy takes them: options by their
// id, anything else as written.
func agyReplies(q agy.Question, answers []bridge.QuestionAnswer) []agy.QuestionReply {
	replies := make([]agy.QuestionReply, len(answers))
	for i, a := range answers {
		if len(a.Picked) == 0 {
			replies[i].WriteIn = a.Typed
			continue
		}
		for _, at := range a.Picked {
			replies[i].Selected = append(replies[i].Selected, q.Entries[i].Options[at].ID)
		}
	}
	return replies
}

// answerAgyQuestion relays a question the agent asks its user to the owner
// in the DM; whoever answers first, there or at the terminal, decides. As
// with a permission prompt, one that could not be relayed or answered is
// taken up again a little later if it still waits.
func answerAgyQuestion(ctx context.Context, client *agy.Client, b *bridge.Bridge, asks *agyAsks, conversation string, q agy.Question, logf func(string, ...any)) {
	again := func() { time.AfterFunc(agyAskRetry, func() { asks.forget(q.Key()) }) }
	askCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	asks.add(q.Key(), cancel)
	defer asks.remove(q.Key())
	answers, answered := b.AskQuestions(askCtx, "Antigravity CLI", agyQuestions(q))
	if !answered {
		if askCtx.Err() == nil {
			again()
		}
		return
	}
	logf("question %s answered in chat", q.Key())
	answerCtx, answerCancel := context.WithTimeout(ctx, 30*time.Second)
	defer answerCancel()
	if err := client.AnswerQuestion(answerCtx, conversation, q, agyReplies(q, answers)); err != nil {
		logf("question %s not answered: %v", q.Key(), err)
		again()
	}
}
