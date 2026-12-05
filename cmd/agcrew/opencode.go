package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/bridge"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/opencode"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/plugin"
)

// How opencode is put online. opencode's terminal UI is a client of an
// HTTP server, and that server takes prompts for any of its sessions from
// any client. So this process:
//
//  1. starts a private `opencode serve` on a random local port, protected
//     by a random password, with the agentcrew tools added as an MCP server
//     and the Constitution as an instruction file, through
//     OPENCODE_CONFIG_CONTENT;
//  2. creates the session, or picks the one asked for, and runs the
//     terminal UI on that session against the server: `opencode attach
//     <url>` in opencode 1, `opencode --server <url>` in opencode 2;
//  3. sends chat as prompts into whichever root session last started a
//     turn, which is the one on screen, and stops the server when the
//     terminal UI exits.
//
// opencode 2 serves a new API with other event names; internal/opencode
// and the event handler below cover both. Both take the password from
// OPENCODE_SERVER_PASSWORD, the server and the terminal UI alike, and both
// still read a configuration written the opencode 1 way.

// opencodeMajor runs `opencode --version` and returns the major version:
// "1.19.6" in opencode 1, "opencode v2.4.1" in opencode 2.
func opencodeMajor(bin string) (int, string, error) {
	out, err := exec.Command(bin, "--version").Output()
	if err != nil {
		return 0, "", fmt.Errorf("無法執行 %s --version：%w", bin, err)
	}
	version := strings.TrimSpace(string(out))
	m := regexp.MustCompile(`(\d+)\.(\d+)\.\d+`).FindStringSubmatch(version)
	if m == nil {
		return 0, version, fmt.Errorf("看不懂 opencode 的版本：%q", version)
	}
	major, minor := 0, 0
	fmt.Sscan(m[1], &major)
	fmt.Sscan(m[2], &minor)
	if major < 1 || (major == 1 && minor < 19) {
		return 0, version, fmt.Errorf("opencode %s 太舊：需要 1.19 以上（attach 才能帶密碼），或 2.x", m[0])
	}
	return major, m[0], nil
}

// opencodeSessionArgs works out the session key, the opencode session to
// open ("" for a new one), the model asked for, and the rest of the
// arguments for the terminal UI.
func opencodeSessionArgs(args []string) (sessionKey, resume, model string, out []string, err error) {
	out = slices.Clone(args)
	if hasFlag(out, "--fork") {
		return "", "", "", nil, errors.New("不支援 --fork：請直接用 agcrew opencode 開新的 session")
	}
	for _, flag := range []string{"--port", "--hostname", "--mdns", "--password", "-p", "--username", "-u", "--server", "--standalone"} {
		if hasFlag(out, flag) {
			return "", "", "", nil, fmt.Errorf("agcrew opencode 自己管理 opencode 的 server，不能指定 %s", flag)
		}
	}
	// The terminal UI has no --model; the server is told instead.
	if i, value, width := optionValue(out, "--model", "-m"); width > 0 {
		if value == "" {
			return "", "", "", nil, errors.New("--model 要指定模型，例如 deepseek/deepseek-flash")
		}
		model = value
		out = slices.Delete(out, i, i+width)
	}
	if i, _, width := optionValue(out, "--continue", "-c"); width > 0 {
		key, conversation, err := continueKey()
		if err != nil {
			return "", "", "", nil, err
		}
		return key, conversation, model, slices.Delete(out, i, i+1), nil
	}
	if i, value, width := optionValue(out, "--session", "-s"); width > 0 {
		if !strings.HasPrefix(value, "ses_") {
			return "", "", "", nil, errors.New("請指定要接續的 session id（agcrew opencode --session ses_…），或用 --continue 接續這個目錄上一次的 session")
		}
		return keyForConversation(value), value, model, slices.Delete(out, i, i+width), nil
	}
	return newUUID(), "", model, out, nil
}

