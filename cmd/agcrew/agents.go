package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/detach"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/pty"
)

// An agent that was online from this machine can be brought back by its
// name after its session has ended: the launcher writes down what it
// takes (agents/<key>), and agcrew start runs the same launcher again, in
// the same directory, on the conversation the session was last on.

// resumeKeyEnv names, for the launcher inside, the session to continue in
// place of the last one of its directory.
const resumeKeyEnv = "AGENTCREW_RESUME_KEY"

var (
	// resumeKey is the value of resumeKeyEnv this launcher was started
	// with; like terminalSock it is taken out of the environment at once.
	resumeKey string
	// launchedCLI and launchedArgs are the launcher this process is and
	// the arguments it was given.
	launchedCLI  string
	launchedArgs []string
)

// agentRecord is what it takes to bring an agent's session back.
type agentRecord struct {
	OwnerID    string `json:"owner_id"`
	SessionKey string `json:"session_key"`
	Codename   string `json:"codename"`
	CLI        string `json:"cli"`
	Directory  string `json:"directory"`
	// Options are the launcher's arguments apart from the ones that chose
	// the session.
	Options   []string `json:"options,omitempty"`
	ServerURL string   `json:"server_url"`
	// PID is the launcher that signed the agent in last, and Boot the
	// start of the machine it ran in: while that process lives, the
	// session does.
	PID    int       `json:"pid,omitempty"`
	Boot   string    `json:"boot,omitempty"`
	Online time.Time `json:"online"`
}

func agentsDir() string { return filepath.Join(config.StateDir(), "agents") }

// rememberAgent writes down the agent this launcher just signed in.
func rememberAgent(serverURL, ownerID, sessionKey, codename string) error {
	if ownerID == "" || sessionKey == "" || launchedCLI == "" || codename == "" {
		return errors.New(i18n.T("the server returned an incomplete session"))
	}
	dir, err := workingDir()
	if err != nil {
		return err
	}
	return config.WriteJSON(agentPath(serverURL, ownerID, sessionKey), agentRecord{
		OwnerID:    ownerID,
		SessionKey: sessionKey, Codename: codename, CLI: launchedCLI, Directory: dir,
		Options: launchOptions(launchedCLI, launchedArgs), ServerURL: serverURL,
		PID: os.Getpid(), Boot: bootID(), Online: time.Now(),
	})
}

func agentPath(server, owner, key string) string {
	return hashed("agents", server+"\n"+owner+"\n"+key)
}

// knownAgents is the agents of the server that were online from this
// machine, the latest first.
func knownAgents(serverURL, ownerID string) []agentRecord {
	if ownerID == "" {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(agentsDir(), "*.json"))
	var known []agentRecord
	for _, file := range files {
		var record agentRecord
		if config.ReadJSON(file, &record) != nil || record.OwnerID != ownerID || record.SessionKey == "" || record.Codename == "" || record.ServerURL != serverURL {
			continue
		}
		if _, ok := launchers[record.CLI]; !ok {
			continue
		}
		known = append(known, record)
	}
	sort.Slice(known, func(i, j int) bool { return known[i].Online.After(known[j].Online) })
	return known
}

