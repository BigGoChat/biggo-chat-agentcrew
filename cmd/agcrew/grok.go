package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/acp"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/bridge"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/report"
)

// How Grok Build is put online. Grok has no channels either, but its
// terminal UI can run on a shared "leader" process that several clients
// attach to, and every client speaks ACP to it. So this process:
//
//  1. starts a private leader (on a socket of its own) by connecting to it
//     with `grok agent --leader stdio`, an ACP client that runs here;
//  2. creates the conversation, or resumes the one asked for, with the
//     agentcrew tools as an MCP server;
//  3. runs the Grok terminal UI on the same leader, resuming that
//     conversation, and sends chat as prompts into whichever conversation
//     the UI is on;
//  4. stops the leader when the terminal UI exits: a leader started this
//     way keeps running after its last client leaves.
//
// The MCP server named on session/new or session/resume attaches to the
// conversation in the leader, so the terminal UI's conversation gets the
// tools although this client asked for them. The terminal UI drops them
// again when it opens a conversation, so they are checked for and put back.

// grokSessionArgs works out the session key, the Grok conversation to
// resume ("" for a new one) and the rest of the arguments for the
// terminal UI.
func grokSessionArgs(args []string) (sessionKey, resume string, out []string, err error) {
	if hasFlag(args, "-p", "--single", "--prompt-file", "--prompt-json") {
		return "", "", nil, errors.New(i18n.T("agcrew grok is for the interactive interface only; one-shot options such as -p are not supported"))
	}
	if hasFlag(args, "--fork-session", "-s", "--session-id") {
		return "", "", nil, errors.New(i18n.T("--fork-session and --session-id are not supported: start a new session with agcrew grok"))
	}
	if hasFlag(args, "--leader-socket", "--no-leader") {
		return "", "", nil, errors.New(i18n.T("agcrew grok manages the leader itself; --leader-socket and --no-leader cannot be given"))
	}
	if i, _, width := optionValue(args, "--continue", "-c"); width > 0 {
		key, conversation, err := continueKey()
		if err != nil {
			return "", "", nil, err
		}
		// -c takes no value; a following word is not ours.
		return key, conversation, slices.Delete(slices.Clone(args), i, i+1), nil
	}
	if i, value, width := optionValue(args, "--resume", "-r"); width > 0 {
		if !uuidPattern.MatchString(value) {
			return "", "", nil, errors.New(i18n.T("Give the id of the session to continue (agcrew grok --resume <id>), or use --continue for the last session in this directory"))
		}
		id := strings.ToLower(value)
		return keyForConversation(id), id, slices.Delete(slices.Clone(args), i, i+width), nil
	}
	return newSessionKey(), "", args, nil
}

// grokSession is the part of a leader's session listing the launcher
// reads.
type grokSession struct {
	SessionID string `json:"sessionId"`
	Activity  string `json:"activity"`
	Origin    struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	ParentSessionID string `json:"parentSessionId"`
}

// workingSessions reads `_x.ai/sessions/changed`: the conversations that
// just started a turn. The leader announces a conversation only once it
// has activity, which is also when a new one typed into the terminal UI
// (after /clear or /new) first exists.
func workingSessions(params json.RawMessage) []string {
	var p struct {
		Upserted []grokSession `json:"upserted"`
	}
	if json.Unmarshal(params, &p) != nil {
		return nil
	}
	var out []string
	for _, s := range p.Upserted {
		if s.SessionID == "" || s.Activity != "working" || s.ParentSessionID != "" {
			continue
		}
		if s.Origin.Kind != "" && s.Origin.Kind != "local" {
			continue
		}
		out = append(out, s.SessionID)
	}
	return out
}

// debugACP logs what the leader sends this client (AGENTCREW_DEBUG_ACP=1),
// leaving out the stream of text deltas.
var debugACP = os.Getenv("AGENTCREW_DEBUG_ACP") != ""

func logACP(logf func(string, ...any), method string, params json.RawMessage) {
	if strings.Contains(string(params), "_chunk") {
		return
	}
	text := string(params)
	if len(text) > 400 {
		text = text[:400] + "…"
	}
	logf("acp %s %s", method, text)
}