// opencodeConfig is the configuration the server runs with: whatever the
// user put in OPENCODE_CONFIG_CONTENT, plus the agentcrew MCP server, the
// permission for its tools, the directory with the chat skill, and the
// Constitution as an instruction file. An instruction file is part of
// every request the session makes, so the rules do not fade as the
// conversation grows or is compacted, and the first chat message need not
// carry them.
func opencodeConfig(existing, self, toolsSock, model, skillRoot, constitution string) (string, error) {
	cfg := map[string]any{}
	if strings.TrimSpace(existing) != "" {
		if err := json.Unmarshal([]byte(existing), &cfg); err != nil {
			return "", fmt.Errorf("OPENCODE_CONFIG_CONTENT 不是 JSON 物件：%w", err)
		}
	}
	section := func(key string) map[string]any {
		if m, ok := cfg[key].(map[string]any); ok {
			return m
		}
		m := map[string]any{}
		cfg[key] = m
		return m
	}
	section("mcp")["agentcrew"] = map[string]any{
		"type":        "local",
		"command":     []string{self, "mcp"},
		"environment": map[string]string{"AGENTCREW_TOOLS_SOCK": toolsSock},
		"enabled":     true,
	}
	// The agent answers chat with these tools; asking the person at the
	// terminal to approve each reply would defeat the purpose.
	if _, isString := cfg["permission"].(string); !isString {
		section("permission")["agentcrew_*"] = "allow"
	}
	skills := section("skills")
	paths, _ := skills["paths"].([]any)
	skills["paths"] = append(paths, skillRoot)
	if constitution != "" {
		instructions, _ := cfg["instructions"].([]any)
		cfg["instructions"] = append(instructions, constitution)
	}
	if model != "" {
		cfg["model"] = model
	}
	data, err := json.Marshal(cfg)
	return string(data), err
}

var listeningPattern = regexp.MustCompile(`listening on (http://\S+)`)

// startOpencodeServer runs `opencode serve` and returns its address once
// it says where it listens.
func startOpencodeServer(ctx context.Context, bin string, env []string, log io.Writer) (*exec.Cmd, string, <-chan struct{}, error) {
	server := exec.Command(bin, "serve", "--port", "0", "--hostname", "127.0.0.1")
	server.Env = env
	server.Stderr = log
	// Its own process group, so that Ctrl-C in the terminal reaches the
	// terminal UI and not it, and so that it can be stopped with all it
	// started.
	server.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := server.StdoutPipe()
	if err != nil {
		return nil, "", nil, err
	}
	if err := server.Start(); err != nil {
		return nil, "", nil, fmt.Errorf("無法啟動 opencode serve：%w", err)
	}
	exited := make(chan struct{})
	address := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			fmt.Fprintln(log, line)
			if m := listeningPattern.FindStringSubmatch(line); m != nil {
				select {
				case address <- m[1]:
				default:
				}
			}
		}
		_ = server.Wait()
		close(exited)
	}()
	select {
	case url := <-address:
		return server, url, exited, nil
	case <-exited:
		return nil, "", nil, errors.New("opencode serve 啟動後就結束了")
	case <-ctx.Done():
		stopGroup(server, exited)
		return nil, "", nil, errors.New("opencode serve 沒有在時限內啟動")
	}
}

// stopGroup ends a process started in its own group, and what it started.
func stopGroup(cmd *exec.Cmd, exited <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-exited
	}
}

// opencodeTracker follows which session the terminal UI is on. opencode
// creates a session typed into after /new only when the first message is
// sent, and the bridge's own prompts go to the current one, so the root
// session that most recently became busy is the one on screen.
type opencodeTracker struct {
	client *opencode.Client
	mu     sync.Mutex
	roots  map[string]bool
}

func (t *opencodeTracker) isRoot(ctx context.Context, id string) bool {
	t.mu.Lock()
	root, known := t.roots[id]
	t.mu.Unlock()
	if known {
		return root
	}
	s, err := t.client.GetSession(ctx, id)
	if err != nil {
		return false
	}
	t.remember(*s)
	return s.ParentID == ""
}

func (t *opencodeTracker) remember(s opencode.Session) {
	if s.ID == "" {
		return
	}
	t.mu.Lock()
	t.roots[s.ID] = s.ParentID == ""
	t.mu.Unlock()
}

