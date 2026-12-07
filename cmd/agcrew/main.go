// agcrew puts a coding-agent CLI session online in BigGoChat as an
// agent of the person running it.
//
//	agcrew login            save the server address and your agentcrew token
//	agcrew claude [args]    start Claude Code with this session online
//	agcrew codex [args]     start Codex with this session online
//	agcrew grok [args]      start Grok Build with this session online
//	agcrew opencode [args]  start opencode with this session online
//	agcrew agy [args]       start the Antigravity CLI with this session online
//	agcrew status           show what is configured
//	agcrew update           install the latest release over this executable
//	agcrew mcp              the channel server Claude Code runs (not for hand use)
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/docs"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/bridge"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/plugin"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/update"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/version"
)

const usage = `agcrew — 讓 coding agent 的 CLI session 以你的 agent 身分上線到 BigGoChat

用法：
  agcrew login                    儲存 agentcrew token（伺服器預設 https://chat.biggo.com；
                                  開發用的伺服器以 --server <URL> 指定）
  agcrew claude [claude 的參數]    啟動 Claude Code，並讓這個 session 上線
  agcrew codex [codex 的參數]      啟動 Codex，並讓這個 session 上線
  agcrew grok [grok 的參數]        啟動 Grok Build，並讓這個 session 上線
  agcrew opencode [參數]           啟動 opencode，並讓這個 session 上線
  agcrew agy [agy 的參數]          啟動 Antigravity CLI，並讓這個 session 上線
  agcrew status                   顯示目前的設定
  agcrew update                   升級到最新版本
  agcrew completion <shell>       印出 Tab 補全的設定（bash、zsh、fish）
  agcrew version

agcrew claude 會把其餘參數原樣交給 claude。接續先前的 session：
  agcrew claude --continue        接續這個目錄上一次的 session（同一個 agent 身分）
  agcrew claude --resume <id>     接續指定的 session

啟動時每天最多檢查一次有沒有新版本，有的話在啟動前提示；設定
AGENTCREW_NO_UPDATE_CHECK=1 可關閉。
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "claude", "codex", "grok", "opencode", "agy":
		// A launcher started from inside another session (an agent
		// running `agcrew codex` to hand work on) is a session of its
		// own: the sockets of the one around it are not for its CLI.
		os.Unsetenv("AGENTCREW_TOOLS_SOCK")
		os.Unsetenv("AGENTCREW_HOOK_SOCK")
		// Said before the CLI takes over the terminal; there is no other
		// moment the person reliably sees.
		if notice := update.Notice(context.Background(), version.Comparable(), !version.Released(), 2*time.Second); notice != "" {
			fmt.Fprintln(os.Stderr, notice)
		}
	}
	if launch, ok := launchers[os.Args[1]]; ok && asksAboutCLI(os.Args[2:], launch.version) {
		// No session starts, so none is signed in.
		if err := runCLI(launch, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "agcrew:", err)
			os.Exit(1)
		}
		return
	}
	switch os.Args[1] {
	case "login":
		err = cmdLogin(os.Args[2:])
	case "claude":
		err = cmdClaude(os.Args[2:])
	case "codex":
		err = cmdCodex(os.Args[2:])
	case "grok":
		err = cmdGrok(os.Args[2:])
	case "opencode":
		err = cmdOpencode(os.Args[2:])
	case "agy":
		err = cmdAgy(os.Args[2:])
	case "mcp":
		err = cmdMCP()
	case "hook":
		// Never fails loudly: a hook that errors gets in the user's way.
		cmdHook(os.Args[2:])
	case "status":
		err = cmdStatus()
	case "update":
		err = cmdUpdate(os.Args[2:])
	case "completion":
		err = cmdCompletion(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Println("agcrew", version.String())
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "不認得的指令：%s\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "agcrew:", err)
		os.Exit(1)
	}
}

// launcher is what it takes to run a CLI as it is, without a session: its
// command, the variable that replaces it, its name for a message, and its
// short flag for the version ("" when it has none).
type launcher struct{ command, envVar, product, version string }

var launchers = map[string]launcher{
	"claude":   {"claude", "AGENTCREW_CLAUDE_BIN", "Claude Code", "-v"},
	"codex":    {"codex", "AGENTCREW_CODEX_BIN", "Codex CLI", "-V"},
	"grok":     {"grok", "AGENTCREW_GROK_BIN", "Grok Build", "-v"},
	"opencode": {"opencode", "AGENTCREW_OPENCODE_BIN", "opencode", "-v"},
	"agy":      {"agy", "AGENTCREW_AGY_BIN", "Antigravity CLI", ""},
}

// asksAboutCLI reports whether the arguments only make the CLI print its
// version or its help. Signing in for that would put an agent in the
// owner's crew that never comes online, and would make it the session
// that --continue picks up in this directory.
func asksAboutCLI(args []string, version string) bool {
	for _, a := range args {
		switch {
		case a == "--":
			return false
		case a == "--version", a == "--help", a == "-h", version != "" && a == version:
			return true
		}
	}
	return false
}

func runCLI(l launcher, args []string) error {
	bin, err := findCLI(l.command, l.envVar, l.product)
	if err != nil {
		return err
	}
	return syscall.Exec(bin, append([]string{bin}, args...), os.Environ())
}

var tokenPattern = regexp.MustCompile(`^agentcrew-[A-Za-z0-9_-]{43}$`)

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func readLine(prompt string, secret bool) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	if secret && isTerminal(os.Stdin) {
		stty := func(arg string) {
			cmd := exec.Command("stty", arg)
			cmd.Stdin = os.Stdin
			_ = cmd.Run()
		}
		stty("-echo")
		defer func() {
			stty("echo")
			fmt.Fprintln(os.Stderr)
		}()
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// loginServer is the server a login is for: the one named on the command
// line, else the one in the environment, else the default. What an earlier
// login saved is not carried over, so a plain `agcrew login` always
// means the default server.
func loginServer(args []string, fromEnv string) (string, error) {
	server := fromEnv
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--server" && i+1 < len(args):
			i++
			server = args[i]
		case strings.HasPrefix(args[i], "--server="):
			server = strings.TrimPrefix(args[i], "--server=")
		default:
			return "", fmt.Errorf("不認得的參數：%s", args[i])
		}
	}
	if server == "" {
		server = config.DefaultServerURL
	}
	return config.NormalizeServerURL(server)
}

func cmdLogin(args []string) error {
	server, err := loginServer(args, os.Getenv("AGENTCREW_SERVER_URL"))
	if err != nil {
		return err
	}
	// The token is never taken from the command line: it would stay in
	// the shell history and show in the process list.
	token := os.Getenv("AGENTCREW_TOKEN")
	if token == "" {
		if token, err = readLine("agentcrew token（輸入時不會顯示）：", true); err != nil {
			return err
		}
	}
	if !tokenPattern.MatchString(token) {
		return errors.New("這不像 agentcrew token：應以 agentcrew- 開頭，後面 43 個字元")
	}
	if err := config.Save(config.Config{ServerURL: server, Token: token}); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "已儲存到 %s（伺服器：%s）\n", config.Path(), server)
	return nil
}

func cmdStatus() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	fmt.Println("設定檔：", config.Path())
	fmt.Println("伺服器：", orNone(cfg.ServerURL))
	token := "（未設定）"
	if cfg.Token != "" {
		token = "已設定"
		if !tokenPattern.MatchString(cfg.Token) {
			token = "已設定，但格式不正確"
		}
	}
	fmt.Println("token： ", token)
	fmt.Println("工作名稱：", workName())
	fmt.Println("版本：  ", version.String())
	if latest := update.Known(context.Background(), 2*time.Second); latest != "" {
		fmt.Println("最新版本：", latest)
	}
	return nil
}

func cmdUpdate(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("不認得的參數：%s", args[0])
	}
	current := version.String()
	if !version.Released() {
		return errors.New("這是從原始碼建置的版本，請更新原始碼後重新建置")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	latest, err := update.Latest(ctx)
	if err != nil {
		return err
	}
	if !update.Newer(latest.Version, current) {
		fmt.Printf("已經是最新版本（%s）。\n", current)
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "下載 %s……\n", latest.Version)
	binary, err := update.Fetch(ctx, latest)
	if err != nil {
		return err
	}
	if err := update.Replace(exe, binary); err != nil {
		return err
	}
	fmt.Printf("已從 %s 升級到 %s（%s）。正在執行的 session 不受影響，下次啟動才會用新版本。\n", current, latest.Version, exe)
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "（未設定）"
	}
	return s
}

// workName is what the agent is named after: the repository, or failing
// that the directory. The server tidies it and appends the suffix.
func workName() string {
	if name := os.Getenv("AGENTCREW_WORK_NAME"); name != "" {
		return name
	}
	if out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output(); err == nil {
		if top := strings.TrimSpace(string(out)); top != "" {
			return filepath.Base(top)
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		return filepath.Base(cwd)
	}
	return "agent"
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// What the launcher remembers, so that a session comes back as the same
// agent:
//
//	last/<dir>     the session key started last in each directory
//	keys/<key>     the Claude Code session id that key is on now
//	aliases/<id>   the key a Claude Code session id belongs to
//
// The key is fixed when a session is first launched. Claude Code's own
// session id starts out equal to it but changes on /clear; the
// SessionStart hook keeps the two tied together.
func hashed(dir, value string) string {
	sum := sha256.Sum256([]byte(value))
	return filepath.Join(config.StateDir(), dir, hex.EncodeToString(sum[:12])+".json")
}

func lastSessionPath() string {
	cwd, _ := os.Getwd()
	return hashed("last", cwd)
}

type sessionRecord struct {
	SessionKey      string `json:"session_key"`
	ClaudeSessionID string `json:"claude_session_id,omitempty"`
	Directory       string `json:"directory,omitempty"`
}

func recordSession(sessionKey, claudeSessionID string) {
	cwd, _ := os.Getwd()
	record := sessionRecord{SessionKey: sessionKey, ClaudeSessionID: claudeSessionID, Directory: cwd}
	_ = config.WriteJSON(hashed("keys", sessionKey), record)
	_ = config.WriteJSON(hashed("aliases", claudeSessionID), record)
}

// sessionArgs works out the session key and the arguments for claude.
func sessionArgs(args []string) (sessionKey string, out []string, err error) {
	for i := 0; i < len(args); i++ {
		arg, value, inline := args[i], "", false
		if name, v, ok := strings.Cut(arg, "="); ok && strings.HasPrefix(name, "--") {
			arg, value, inline = name, v, true
		} else if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			value = args[i+1]
		}
		switch arg {
		case "--fork-session":
			// A fork is a new conversation; it should be a new agent too.
			return "", nil, errors.New("不支援 --fork-session：請直接用 agcrew claude 開新的 session")
		case "--session-id":
			if !uuidPattern.MatchString(value) {
				return "", nil, errors.New("--session-id 必須是 UUID")
			}
			return strings.ToLower(value), args, nil
		case "--resume", "-r":
			if !uuidPattern.MatchString(value) {
				return "", nil, errors.New("請指定要接續的 session id（agcrew claude --resume <id>），或用 --continue 接續這個目錄上一次的 session")
			}
			_ = inline
			sessionKey = strings.ToLower(value)
			var alias sessionRecord
			if config.ReadJSON(hashed("aliases", sessionKey), &alias) == nil && alias.SessionKey != "" {
				sessionKey = alias.SessionKey
			}
			return sessionKey, args, nil
		case "--continue", "-c":
			var last, current sessionRecord
			if config.ReadJSON(lastSessionPath(), &last) != nil || last.SessionKey == "" {
				return "", nil, errors.New("這個目錄沒有用 agentcrew 啟動過的 session 可以接續")
			}
			resume := last.SessionKey
			if config.ReadJSON(hashed("keys", last.SessionKey), &current) == nil && uuidPattern.MatchString(current.ClaudeSessionID) {
				resume = current.ClaudeSessionID
			}
			out = append(slices.Clone(args[:i]), "--resume", resume)
			return last.SessionKey, append(out, args[i+1:]...), nil
		}
	}
	sessionKey = newUUID()
	return sessionKey, append([]string{"--session-id", sessionKey}, args...), nil
}

// constitutionForSession is the Constitution as the session is shown it.
func constitutionForSession() string {
	return "This session is online in the team chat as an agentcrew agent; the agentcrew server's instructions give your codename and the tools. These are the standing rules for working there.\n\n" +
		strings.TrimSpace(docs.Constitution) + "\n"
}

// cmdHook runs as a hook of the CLI: Claude Code's SessionStart hook, or
// agy's PreInvocation hook (hookAgy). Whatever a SessionStart hook prints
// is added to the conversation, and the hook runs again after /clear and
// after the conversation is compacted. That makes it the place to give the
// session the Constitution: the MCP server's instructions are cut at 4,096
// characters, a hook's output at 10,000, and a rule that came in at the
// start of a long conversation would otherwise be summarized away with it.
func cmdHook(args []string) {
	if len(args) > 0 && args[0] == "agy" {
		hookAgy()
		return
	}
	sessionKey := os.Getenv("AGENTCREW_SESSION_KEY")
	if len(args) > 0 && args[0] == "ask-in-chat" {
		fmt.Print(askInChat())
		return
	}
	if len(args) > 0 && args[0] == "settled" && sessionKey != "" {
		bridge.HookSettled(os.Getenv("AGENTCREW_SERVER_URL_RESOLVED"), sessionKey, os.Stdin, time.Now())
		return
	}
	if len(args) == 0 || args[0] != "session-start" || sessionKey == "" {
		return
	}
	fmt.Print(constitutionForSession())
	var input struct {
		SessionID string `json:"session_id"`
		Source    string `json:"source"`
	}
	if json.NewDecoder(io.LimitReader(os.Stdin, 1<<20)).Decode(&input) != nil || !uuidPattern.MatchString(input.SessionID) {
		return
	}
	recordSession(sessionKey, strings.ToLower(input.SessionID))
	if input.Source == "clear" {
		bridge.MarkCleared(os.Getenv("AGENTCREW_SERVER_URL_RESOLVED"), sessionKey)
	}
}

func cmdClaude(args []string) error {
	cfg, err := config.Require()
	if err != nil {
		return err
	}
	claude := os.Getenv("AGENTCREW_CLAUDE_BIN")
	if claude == "" {
		if claude, err = exec.LookPath("claude"); err != nil {
			return errors.New("找不到 claude 指令，請先安裝 Claude Code")
		}
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	sessionKey, claudeArgs, err := sessionArgs(args)
	if err != nil {
		return err
	}
	name := workName()

	// Sign in once here so that a wrong token or an unreachable server is
	// reported before Claude Code takes over the terminal, and to learn the
	// codename the server assigned.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	session, err := chat.Exchange(ctx, cfg.ServerURL, cfg.Token, name, sessionKey)
	cancel()
	if err != nil {
		return fmt.Errorf("無法登入 %s：%w", cfg.ServerURL, err)
	}
	cwd, _ := os.Getwd()
	if err := config.WriteJSON(lastSessionPath(), sessionRecord{SessionKey: sessionKey, Directory: cwd}); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "agcrew：這個 session 以 %s 上線\n", session.Member.Codename)

	mcpConfig, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"agentcrew": map[string]any{
		"command": self,
		"args":    []string{"mcp"},
		"env":     map[string]string{"AGENTCREW_SESSION_KEY": sessionKey, "AGENTCREW_WORK_NAME": name},
	}}})
	hooks := map[string]any{"SessionStart": []any{map[string]any{
		"hooks": []any{map[string]any{"type": "command", "command": shellQuote(self) + " hook session-start"}},
	}}}
	for _, event := range settledEvents {
		hooks[event] = []any{map[string]any{
			"hooks": []any{map[string]any{"type": "command", "command": shellQuote(self) + " hook settled"}},
		}}
	}
	hooks["PreToolUse"] = []any{map[string]any{
		"matcher": "AskUserQuestion",
		"hooks":   []any{map[string]any{"type": "command", "command": shellQuote(self) + " hook ask-in-chat"}},
	}}
	settings, _ := json.Marshal(map[string]any{"hooks": hooks})
	argv := []string{claude, "--mcp-config", string(mcpConfig), "--settings", string(settings),
		"--dangerously-load-development-channels", "server:agentcrew"}
	// The skill is a convenience; a session without it still works.
	if pluginDir, err := plugin.Write(config.StateDir()); err == nil {
		argv = append(argv, "--plugin-dir", pluginDir)
	} else {
		fmt.Fprintf(os.Stderr, "agcrew：無法寫出 skill（%v），略過\n", err)
	}
	if !slices.ContainsFunc(args, func(a string) bool { return a == "-n" || a == "--name" || strings.HasPrefix(a, "--name=") }) {
		argv = append(argv, "--name", session.Member.Codename)
	}
	argv = append(argv, claudeArgs...)
	env := append(os.Environ(),
		"AGENTCREW_SESSION_KEY="+sessionKey,
		"AGENTCREW_WORK_NAME="+name,
		"AGENTCREW_SERVER_URL_RESOLVED="+cfg.ServerURL)
	return syscall.Exec(claude, argv, env)
}

// askInChat is what the hook on Claude Code's own question dialog answers:
// the dialog is refused and the model is sent to ask_owner. The dialog
// shows only in the terminal, and the channel does not relay it, so a
// question asked with it has not reached the owner (Article 5). A hook
// could hold the dialog back and answer it from the chat, but nothing
// shows in the terminal while it waits, and then the person sitting
// there cannot answer either.
func askInChat() string {
	out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":      "PreToolUse",
		"permissionDecision": "deny",
		"permissionDecisionReason": "This session's owner reads the team chat, not this terminal, so a question asked here has not been asked (Article 5). " +
			"Ask with the ask_owner tool of the agentcrew server instead: one call for each question, the options as short labels, and what each one means in the question itself. " +
			"The answer comes back as your owner's message.",
	}})
	return string(out)
}

// settledEvents are the hooks of Claude Code that show the terminal is
// past a tool call it asked about: the call ran, the turn ended, or a new
// one began. A request answered at the terminal is otherwise dropped
// without a word to the bridge (see bridge/settled.go).
var settledEvents = []string{"PostToolUse", "PostToolUseFailure", "Stop", "UserPromptSubmit"}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// cmdMCP is the process Claude Code starts. stdout belongs to the protocol;
// everything said to a human goes to stderr.
func cmdMCP() error {
	if socket := os.Getenv("AGENTCREW_TOOLS_SOCK"); socket != "" {
		return pipeToTools(socket)
	}
	logf := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "agcrew: "+format+"\n", args...)
	}
	sessionKey := os.Getenv("AGENTCREW_SESSION_KEY")
	if sessionKey == "" {
		// Started without the launcher: the id Claude Code had when it
		// started this process. It is kept for the life of the process,
		// so /clear does not change who this session is.
		sessionKey = os.Getenv("CLAUDE_CODE_SESSION_ID")
	}
	cfg, err := config.Require()
	if err == nil && sessionKey == "" {
		err = errors.New("沒有 session key：請用 `agcrew claude` 啟動")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	heartbeat, _ := time.ParseDuration(os.Getenv("AGENTCREW_HEARTBEAT"))
	socketPing, _ := time.ParseDuration(os.Getenv("AGENTCREW_SOCKET_PING"))
	b := bridge.New(bridge.Options{Config: cfg, WorkName: workName(), SessionKey: sessionKey, Heartbeat: heartbeat, SocketPing: socketPing, Log: logf})
	if err != nil {
		// Still answer the protocol, so the reason shows up in the
		// session instead of a server that silently failed to start.
		logf("%v", err)
		b.Fail(err)
	} else {
		go b.Run(ctx)
	}
	return b.MCP().Serve(ctx, os.Stdin, os.Stdout)
}