// grokPermission is a session/request_permission from the leader.
type grokPermission struct {
	SessionID string `json:"sessionId"`
	ToolCall  struct {
		ToolCallID string          `json:"toolCallId"`
		Title      string          `json:"title"`
		Kind       string          `json:"kind"`
		RawInput   json.RawMessage `json:"rawInput"`
	} `json:"toolCall"`
	Options []struct {
		OptionID string `json:"optionId"`
		Kind     string `json:"kind"`
	} `json:"options"`
}

// option is the id of the first option of this kind ("allow_once",
// "reject_once"), or "".
func (p grokPermission) option(kind string) string {
	for _, o := range p.Options {
		if o.Kind == kind {
			return o.OptionID
		}
	}
	return ""
}

// isAgentcrew reports whether the call is to one of the agentcrew tools:
// by the tool name in the input when there is one, else by the title.
func (p grokPermission) isAgentcrew() bool {
	var input struct {
		ToolName string `json:"tool_name"`
	}
	_ = json.Unmarshal(p.ToolCall.RawInput, &input)
	name := input.ToolName
	if name == "" {
		name = p.ToolCall.Title
	}
	return agentcrewToolPattern.MatchString(name)
}

// approval is how the request is shown to the owner.
func (p grokPermission) approval() bridge.Approval {
	var input struct {
		Command string `json:"command"`
	}
	text := string(p.ToolCall.RawInput)
	if json.Unmarshal(p.ToolCall.RawInput, &input) == nil && input.Command != "" {
		text = input.Command
	}
	return bridge.Approval{Tool: p.ToolCall.Title, Description: i18n.Tf("Grok wants to run an action (%s)", p.ToolCall.Kind), Input: text}
}

// agentcrewApproval reads a session/request_permission and, when the call
// is to one of the agentcrew tools, returns the option that allows it
// once. For anything else it returns "".
func agentcrewApproval(params json.RawMessage) string {
	var p grokPermission
	if json.Unmarshal(params, &p) != nil || !p.isAgentcrew() {
		return ""
	}
	return p.option("allow_once")
}

// grokAsks tracks the approvals relayed to the owner, so that they can be
// withdrawn when the person at the terminal UI answers first.
type grokAsks struct {
	mu   sync.Mutex
	open map[string]grokAsk // by tool call id
}

type grokAsk struct {
	session string
	cancel  context.CancelFunc
}

func (a *grokAsks) add(session, toolCall string, cancel context.CancelFunc) {
	a.mu.Lock()
	a.open[toolCall] = grokAsk{session, cancel}
	a.mu.Unlock()
}

func (a *grokAsks) remove(toolCall string) {
	a.mu.Lock()
	delete(a.open, toolCall)
	a.mu.Unlock()
}

// settled withdraws what the leader says is no longer waiting: a tool call
// that moved on (it ran, so someone allowed it, or it failed), or every
// call of a turn that ended.
func (a *grokAsks) settled(method string, params json.RawMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			SessionUpdate string `json:"sessionUpdate"`
			ToolCallID    string `json:"toolCallId"`
			Status        string `json:"status"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case method == "session/update" && p.Update.SessionUpdate == "tool_call_update" && p.Update.Status != "" && p.Update.Status != "pending":
		if ask, ok := a.open[p.Update.ToolCallID]; ok {
			ask.cancel()
		}
	case method == "_x.ai/session/prompt_complete":
		for _, ask := range a.open {
			if ask.session == p.SessionID {
				ask.cancel()
			}
		}
	}
}

// grokQuestions reads the questions the model asks its user with
// ask_user_question; ok is false for any other request.
func grokQuestions(method string, params json.RawMessage) (questions []bridge.Question, toolCall, session string, ok bool) {
	if method != "_x.ai/ask_user_question" {
		return nil, "", "", false
	}
	var p struct {
		SessionID  string `json:"sessionId"`
		ToolCallID string `json:"toolCallId"`
		Questions  []struct {
			Question    string `json:"question"`
			Header      string `json:"header"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(params, &p) != nil || len(p.Questions) == 0 || p.ToolCallID == "" {
		return nil, "", "", false
	}
	for _, q := range p.Questions {
		question := bridge.Question{Header: q.Header, Text: q.Question, Multiple: q.MultiSelect}
		for _, o := range q.Options {
			question.Options = append(question.Options, bridge.QuestionOption{Label: o.Label, Description: o.Description})
		}
		questions = append(questions, question)
	}
	return questions, p.ToolCallID, p.SessionID, true
}