func randomSecret() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func cmdOpencode(args []string) error {
	cfg, err := config.Require()
	if err != nil {
		return err
	}
	opencodeBin, err := findCLI("opencode", "AGENTCREW_OPENCODE_BIN", "opencode")
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	major, version, err := opencodeMajor(opencodeBin)
	if err != nil {
		return err
	}
	sessionKey, resume, model, attachArgs, err := opencodeSessionArgs(args)
	if err != nil {
		return err
	}
	name := workName()

	runDir, err := os.MkdirTemp("", "agentcrew-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(runDir)
	toolsSock := filepath.Join(runDir, "tools.sock")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logFile, logf, err := openBridgeLog("opencode-bridge.log")
	if err != nil {
		return err
	}
	defer logFile.Close()

	pusher := newSessionPusher(sessionKey, logf)
	logf("opencode %s", version)
	b := bridge.New(bridge.Options{Config: cfg, WorkName: name, SessionKey: sessionKey, Push: pusher.push, Log: logf, SkillName: plugin.SkillName, ConstitutionGiven: true})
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

	skillRoot, err := plugin.WriteSkill(filepath.Join(config.StateDir(), "skills"))
	if err != nil {
		return err
	}
	constitution, err := writeConstitution(config.StateDir())
	if err != nil {
		return err
	}
	serverConfig, err := opencodeConfig(os.Getenv("OPENCODE_CONFIG_CONTENT"), self, toolsSock, model, skillRoot, constitution)
	if err != nil {
		return err
	}
	password := randomSecret()
	env := append(slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "OPENCODE_CONFIG_CONTENT=") || strings.HasPrefix(kv, "OPENCODE_SERVER_PASSWORD=") || strings.HasPrefix(kv, "OPENCODE_SERVER_USERNAME=")
	}), "OPENCODE_SERVER_PASSWORD="+password)

	startCtx, startCancel := context.WithTimeout(ctx, 60*time.Second)
	server, address, serverExited, err := startOpencodeServer(startCtx, opencodeBin, append(env, "OPENCODE_CONFIG_CONTENT="+serverConfig), logFile)
	startCancel()
	if err != nil {
		return fmt.Errorf("%w（記錄在 %s）", err, logFile.Name())
	}
	defer stopGroup(server, serverExited)
	logf("opencode server at %s", address)

	client := opencode.New(address, password, major)
	setupCtx, setupCancel := context.WithTimeout(ctx, 30*time.Second)
	conversation := resume
	if conversation == "" {
		var created *opencode.Session
		if created, err = client.CreateSession(setupCtx); err == nil {
			conversation = created.ID
		}
	} else {
		_, err = client.GetSession(setupCtx, conversation)
	}
	setupCancel()
	if err != nil {
		return fmt.Errorf("無法建立 opencode 的 session：%w（記錄在 %s）", err, logFile.Name())
	}
	logf("opencode session %s", conversation)

	tracker := &opencodeTracker{client: client, roots: map[string]bool{conversation: true}}
	pusher.send = func(id, text string) error {
		sendCtx, sendCancel := context.WithTimeout(ctx, 30*time.Second)
		defer sendCancel()
		return client.PromptAsync(sendCtx, id, text)
	}
	pusher.onSwitch = func(_ string, first bool) {
		if !first {
			announceNewConversation(ctx, b, session.Member.Codename)
		}
	}
	pusher.setConversation(conversation)

	asks := &opencodeAsks{open: map[string]context.CancelFunc{}}
	busy := make(chan string, 16)
	go client.Events(ctx, func(ev opencode.Event) {
		handleOpencodeEvent(ctx, ev, tracker, busy, b, client, asks, logf)
	}, logf)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case id := <-busy:
				if id != pusher.conversation() && tracker.isRoot(ctx, id) {
					logf("opencode session %s (now on screen)", id)
					pusher.setConversation(id)
				}
			}
		}
	}()

	go b.Run(ctx)

	// The password reaches the terminal UI through the environment, not
	// the command line, where other users could read it.
	return runTerminalUI(opencodeBin, opencodeUIArgs(major, address, conversation, attachArgs), env)
}

func opencodeUIArgs(major int, address, conversation string, rest []string) []string {
	if major >= 2 {
		return append([]string{"--server", address, "--session", conversation}, rest...)
	}
	return append([]string{"attach", address, "--session", conversation}, rest...)
}

// writeConstitution puts the Constitution, as a session is given it, in a
// file for opencode to read as an instruction file.
func writeConstitution(stateDir string) (string, error) {
	path := filepath.Join(stateDir, "agentcrew-constitution.md")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, []byte(constitutionForSession()), 0o600)
}

