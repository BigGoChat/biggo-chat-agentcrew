package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/bridge"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/codex"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/detach"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/mcp"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/plugin"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/pty"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/report"
)

// How Codex is put online. Codex has no channels; what it has is the
// app-server its own terminal UI talks to, which accepts more than one
// client. So this process:
//
//  1. normally starts a private `codex app-server` on a Unix socket, with
//     the agentcrew tools as an MCP server;
//  2. runs the bridge itself, and connects to that app-server as a second
//     client to start a turn whenever a chat message arrives;
//  3. runs the Codex terminal UI attached to the same app-server, in the
//     foreground, and cleans up when it exits.
//
// Codex starts one MCP server process per thread and keeps the old ones
// alive, so those processes must not each be a bridge: they are thin pipes
// (`agcrew mcp` with AGENTCREW_TOOLS_SOCK set) to the one bridge here.

// A native Codex resume opens the thread without starting its bridge.
// Never suggest --continue here: a newer agent may share this directory.
func codexBridgeStatus(cfg config.Config) string {
	id := strings.ToLower(os.Getenv("CODEX_THREAD_ID"))
	if !uuidPattern.MatchString(id) || cfg.Token == "" {
		return ""
	}
	var alias, current sessionRecord
	if config.ReadJSON(hashed("aliases", id), &alias) != nil || alias.ClaudeSessionID != id || alias.SessionKey == "" {
		return ""
	}
	dir, err := os.Stat(alias.Directory)
	cwd, cwdErr := os.Stat(".")
	if err != nil || cwdErr != nil || !os.SameFile(dir, cwd) {
		return ""
	}
	key := alias.SessionKey
	if config.ReadJSON(hashed("keys", key), &current) != nil || current.ClaudeSessionID != id || current.SessionKey != key {
		return ""
	}
	if h, ok := heldByKey(visibleHeld(), key); ok && h.CLI == "codex" {
		if h.Online {
			return i18n.T("Codex chat bridge connected.")
		}
		return i18n.T("Codex chat bridge disconnected. The launcher is running.")
	}
	var r agentRecord
	if owner := cfg.KnownOwner(); owner != "" && config.ReadJSON(agentPath(cfg.ServerURL, owner, key), &r) == nil && r.alive() {
		return i18n.T("Codex launcher running directly. Chat connection status unavailable.")
	}
	// Older releases recorded no launcher PID. A local cursor can only
	// establish prior use on this server, not a live connection or identity.
	if _, err := os.Stat(hashed("sessions", cfg.ServerURL+"\n"+key)); err != nil {
		return ""
	}
	if codexWriterBusy(id) {
		return i18n.Tf("No chat bridge detected. Codex still has this thread open. Close it in all apps, then run agcrew codex resume %s in a terminal. It will wait for the thread to be released.", id)
	}
	return i18n.Tf("No chat bridge detected for this Codex thread. To reconnect, exit Codex and run agcrew codex resume %s", id)
}

// codexSessionArgs works out the session key and the arguments for the
// Codex terminal UI.
func codexSessionArgs(args []string) (sessionKey string, out []string, err error) {
	options := args
	if end := slices.Index(args, "--"); end >= 0 {
		options = args[:end]
	}
	// Only the long form: -c is Codex's own flag for config overrides.
	if i := slices.Index(options, "--continue"); i >= 0 {
		key, thread, err := continueKey()
		if err != nil {
			return "", nil, err
		}
		out = append(slices.Clone(args[:i]), "resume", thread)
		return key, append(out, args[i+1:]...), nil
	}
	if id := codexResumeID(options); id != "" {
		return keyForConversation(id), args, nil
	}
	if slices.Contains(options, "resume") || slices.Contains(options, "fork") {
		return "", nil, errors.New(i18n.T("Give the id of the session to continue (agcrew codex resume <id>), or use --continue for the last session in this directory"))
	}
	return newSessionKey(), args, nil
}

func codexResumeID(args []string) string {
	if end := slices.Index(args, "--"); end >= 0 {
		args = args[:end]
	}
	if i := slices.Index(args, "resume"); i >= 0 && i+1 < len(args) && uuidPattern.MatchString(args[i+1]) {
		return strings.ToLower(args[i+1])
	}
	return ""
}

// The remote UI only offers a directory filter in /resume when given
// an explicit working directory, even for a local app-server.
func codexUIArgs(socket, cwd string, args []string) []string {
	ui := []string{"--remote", "unix://" + socket}
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--cd" || strings.HasPrefix(arg, "--cd=") || strings.HasPrefix(arg, "-C") {
			return append(ui, args...)
		}
	}
	return append(append(ui, "-C", cwd), args...)
}

