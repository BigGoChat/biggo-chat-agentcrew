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
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/bridge"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/codex"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/plugin"
)

// How Codex is put online. Codex has no channels; what it has is the
// app-server its own terminal UI talks to, which accepts more than one
// client. So this process:
//
//  1. starts a private `codex app-server` on a Unix socket, configured with
//     the agentcrew tools as an MCP server;
//  2. runs the bridge itself, and connects to that app-server as a second
//     client to start a turn whenever a chat message arrives;
//  3. runs the Codex terminal UI attached to the same app-server, in the
//     foreground, and cleans up when it exits.
//
// Codex starts one MCP server process per thread and keeps the old ones
// alive, so those processes must not each be a bridge: they are thin pipes
// (`agcrew mcp` with AGENTCREW_TOOLS_SOCK set) to the one bridge here.

// codexSessionArgs works out the session key and the arguments for the
// Codex terminal UI.
func codexSessionArgs(args []string) (sessionKey string, out []string, err error) {
	// Only the long form: -c is Codex's own flag for config overrides.
	if i := slices.IndexFunc(args, func(a string) bool { return a == "--continue" }); i >= 0 {
		key, thread, err := continueKey()
		if err != nil {
			return "", nil, err
		}
		out = append(slices.Clone(args[:i]), "resume", thread)
		return key, append(out, args[i+1:]...), nil
	}
	if i := slices.Index(args, "resume"); i >= 0 && i+1 < len(args) && uuidPattern.MatchString(args[i+1]) {
		return keyForConversation(strings.ToLower(args[i+1])), args, nil
	}
	if slices.Contains(args, "resume") || slices.Contains(args, "fork") {
		return "", nil, errors.New(i18n.T("Give the id of the session to continue (agcrew codex resume <id>), or use --continue for the last session in this directory"))
	}
	return newUUID(), args, nil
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
	sessionKey, codexArgs, err := codexSessionArgs(args)
	if err != nil {
		return err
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

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logFile, logf, err := openBridgeLog("codex-bridge.log")
	if err != nil {
		return err
	}
	defer logFile.Close()

	pusher := newSessionPusher(sessionKey, logf)
	b := bridge.New(bridge.Options{Config: cfg, NoSilent: os.Getenv(bridge.SilentOffVariable) != "", WorkName: name, SessionKey: sessionKey, Push: pusher.push, Log: logf, SkillName: plugin.SkillName})
	pusher.primer = b.Instructions

	session, err := signInFirst(ctx, cfg, name, sessionKey)
	if err != nil {
		return err
	}

	listener, err := serveTools(ctx, b, toolsSock, nil)
	if err != nil {
		return err
	}
	defer listener.Close()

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

	var client *codex.Client
	dialed := make(chan struct{})
	// retrySubscribe cuts the wait short once this client has started a
	// turn, which is when a new thread can first be subscribed to.
	retrySubscribe := make(chan struct{}, 1)
	pusher.onSwitch = func(id string, first bool) {
		// Runs on the client's read loop: nothing here may wait for it.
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
				err := client.Subscribe(subscribeCtx, id)
				subscribeCancel()
				if err == nil {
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
		if !first {
			go announceNewConversation(ctx, b, session.Member.Codename)
		}
	}
	asks := &codexAsks{open: map[string]context.CancelFunc{}, changes: map[string]string{}}
	client, err = codex.Dial(ctx, codexSock, func(method string, params json.RawMessage) {
		asks.notified(method, params)
		if method != "thread/started" {
			return
		}
		if id, main := codex.StartedThread(params); main {
			logf("codex thread %s", id)
			pusher.setConversation(id)
		}
	}, func(c *codex.Client, id json.RawMessage, method string, params json.RawMessage) {
		// Approvals reach every client, the terminal UI included, and the
		// first answer counts. They go to the owner in the DM as well.
		askCtx, askCancel := context.WithCancel(ctx)
		defer askCancel()
		key := string(id)
		if questions, ids, ok := codexQuestions(method, params); ok {
			// The model's own question to its user, which it asks in plan
			// mode. It reaches every client as well.
			asks.add(key, askCancel)
			defer asks.remove(key)
			answers, answered := b.AskQuestions(askCtx, "Codex", questions)
			if !answered {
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
		asks.add(key, askCancel)
		defer asks.remove(key)
		allow, answered := b.AskOwner(askCtx, approval)
		if !answered {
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
	pusher.send = func(thread, text string) error {
		sendCtx, sendCancel := context.WithTimeout(ctx, 30*time.Second)
		defer sendCancel()
		err := client.StartTurn(sendCtx, thread, text)
		select {
		case retrySubscribe <- struct{}{}:
		default:
		}
		return err
	}

	// thread/started covers a new conversation. A resumed one may already
	// be loaded without that notification, so look for it as well.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			if pusher.conversation() != "" {
				return
			}
			if threads, err := client.LoadedThreads(ctx); err == nil && len(threads) > 0 {
				logf("codex thread %s (already loaded)", threads[0])
				pusher.setConversation(threads[0])
			}
		}
	}()

	go b.Run(ctx)

	return runTerminalUI(codexBin, append([]string{"--remote", "unix://" + codexSock}, codexArgs...), os.Environ())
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
	mu      sync.Mutex
	open    map[string]context.CancelFunc // by request id
	changes map[string]string             // by item id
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
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(params, &p) == nil {
			a.mu.Lock()
			if cancel, ok := a.open[string(p.RequestID)]; ok {
				cancel()
			}
			a.mu.Unlock()
		}
	case "item/started":
		var p struct {
			Item struct {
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