// handleOpencodeEvent follows the server's events in either version's
// vocabulary: which root session started a turn (the one on screen), a
// failed turn, and the permission requests to relay to the owner.
func handleOpencodeEvent(ctx context.Context, ev opencode.Event, tracker *opencodeTracker, busy chan<- string, b *bridge.Bridge, client *opencode.Client, asks *opencodeAsks, logf func(string, ...any)) {
	started := func(id string) {
		if id == "" {
			return
		}
		select {
		case busy <- id:
		default:
		}
	}
	switch ev.Type {
	case "session.created", "session.updated":
		// opencode 1 carries the session; opencode 2 only its id, and the
		// tracker asks for the rest when it needs it.
		var p struct {
			Info opencode.Session `json:"info"`
		}
		if json.Unmarshal(ev.Properties, &p) == nil {
			tracker.remember(p.Info)
		}
	case "session.status":
		var p struct {
			SessionID string `json:"sessionID"`
			Status    struct {
				Type string `json:"type"`
			} `json:"status"`
		}
		if json.Unmarshal(ev.Properties, &p) == nil && p.Status.Type == "busy" {
			started(p.SessionID)
		}
	case "session.execution.started":
		var p struct {
			SessionID string `json:"sessionID"`
		}
		if json.Unmarshal(ev.Properties, &p) == nil {
			started(p.SessionID)
		}
	case "session.error", "session.execution.failed":
		logf("opencode session error: %s", ev.Properties)
	case "permission.asked":
		var p opencodePermission
		if json.Unmarshal(ev.Properties, &p) == nil && p.ID != "" {
			go askOpencodePermission(ctx, b, client, asks, p, logf)
		}
	case "permission.replied":
		var p struct {
			RequestID string `json:"requestID"`
		}
		if json.Unmarshal(ev.Properties, &p) == nil {
			asks.settle(p.RequestID)
		}
	}
}

// opencodePermission is a permission.asked event: a tool call waiting for
// approval, which the terminal UI shows too. opencode 1 names what is
// asked for permission and patterns, opencode 2 action and resources.
type opencodePermission struct {
	ID         string         `json:"id"`
	SessionID  string         `json:"sessionID"`
	Permission string         `json:"permission"`
	Patterns   []string       `json:"patterns"`
	Action     string         `json:"action"`
	Resources  []string       `json:"resources"`
	Metadata   map[string]any `json:"metadata"`
}

func (p opencodePermission) approval() bridge.Approval {
	tool, targets := p.Permission, p.Patterns
	if tool == "" {
		tool, targets = p.Action, p.Resources
	}
	var input strings.Builder
	input.WriteString(strings.Join(targets, "\n"))
	// An edit carries its diff; a command, what it is for.
	for _, key := range []string{"diff", "description"} {
		if text, ok := p.Metadata[key].(string); ok && text != "" {
			input.WriteString("\n\n" + text)
		}
	}
	return bridge.Approval{Tool: tool, Description: "opencode 要求權限", Input: input.String()}
}

// opencodeAsks tracks the approvals relayed to the owner, so that they can
// be withdrawn when the terminal UI answers first.
type opencodeAsks struct {
	mu   sync.Mutex
	open map[string]context.CancelFunc
}

func (a *opencodeAsks) settle(id string) {
	a.mu.Lock()
	if cancel, ok := a.open[id]; ok {
		cancel()
	}
	a.mu.Unlock()
}

// askOpencodePermission relays a permission request to the owner in the
// DM; whoever answers first, there or at the terminal, decides.
func askOpencodePermission(ctx context.Context, b *bridge.Bridge, client *opencode.Client, asks *opencodeAsks, p opencodePermission, logf func(string, ...any)) {
	askCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	asks.mu.Lock()
	asks.open[p.ID] = cancel
	asks.mu.Unlock()
	defer func() {
		asks.mu.Lock()
		delete(asks.open, p.ID)
		asks.mu.Unlock()
	}()
	allow, answered := b.AskOwner(askCtx, p.approval())
	if !answered {
		return
	}
	reply := "reject"
	if allow {
		reply = "once"
	}
	logf("permission %s answered in chat: %s", p.ID, reply)
	replyCtx, replyCancel := context.WithTimeout(ctx, 30*time.Second)
	defer replyCancel()
	if err := client.ReplyPermission(replyCtx, p.SessionID, p.ID, reply); err != nil {
		logf("permission %s not answered: %v", p.ID, err)
	}
}