// tomlString quotes a value for a `-c key=value` override.
func tomlString(s string) string {
	quoted, _ := json.Marshal(s) // a JSON string is a valid TOML basic string
	return string(quoted)
}

func waitForSocket(ctx context.Context, path, what string, exited <-chan struct{}) error {
	for {
		if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
			conn.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return i18n.Errorf("%s did not start in time", what)
		case <-exited:
			return i18n.Errorf("%s exited right after starting", what)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func cmdCodex(args []string) error {
	cfg, err := config.Require()
	if err != nil {
		return err
	}
	codexBin, err := findCLI("codex", "AGENTCREW_CODEX_BIN", "Codex CLI")
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	uiArgs, permissions := codexPermissionArgs(args)
	sessionKey, codexArgs, err := codexSessionArgs(uiArgs)
	if err != nil {
		return err
	}
	cwd, err := workingDir()
	if err != nil {
		return err
	}
	target := codexResumeID(codexArgs)
	managed := sharedCodexSocket(codexBin, target)
	if id := target; id != "" && managed == "" {
		var wait time.Duration
		if !headlessWake && pty.IsTerminal(os.Stdin) {
			wait = 90 * time.Second
		}
		if err := waitForCodexWriter(id, wait, os.Stderr); err != nil {
			return err
		}
	}
	name := workName()

	// Sockets go in a short path of their own: a socket address has room
	// for about a hundred bytes.
	runDir, err := os.MkdirTemp("", "agentcrew-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(runDir)
	codexSock := filepath.Join(runDir, "codex.sock")
	toolsSock := filepath.Join(runDir, "tools.sock")

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGHUP, syscall.SIGTERM)
	defer cancel()

	logFile, logf, err := openBridgeLog("codex-bridge.log")
	if err != nil {
		return err
	}
	defer logFile.Close()

	var missing, fresh atomic.Bool
	pusher := newSessionPusher(sessionKey, logf)
	status := report.Crew("codex")
	connection := func(online bool) {
		if terminalSock != "" {
			_ = detach.ReportConnection(terminalSock, online, fresh.Load())
		}
	}
	var shared *codex.Shared
	var guard func(*mcp.Server)
	push := pusher.push
	if managed != "" {
		codexSock = managed
		shared = &codex.Shared{Initial: target, Command: self, Socket: toolsSock}
		guard = shared.Protect
		// Do not acknowledge a post while a stale binding could lose it.
		var deliveryMu sync.Mutex
		primed := map[string]bool{}
		push = func(content string, meta map[string]string) error {
			deliveryMu.Lock()
			defer deliveryMu.Unlock()
			id := pusher.conversation()
			text := channelTag(content, meta)
			if !primed[id] {
				text = "[agentcrew] " + pusher.primer() + "\n\n" + text
			}
			if err := pusher.send(id, text); err != nil {
				return err
			}
			primed[id] = true
			return nil
		}
		fmt.Fprintln(os.Stderr, i18n.T("agcrew: using the shared Codex daemon. Only use this mode with trusted local clients."))
	}
	b := bridge.New(bridge.Options{Report: status, Config: cfg, NoSilent: os.Getenv(bridge.SilentOffVariable) != "", WorkName: name, SessionKey: sessionKey, Push: push, ConversationReady: pusher.ready, Connection: connection, Master: masterSock(), Log: logf, SkillName: plugin.SkillName, InlineSkill: shared != nil})
	pusher.primer = b.Instructions
	var codename string
	login := func() error {
		session, err := signInFirst(ctx, cfg, name, sessionKey)
		if err != nil {
			return err
		}
		codename = session.Member.Codename
		return nil
	}
	if shared == nil {
		if err := login(); err != nil {
			return err
		}
	} else {
		shared.Activate = func() error {
			if err := login(); err != nil {
				logf("shared Codex sign-in failed: %v", err)
				return err
			}
			go b.Run(ctx)
			return nil
		}
	}
	defer func() { logf("Codex launcher exited (thread %q)", pusher.conversation()) }()
	listener, err := serveGuardedTools(ctx, b, toolsSock, nil, guard)
	if err != nil {
		return err
	}
	defer listener.Close()

	if shared == nil {
		// The app-server, in its own process group so that Ctrl-C in the
		// terminal reaches the terminal UI and not it.
		override := func(key, value string) []string { return []string{"-c", "mcp_servers.agentcrew." + key + "=" + value} }
		serverArgs := []string{"app-server", "--listen", "unix://" + codexSock}
		serverArgs = append(serverArgs, override("command", tomlString(self))...)
		serverArgs = append(serverArgs, override("args", `["mcp"]`)...)
		serverArgs = append(serverArgs, override("env", "{AGENTCREW_TOOLS_SOCK="+tomlString(toolsSock)+"}")...)
		// The agent answers chat with these tools; asking the person at the
		// terminal to approve each reply would defeat the purpose.
		serverArgs = append(serverArgs, override("default_tools_approval_mode", `"approve"`)...)
		server := exec.CommandContext(ctx, codexBin, serverArgs...)
		server.Stdout, server.Stderr = logFile, logFile
		server.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := server.Start(); err != nil {
			return i18n.Errorf("cannot start codex app-server: %w", err)
		}
		serverExited := make(chan struct{})
		go func() {
			_ = server.Wait()
			close(serverExited)
		}()
		defer func() {
			cancel()
			select {
			case <-serverExited:
			case <-time.After(5 * time.Second):
			}
		}()

		startCtx, startCancel := context.WithTimeout(ctx, 30*time.Second)
		err = waitForSocket(startCtx, codexSock, "codex app-server", serverExited)
		startCancel()
		if err != nil {
			return i18n.Errorf("%w (log: %s)", err, logFile.Name())
		}
	}
	var client *codex.Client
	dialed := make(chan struct{})
	// retrySubscribe cuts the wait short once this client has started a
	// turn, which is when a new thread can first be subscribed to.
	retrySubscribe := make(chan struct{}, 1)
	pusher.selectReport = status.Select
	pusher.onSwitch = func(id string, _ bool) {
		// Do not delay the UI while the new thread becomes subscribable.
		go func() {
			select {
			case <-dialed:
			case <-ctx.Done():
				return
			}
			// The app-server sends a thread's approvals only to the
			// clients subscribed to it, which the terminal UI is and
			// this client, having only started turns on it, is not.
			// A new thread cannot be subscribed to until its first turn
			// has started, so keep trying while it is the current one.
			for attempt := 0; pusher.conversation() == id; attempt++ {
				subscribeCtx, subscribeCancel := context.WithTimeout(ctx, 30*time.Second)
				result, err := client.Subscribe(subscribeCtx, id)
				subscribeCancel()
				if err == nil {
					status.Codex("thread/resume", result)
					logf("subscribed to thread %s", id)
					return
				}
				if attempt == 0 {
					logf("not subscribed to thread %s yet: %v", id, err)
				}
				select {
				case <-ctx.Done():
					return
				case <-retrySubscribe:
				case <-time.After(2 * time.Second):
				}
			}
		}()
	}
	asks := &codexAsks{open: map[string]context.CancelFunc{}, changes: map[string]string{}}
	client, err = codex.Dial(ctx, codexSock, func(method string, params json.RawMessage) {
		// A shared daemon's account-wide events have no thread identity.
		if shared == nil || method != "account/rateLimits/updated" {
			status.Codex(method, params)
		}
		if method != "serverRequest/resolved" && method != "item/started" {
			return
		}
		var p struct{ ThreadID, TurnID string }
		if json.Unmarshal(params, &p) == nil && p.ThreadID != "" && p.ThreadID == pusher.conversation() && (shared == nil || method == "serverRequest/resolved" || shared.Allows(p.ThreadID, p.TurnID)) {
			asks.notified(method, params)
		}
	}, func(c *codex.Client, id json.RawMessage, method string, params json.RawMessage) {
		// Approvals reach every client, the terminal UI included, and the
		// first answer counts. They go to the owner in the DM as well.
		askCtx, askCancel := context.WithCancel(ctx)
		defer askCancel()
		var p struct{ ThreadID, TurnID string }
		if json.Unmarshal(params, &p) != nil || p.ThreadID == "" {
			return
		}
		valid := func() bool {
			return askCtx.Err() == nil && p.ThreadID == pusher.conversation() && (shared == nil || shared.Allows(p.ThreadID, p.TurnID))
		}
		if !valid() {
			return
		}
		key := string(id)
		asks.add(key, askCancel)
		defer asks.remove(key)
		if !valid() {
			return
		}
		if questions, ids, ok := codexQuestions(method, params); ok {
			// The model's own question to its user, which it asks in plan
			// mode. It reaches every client as well.
			answers, answered := b.AskQuestions(askCtx, "Codex", questions)
			if !answered || !valid() {
				return
			}
			logf("question %s answered in chat", key)
			if err := c.Respond(id, codexAnswers(ids, questions, answers)); err != nil {
				logf("question %s not answered: %v", key, err)
			}
			return
		}
		approval, ok := asks.approval(method, params)
		if !ok {
			return
		}
		allow, answered := b.AskOwner(askCtx, approval)
		if !answered || !valid() {
			return
		}
		decision := "decline"
		if allow {
			decision = "accept"
		}
		logf("approval %s answered in chat: %s", key, decision)
		if err := c.Respond(id, map[string]string{"decision": decision}); err != nil {
			logf("approval %s not answered: %v", key, err)
		}
	})
	if err != nil {
		return i18n.Errorf("cannot connect to codex app-server: %w", err)
	}
	defer client.Close()
	close(dialed)

	if shared != nil {
		shared.Client = client
		go func() {
			select {
			case <-client.Done():
				cancel()
			case <-ctx.Done():
			}
		}()
	} else {
		// The chat skill, for this app-server only. Without it the rules go
		// with the first message instead.
		skillCtx, skillCancel := context.WithTimeout(ctx, 30*time.Second)
		skillRoot, err := plugin.WriteSkill(filepath.Join(config.StateDir(), "skills"))
		if err == nil {
			err = client.SetSkillRoots(skillCtx, []string{skillRoot})
		}
		skillCancel()
		if err != nil {
			logf("chat skill not given to codex, sending its rules instead: %v", err)
			b.InlineSkill()
		}
	}
	pusher.send = func(thread, text string) error {
		sendCtx, sendCancel := context.WithTimeout(ctx, 30*time.Second)
		defer sendCancel()
		start := client.StartTurn
		if shared != nil {
			start = shared.StartTurn
		}
		err := start(sendCtx, thread, text)
		select {
		case retrySubscribe <- struct{}{}:
		default:
		}
		return err
	}

	uiSock := filepath.Join(runDir, "ui.sock")
	proxy, err := shared.ServeUI(ctx, uiSock, codexSock, permissions, func(id string) {
		previous := pusher.conversation()
		logf("selected codex thread %s", id)
		if previous != id {
			asks.reset(id)
		}
		pusher.setConversation(id)
		if previous != "" && previous != id {
			go announceNewConversation(ctx, b, codename)
		}
	}, func(id string) {
		// Only a headless wake of this exact thread can fall back. Later
		// /resume attempts in a running session are unrelated.
		if wakeTarget.OwnerID != "" && headlessWake && len(codexArgs) >= 2 && codexArgs[len(codexArgs)-2] == "resume" && codexArgs[len(codexArgs)-1] == id && pusher.conversation() == "" {
			missing.Store(true)
		}
	})
	if err != nil {
		return err
	}
	defer proxy.Close()
	if shared == nil {
		go b.Run(ctx)
	}

	run := func(args []string) error {
		return runTerminalUI(codexBin, codexUIArgs(uiSock, cwd, args), os.Environ())
	}
	err = run(codexArgs)
	if err != nil || ctx.Err() != nil || !missing.Load() || pusher.conversation() != "" {
		return err
	}
	// Keep the same holder and bridge. Stopping the session cannot
	// accidentally start another holder.
	fresh.Store(true)
	return run(codexArgs[:len(codexArgs)-2])
}

// pipeToTools is `agcrew mcp` when Codex starts it: a pipe between
// Codex and the bridge that the launcher runs.
func pipeToTools(socket string) error {
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return i18n.Errorf("cannot reach the agentcrew bridge (it is started by `agcrew codex`): %w", err)
	}
	defer conn.Close()
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		// Codex closed its end: this thread is done with us.
		conn.Close()
	}()
	_, err = io.Copy(os.Stdout, conn)
	return err
}