// alive reports whether the launcher that signed the agent in is still
// running: a session that was not handed to a process that holds it, or
// one that is.
func (r agentRecord) alive() bool {
	if r.PID <= 0 || r.Boot != bootID() {
		return false
	}
	err := syscall.Kill(r.PID, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// heldAs is the held session that is this agent, if one is.
func (r agentRecord) heldAs(held []detach.Info) (detach.Info, bool) {
	for _, h := range held {
		if h.SessionKey == r.SessionKey && h.SessionKey != "" {
			return h, true
		}
	}
	return detach.Info{}, false
}

// launchOptions is a launcher's arguments without the ones that say which
// session to open, and without what was to be typed into a new one: the
// rest is how the person wants this agent's CLI run.
func launchOptions(cli string, args []string) []string {
	// Only known options can consume a following word. In particular a
	// value never consumes a second word, even when it follows --model.
	var out []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		flag, _, inline := strings.Cut(arg, "=")
		if cli == "agy" {
			flag = "--" + strings.TrimLeft(flag, "-")
		}
		if (cli == "agy" && (flag == "--i" || flag == "--prompt-interactive")) || (cli == "opencode" && flag == "--prompt") {
			if !inline {
				i++
			}
			continue
		}
		if takesNoValue(cli, arg) {
			out = append(out, arg)
			continue
		}
		if !slices.Contains(valueFlags[cli], flag) {
			continue
		}
		if inline {
			out = append(out, arg)
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			out = append(out, arg, args[i+1])
			i++
		}
	}
	return out
}

// Session selectors and first prompts (including agy -i) are deliberately
// absent. Unknown options are not safe to reconstruct on a later launch.
var valueFlags = map[string][]string{
	"claude":   {"--model", "--permission-mode", "--settings", "--agent", "--agents", "--name", "-n", "--effort", "--add-dir", "--allowedTools", "--allowed-tools", "--disallowedTools", "--disallowed-tools", "--tools", "--plugin-dir", "--mcp-config", "--system-prompt", "--append-system-prompt", "--fallback-model", "--setting-sources"},
	"codex":    {"-m", "--model", "-c", "--config", "-a", "--ask-for-approval", "-s", "--sandbox", "-p", "--profile", "-C", "--cd", "--add-dir", "--enable", "--disable", "--local-provider"},
	"grok":     {"--model", "-m", "--add-dir", "--permission-mode", "--settings", "--agent", "--effort", "--profile"},
	"opencode": {"--model", "-m", "--agent", "--variant", "--log-level", "--dir"},
	"agy":      {"--model", "--settings", "--add-dir", "--permission-mode", "--allowed-tools", "--disallowed-tools", "--agent"},
}

// noValueFlags are the options of each CLI that take no value, as far as
// a person starting an interactive session is likely to give them (from
// each CLI's --help; agy's are in agyBoolFlags). A word after one of them
// is not its value.
var noValueFlags = map[string][]string{
	"claude": {"--dangerously-skip-permissions", "--allow-dangerously-skip-permissions", "--verbose", "--ide", "--chrome",
		"--no-chrome", "--bare", "--brief", "--safe-mode", "--strict-mcp-config", "--disable-slash-commands", "--allow-account-switch"},
	"codex": {"--strict-config", "--oss", "--approve-for-me", "--yolo", "--dangerously-bypass-approvals-and-sandbox",
		"--dangerously-bypass-hook-trust", "--search", "--no-alt-screen"},
	"grok": {"--always-approve", "--debug", "--disable-web-search", "--fullscreen", "--minimal", "--no-alt-screen", "--no-memory",
		"--no-plan", "--no-subagents", "--oauth", "--verbatim", "--memory-flush", "--restore-code"},
	"opencode": {"--print-logs"},
}

func takesNoValue(cli, flag string) bool {
	if cli == "agy" {
		name, _, _, ok := agyFlag(flag)
		return ok && name != "c" && name != "continue" && slices.Contains(agyBoolFlags, name)
	}
	if cli == "codex" {
		// An inline override already has its value. Do not replay a
		// following prompt when the agent is brought back.
		if len(flag) > 2 && (flag[:2] == "-a" || flag[:2] == "-s" || flag[:2] == "-c") {
			return true
		}
	}
	return slices.Contains(noValueFlags[cli], flag)
}

// pickAgent is the agent the arguments mean among those that are not
// running: the one named, by its codename or the start of it; with no
// name, the only one of this directory.
func pickAgent(args []string, known []agentRecord) (agentRecord, error) {
	if len(args) > 1 {
		return agentRecord{}, errors.New(i18n.T("name one session; agcrew ls -a lists the ones that can be started"))
	}
	if len(args) == 0 {
		cwd, _ := workingDir()
		here := slices.DeleteFunc(slices.Clone(known), func(r agentRecord) bool { return r.Directory != cwd })
		if len(here) == 1 {
			return here[0], nil
		}
		return agentRecord{}, errors.New(i18n.T("say which session: agcrew ls -a lists the ones that can be started"))
	}
	want := args[0]
	for _, match := range []func(agentRecord) bool{
		func(r agentRecord) bool { return r.Codename == want },
		func(r agentRecord) bool { return strings.HasPrefix(r.Codename, want) },
	} {
		var found []agentRecord
		for _, r := range known {
			if match(r) {
				found = append(found, r)
			}
		}
		switch len(found) {
		case 0:
		case 1:
			return found[0], nil
		default:
			return agentRecord{}, i18n.Errorf("more than one session matches %s; agcrew ls -a lists them", want)
		}
	}
	return agentRecord{}, notKnown{i18n.Errorf("no session is called %s; agcrew ls -a lists them", want)}
}

// notKnown is the error for a name no agent was online under.
type notKnown struct{ error }

// The launcher checks these again against the actual exchange before
// handing an existing conversation to the CLI. Never pass a login token
// through the holder's command line.
const (
	headlessWakeEnv = "AGENTCREW_HEADLESS_WAKE"
	wakeServerEnv   = "AGENTCREW_WAKE_SERVER"
	wakeOwnerEnv    = "AGENTCREW_WAKE_OWNER"
	wakeNameEnv     = "AGENTCREW_WAKE_NAME"
)

var wakeTarget agentRecord
var headlessWake bool

func loginMismatch() error {
	return errors.New(i18n.T("the current login does not match the saved session"))
}

func (r agentRecord) matches(cfg config.Config) bool {
	return r.ServerURL == cfg.ServerURL && r.OwnerID != "" && r.OwnerID == cfg.KnownOwner()
}

func wake(r agentRecord, headless bool) (detach.Info, error) {
	cfg, err := config.Require()
	if err != nil {
		return detach.Info{}, err
	}
	if !r.matches(cfg) {
		return detach.Info{}, loginMismatch()
	}
	if info, err := os.Stat(r.Directory); err != nil || !info.IsDir() {
		return detach.Info{}, i18n.Errorf("the directory %s is working in is gone: %s", r.Codename, r.Directory)
	}
	if headless && r.CLI == "codex" {
		var current sessionRecord
		if config.ReadJSON(hashed("keys", r.SessionKey), &current) == nil && codexWriterBusy(current.ClaudeSessionID) {
			return detach.Info{}, codexBusyError()
		}
	}
	args := append(launchOptions(r.CLI, r.Options), "--continue")
	env := []string{
		wakeServerEnv + "=" + r.ServerURL, wakeOwnerEnv + "=" + r.OwnerID, wakeNameEnv + "=" + r.Codename,
	}
	if headless {
		env = append(env, headlessWakeEnv+"=1")
	}
	return startHolder(r.Codename, r.CLI, r.SessionKey, args, r.Directory, env, headless)
}

// How long a session that was started without a terminal gets to come
// online before it is reported as waiting for something.
const onlineWait = 45 * time.Second

// settleWait is how long a session that came online is watched for ending
// again, before it is said to be back.
var settleWait = 3 * time.Second

// awaitOnline waits until the held session's bridge is connected to the
// chat. It reports false when the session has not got there in time, and
// an error when it ended instead.
func awaitOnline(held detach.Info, wait time.Duration) (detach.Info, bool, error) {
	for deadline := time.Now().Add(wait); ; {
		latest, err := detach.Query(held.Socket)
		if err != nil || latest.PID != held.PID || latest.SessionKey != held.SessionKey {
			return held, false, holderFailure(held.Name)
		}
		if held = latest; held.Online {
			// Online is the bridge; the CLI beside it may still find that
			// it cannot open the conversation, and end.
			time.Sleep(settleWait)
			next, err := detach.Query(held.Socket)
			if err != nil || next.PID != held.PID || next.SessionKey != held.SessionKey {
				return held, false, holderFailure(held.Name)
			}
			if next.Online {
				return next, true, nil
			}
			held = next
		}
		if time.Now().After(deadline) {
			return held, false, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Even a local service log may be more widely readable than the
// terminal log. Keep the captured output in its private file.
func holderFailure(name string) error {
	path := filepath.Join(terminalsDir(), name+".log")
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		return i18n.Errorf("the session could not be started: see %s", path)
	}
	return errors.New(i18n.T("the session ended as soon as it started"))
}

// startable is the known agent the arguments mean, checked not to be
// running already.
func startable(args []string) (agentRecord, error) {
	cfg, err := config.Require()
	if err != nil {
		return agentRecord{}, err
	}
	r, err := pickAgent(args, knownAgents(cfg.ServerURL, cfg.KnownOwner()))
	if err != nil {
		return agentRecord{}, err
	}
	if _, held := r.heldAs(detach.List(terminalsDir())); held {
		return agentRecord{}, i18n.Errorf("%[1]s is running already; agcrew attach %[1]s shows it", r.Codename)
	}
	if r.alive() {
		return agentRecord{}, i18n.Errorf("%s is running already, on the terminal it was started in", r.Codename)
	}
	return r, nil
}

// cmdStart brings a session that has ended back online without showing it
// anywhere: agcrew start [name].
func cmdStart(args []string) error {
	if !pty.Supported {
		return errors.New(i18n.T("on this system a session runs on the terminal it is started in; start it there with its launcher and --continue"))
	}
	r, err := startable(args)
	if err != nil {
		return err
	}
	online, fresh, err := bringBack(r)
	switch {
	case err != nil:
		return err
	case !online:
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: %[1]s was started but is not online yet. It may be waiting for an answer: agcrew attach %[1]s shows it\n", r.Codename))
	case fresh:
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: %[1]s is online again, in a new conversation: the one it was on could not be opened. To see it: agcrew attach %[1]s\n", r.Codename))
	default:
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: %[1]s is online again. To see it: agcrew attach %[1]s\n", r.Codename))
	}
	return nil
}

// A disappearing socket, including an explicit stop, is never evidence
// that the conversation is missing. Only the CLI can confirm that.
func bringBack(r agentRecord) (online, fresh bool, err error) {
	held, err := wake(r, true)
	if err != nil {
		return false, false, err
	}
	held, online, err = awaitOnline(held, onlineWait)
	return online, held.Fresh, err
}