// grokAnswers is the response to ask_user_question: the answers by the
// text of their question.
func grokAnswers(questions []bridge.Question, answers []bridge.QuestionAnswer) map[string]any {
	byQuestion := map[string][]string{}
	for i, q := range questions {
		byQuestion[q.Text] = answers[i].Labels(q)
	}
	return map[string]any{"outcome": "accepted", "answers": byQuestion}
}

var agentcrewToolPattern = regexp.MustCompile(`^agentcrew__[a-z_]+$`)

// stopLeader ends the leader that was started on runDir's socket. Its
// process id is in the lock file next to the socket; it is checked to be
// a Grok leader before it is signalled.
func stopLeader(runDir string, logf func(string, ...any)) {
	data, err := os.ReadFile(filepath.Join(runDir, "leader.lock"))
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		return
	}
	cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil || !strings.Contains(string(cmdline), "grok") || !strings.Contains(string(cmdline), "leader") {
		return
	}
	logf("stopping grok leader %d", pid)
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for i := 0; i < 50; i++ {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func cmdGrok(args []string) error {
	cfg, err := config.Require()
	if err != nil {
		return err
	}
	grokBin, err := findCLI("grok", "AGENTCREW_GROK_BIN", "Grok Build")
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	sessionKey, resume, grokArgs, err := grokSessionArgs(args)
	if err != nil {
		return err
	}
	name := workName()
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	// Sockets go in a short path of their own: a socket address has room
	// for about a hundred bytes.
	runDir, err := os.MkdirTemp("", "agentcrew-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(runDir)
	leaderSock := filepath.Join(runDir, "leader.sock")
	toolsSock := filepath.Join(runDir, "tools.sock")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logFile, logf, err := openBridgeLog("grok-bridge.log")
	if err != nil {
		return err
	}
	defer logFile.Close()

	pusher := newSessionPusher(sessionKey, logf)
	status := report.Crew("grok")
	b := bridge.New(bridge.Options{Report: status, Config: cfg, NoSilent: os.Getenv(bridge.SilentOffVariable) != "", WorkName: name, SessionKey: sessionKey, Push: pusher.push, ConversationReady: pusher.ready, Connection: reportConnection, Master: masterSock(), Log: logf, InlineSkill: true})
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

	tools := []acp.StdioServer{{
		Name:    "agentcrew",
		Command: self,
		Args:    []string{"mcp"},
		Env:     map[string]string{"AGENTCREW_TOOLS_SOCK": toolsSock},
	}}

	// The ACP client. Connecting is what starts the leader; it gets this
	// process's environment, as the terminal UI would have given it.
	agent := exec.Command(grokBin, "agent", "--leader", "--leader-socket", leaderSock, "stdio")
	agent.Stderr = logFile
	agent.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	asks := &grokAsks{open: map[string]grokAsk{}}
	switched := make(chan string, 16)
	startCtx, startCancel := context.WithTimeout(ctx, 60*time.Second)
	client, _, err := acp.Start(startCtx, agent, func(method string, params json.RawMessage) {
		if debugACP {
			logACP(logf, method, params)
		}
		asks.settled(method, params)
		if method == "_x.ai/session/prompt_complete" {
			var p struct{ SessionID string }
			if json.Unmarshal(params, &p) == nil && p.SessionID != "" {
				status.Turn(p.SessionID, false)
			}
		}
		if method != "_x.ai/sessions/changed" {
			return
		}
		for _, id := range workingSessions(params) {
			status.Select(id)
			status.Turn(id, true)
			select {
			case switched <- id:
			default:
			}
		}
	})
	startCancel()
	defer stopLeader(runDir, logf)
	if err != nil {
		return i18n.Errorf("cannot start the grok leader: %w (log: %s)", err, logFile.Name())
	}
	defer client.Close()
	client.OnRequest = func(method string, params json.RawMessage) (any, error) {
		if debugACP {
			logACP(logf, "request "+method, params)
		}
		// The leader asks every client to approve a tool call, the
		// terminal UI included, and the first answer counts.
		if questions, toolCall, session, ok := grokQuestions(method, params); ok {
			// The model's own question to its user. It reaches every
			// client as well, and the first answer counts.
			askCtx, askCancel := context.WithCancel(ctx)
			defer askCancel()
			asks.add(session, toolCall, askCancel)
			defer asks.remove(toolCall)
			answers, answered := b.AskQuestions(askCtx, "Grok", questions)
			if !answered {
				return nil, nil
			}
			logf("question %s answered in chat", toolCall)
			return grokAnswers(questions, answers), nil
		}
		var p grokPermission
		if method != "session/request_permission" || json.Unmarshal(params, &p) != nil {
			return nil, nil
		}
		selected := func(option string) any {
			return map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": option}}
		}
		// The agent answers chat with the agentcrew tools, and asking for
		// each reply would defeat the purpose. (The UI's --allow rules do
		// not reach a conversation on the leader.)
		if p.isAgentcrew() {
			if option := p.option("allow_once"); option != "" {
				return selected(option), nil
			}
			return nil, nil
		}
		// Anything else goes to the owner in the DM as well; whoever
		// answers first, there or at the terminal, decides.
		askCtx, askCancel := context.WithCancel(ctx)
		defer askCancel()
		asks.add(p.SessionID, p.ToolCall.ToolCallID, askCancel)
		defer asks.remove(p.ToolCall.ToolCallID)
		allow, answered := b.AskOwner(askCtx, p.approval())
		if !answered {
			return nil, nil
		}
		option := p.option("reject_once")
		if allow {
			option = p.option("allow_once")
		}
		if option == "" {
			return nil, nil
		}
		logf("approval for %s answered in chat: allow=%v", p.ToolCall.ToolCallID, allow)
		return selected(option), nil
	}

	// The conversation the terminal UI opens.
	setupCtx, setupCancel := context.WithTimeout(ctx, 60*time.Second)
	conversation := resume
	if conversation == "" {
		conversation, err = client.NewSession(setupCtx, cwd, tools)
	} else {
		err = client.ResumeSession(setupCtx, conversation, cwd, tools)
	}
	setupCancel()
	if err != nil {
		return i18n.Errorf("cannot create the grok conversation: %w (log: %s)", err, logFile.Name())
	}
	logf("grok conversation %s", conversation)

	// The terminal UI replaces a conversation's MCP servers with its own
	// when it opens one, and nothing tells the other clients. So the tools
	// are checked for and put back: often for a minute after the
	// conversation changes, then now and then.
	recheck := make(chan struct{}, 1)
	// ensureTools reports whether it had to put the tools back.
	ensureTools := func(id string) bool {
		checkCtx, checkCancel := context.WithTimeout(ctx, 60*time.Second)
		defer checkCancel()
		servers, err := client.GrokSessionServers(checkCtx, id)
		if err != nil {
			logf("cannot list the MCP servers of %s: %v", id, err)
			return false
		}
		if _, ok := servers["agentcrew"]; ok {
			return false
		}
		if err := client.ResumeSession(checkCtx, id, cwd, tools); err != nil {
			logf("agentcrew tools not attached to %s: %v", id, err)
			return false
		}
		logf("agentcrew tools attached to %s", id)
		return true
	}
	go func() {
		changed := time.Now()
		for {
			wait := 15 * time.Second
			if time.Since(changed) < time.Minute {
				wait = 2 * time.Second
			}
			select {
			case <-ctx.Done():
				return
			case <-recheck:
				changed = time.Now()
			case <-time.After(wait):
			}
			if id := pusher.conversation(); id != "" {
				ensureTools(id)
			}
		}
	}()

	pusher.send = func(id, text string) error {
		return client.Prompt(ctx, id, text, func(err error) {
			if err != nil && ctx.Err() == nil {
				logf("turn on %s ended with an error: %v", id, err)
			}
		})
	}
	pusher.onSwitch = func(id string, first bool) {
		select {
		case recheck <- struct{}{}:
		default:
		}
		if !first {
			announceNewConversation(ctx, b, session.Member.Codename)
		}
	}
	// Chat waiting from while the session was offline would otherwise
	// start a turn in the moment between the terminal UI opening the
	// conversation and the tools being put back. Hold it until the UI has
	// taken the conversation over, which shows as the tools going missing.
	go func() {
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			if ensureTools(conversation) {
				break
			}
		}
		if pusher.conversation() == "" {
			pusher.setConversation(conversation)
		}
	}()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case id := <-switched:
				if id != pusher.conversation() {
					logf("grok conversation %s (now on screen)", id)
					pusher.setConversation(id)
				}
			}
		}
	}()

	go b.Run(ctx)

	uiArgs := []string{"--leader", "--leader-socket", leaderSock, "--resume", conversation}
	return runTerminalUI(grokBin, append(uiArgs, grokArgs...), os.Environ())
}