// codexAsks tracks the approvals relayed to the owner, so that they can be
// withdrawn when the terminal UI answers first, and remembers the file
// changes Codex announced so that an approval for them can show what they
// are.
type codexAsks struct {
	thread  string
	mu      sync.Mutex
	open    map[string]context.CancelFunc // by request id
	changes map[string]string             // by item id
}

func (a *codexAsks) reset(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, cancel := range a.open {
		cancel()
	}
	a.thread = id
	clear(a.open)
	clear(a.changes)
}

func (a *codexAsks) add(id string, cancel context.CancelFunc) {
	a.mu.Lock()
	a.open[id] = cancel
	a.mu.Unlock()
}

func (a *codexAsks) remove(id string) {
	a.mu.Lock()
	delete(a.open, id)
	a.mu.Unlock()
}

func (a *codexAsks) notified(method string, params json.RawMessage) {
	switch method {
	case "serverRequest/resolved":
		var p struct {
			ThreadID  string
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(params, &p) == nil {
			a.mu.Lock()
			if cancel, ok := a.open[string(p.RequestID)]; ok && (a.thread == "" || a.thread == p.ThreadID) {
				cancel()
			}
			a.mu.Unlock()
		}
	case "item/started":
		var p struct {
			ThreadID string
			Item     struct {
				ID      string `json:"id"`
				Type    string `json:"type"`
				Changes []struct {
					Path string `json:"path"`
					Diff string `json:"diff"`
				} `json:"changes"`
			} `json:"item"`
		}
		if json.Unmarshal(params, &p) != nil || p.Item.Type != "fileChange" {
			return
		}
		var sb strings.Builder
		for _, c := range p.Item.Changes {
			fmt.Fprintf(&sb, "%s\n%s\n", c.Path, c.Diff)
		}
		a.mu.Lock()
		if a.thread != "" && a.thread != p.ThreadID {
			a.mu.Unlock()
			return
		}
		if len(a.changes) > 100 {
			clear(a.changes)
		}
		a.changes[p.Item.ID] = sb.String()
		a.mu.Unlock()
	}
}

// codexQuestions reads the questions the model asks its user with
// request_user_input, and their ids in order. ok is false for any other
// request, and for one that asks for a secret: that is not relayed, and
// stays with the terminal UI (Article 3).
func codexQuestions(method string, params json.RawMessage) (questions []bridge.Question, ids []string, ok bool) {
	if method != "item/tool/requestUserInput" {
		return nil, nil, false
	}
	var p struct {
		Questions []struct {
			ID       string `json:"id"`
			Header   string `json:"header"`
			Question string `json:"question"`
			IsSecret bool   `json:"isSecret"`
			Options  []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(params, &p) != nil || len(p.Questions) == 0 {
		return nil, nil, false
	}
	for _, q := range p.Questions {
		if q.IsSecret || q.ID == "" {
			return nil, nil, false
		}
		question := bridge.Question{Header: q.Header, Text: q.Question}
		for _, o := range q.Options {
			question.Options = append(question.Options, bridge.QuestionOption{Label: o.Label, Description: o.Description})
		}
		questions, ids = append(questions, question), append(ids, q.ID)
	}
	return questions, ids, true
}

// codexAnswers is the response to request_user_input: the answers by the
// id of their question.
func codexAnswers(ids []string, questions []bridge.Question, answers []bridge.QuestionAnswer) map[string]any {
	byID := map[string]any{}
	for i, id := range ids {
		byID[id] = map[string]any{"answers": answers[i].Labels(questions[i])}
	}
	return map[string]any{"answers": byID}
}

// approval is how a request from Codex is shown to the owner; ok is false
// for requests that are not approvals of a command or a file change, which
// stay with the terminal UI.
func (a *codexAsks) approval(method string, params json.RawMessage) (bridge.Approval, bool) {
	var p struct {
		ItemID  string `json:"itemId"`
		Command string `json:"command"`
		Cwd     string `json:"cwd"`
		Reason  string `json:"reason"`
	}
	if json.Unmarshal(params, &p) != nil {
		return bridge.Approval{}, false
	}
	switch method {
	case "item/commandExecution/requestApproval":
		description := i18n.T("Codex wants to run a command")
		if p.Cwd != "" {
			description = i18n.Tf("Codex wants to run a command (in %s)", p.Cwd)
		}
		if p.Reason != "" {
			description += i18n.T(": ") + p.Reason
		}
		return bridge.Approval{Tool: i18n.T("Run a command"), Description: description, Input: p.Command}, true
	case "item/fileChange/requestApproval":
		a.mu.Lock()
		changes := a.changes[p.ItemID]
		a.mu.Unlock()
		if changes == "" {
			changes = i18n.T("(see the terminal for the content)")
		}
		description := i18n.T("Codex wants to change files")
		if p.Reason != "" {
			description += i18n.T(": ") + p.Reason
		}
		return bridge.Approval{Tool: i18n.T("Change files"), Description: description, Input: changes}, true
	}
	return bridge.Approval{}, false
}
