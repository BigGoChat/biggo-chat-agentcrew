package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/detach"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/pty"
)

// A launcher started on a terminal does not run its session there. It
// starts a process of its own that holds the session on a pseudo-terminal
// (agcrew hold, which runs the launcher again inside it), and shows that
// on the terminal. Closing the terminal then ends the view and not the
// session: the agent stays online, and agcrew attach shows it again, from
// any terminal on the machine.
const (
	// terminalSockEnv is, for the launcher inside, the socket of the
	// process that holds its terminal.
	terminalSockEnv = "AGENTCREW_TERMINAL_SOCK"
	// noDetachEnv ties the session to the terminal it was started in.
	noDetachEnv    = "AGENTCREW_NO_DETACH"
	holderLoginEnv = "AGENTCREW_HOLDER_LOGIN"
)

// terminalSock is the value of terminalSockEnv this launcher was started
// with. It is taken out of the environment at once: what the CLI starts,
// another launcher included, is not the session this terminal is for.
var terminalSock string

func terminalsDir() string { return filepath.Join(config.StateDir(), "terminals") }

// detachable reports whether this launcher is to hand its session to a
// process that holds it. Not when it is the one inside already, and not
// without a terminal: a script that runs a launcher waits for it to end.
// Nor on a system this was not written for, where the session runs on the
// terminal as it always did.
func detachable() bool {
	return pty.Supported && terminalSock == "" && os.Getenv(noDetachEnv) == "" && pty.IsTerminal(os.Stdin) && pty.IsTerminal(os.Stdout)
}

// reportCodename tells the process that holds this session's terminal
// which agent the session is, so that it can be asked for by that name.
func reportCodename(codename string) {
	if terminalSock != "" {
		_ = detach.SetCodename(terminalSock, codename)
	}
}

func reportConnection(online bool) {
	if terminalSock != "" {
		_ = detach.ReportConnection(terminalSock, online, false)
	}
}

// workingDir is the directory this process works in, by its real path: a
// session is found again by its directory, and the same directory can be
// reached by more than one path (on macOS /tmp is one of two).
func workingDir() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		return real, nil
	}
	return cwd, nil
}

// continues reports whether the arguments ask for the session this
// directory already has.
func continues(cli string, args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		// Codex uses -c for config overrides, including permissions.
		if a == "--continue" || (cli != "codex" && a == "-c") || (cli == "agy" && agyHas([]string{a}, "continue", "c")) {
			return true
		}
	}
	return false
}

// Resolve the same aliases and selectors as the launcher, before choosing
// a terminal. A running session may not have a conversation ID yet.
func targetKey(cli string, args []string) (key string, err error) {
	switch cli {
	case "claude":
		key, _, err = sessionArgs(args)
	case "codex":
		key, _, err = codexSessionArgs(args)
	case "grok":
		key, _, _, err = grokSessionArgs(args)
	case "opencode":
		key, _, _, _, err = opencodeSessionArgs(args)
	case "agy":
		key, _, _, err = agySessionArgs(args)
	}
	if err != nil && continues(cli, args) {
		if last, ok := lastSession(); ok {
			key = last.SessionKey
		}
	}
	return
}

func lockSession(key string) (*os.File, error) {
	path := strings.TrimSuffix(hashed("locks", key), ".json") + ".lock"
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, errors.New(i18n.T("this session is already starting or running"))
	}
	return file, nil
}

func heldByKey(held []detach.Info, key string) (detach.Info, bool) {
	for _, h := range held {
		if key != "" && h.SessionKey == key {
			return h, true
		}
	}
	return detach.Info{}, false
}

// Before sign-in only the login that started a holder may see it.
// After sign-in a replacement token for the same owner works as well.
func visibleHeld() []detach.Info {
	cfg, err := config.Require()
	if err != nil {
		return nil
	}
	owner, login := cfg.KnownOwner(), cfg.LoginID()
	return slices.DeleteFunc(detach.List(terminalsDir()), func(h detach.Info) bool {
		if h.LoginID == login {
			return false
		}
		var r agentRecord
		if owner == "" || h.SessionKey == "" || config.ReadJSON(agentPath(cfg.ServerURL, owner, h.SessionKey), &r) != nil {
			return true
		}
		return r.OwnerID != owner || r.ServerURL != cfg.ServerURL || r.Codename != h.Codename || r.SessionKey != h.SessionKey
	})
}

func cmdHeld(cli string, args []string) (int, error) {
	key, err := targetKey(cli, args)
	if held, ok := heldByKey(visibleHeld(), key); ok {
		if held.CLI != cli {
			return 1, loginMismatch()
		}
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: %s is still running, so it is shown here and not started a second time\n", held.Label()))
		return attachTo(held), nil
	}
	if err != nil {
		return 1, err
	}
	info, err := startHolder(workName()+"-"+cli, cli, key, args, "", nil, false)
	if err != nil {
		return 1, err
	}
	fmt.Fprint(os.Stderr, i18n.T("agcrew: this session keeps running when this terminal is closed. Ctrl-\\ leaves it too; `agcrew attach` brings it back, quitting the CLI ends it.\n"))
	return attachTo(info), nil
}

// startHolder starts the process that holds a session (agcrew hold) and
// returns once it answers at its socket. The launcher inside runs in dir
// ("" for this directory) with env added to its environment. With
// headless set the session starts without waiting for a terminal.
func startHolder(base, cli, key string, args []string, dir string, env []string, headless bool) (detach.Info, error) {
	// Serialize name selection through the child's first socket response.
	// The directory lock is released even if the parent exits unexpectedly.
	if err := os.MkdirAll(terminalsDir(), 0700); err != nil {
		return detach.Info{}, err
	}
	lock, err := os.Open(terminalsDir())
	if err != nil {
		return detach.Info{}, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return detach.Info{}, err
	}
	if _, ok := heldByKey(detach.List(terminalsDir()), key); ok {
		return detach.Info{}, errors.New(i18n.T("this session is already starting or running"))
	}
	name, err := terminalName(terminalsDir(), base)
	if err != nil {
		return detach.Info{}, err
	}
	env = append(env, resumeKeyEnv+"="+key)

	socket := filepath.Join(terminalsDir(), name+".sock")
	self, err := os.Executable()
	if err != nil {
		return detach.Info{}, err
	}
	// What the holding process has to say goes to a file: it has no
	// terminal, and this one may be gone when it says it.
	logPath := filepath.Join(terminalsDir(), name+".log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return detach.Info{}, err
	}
	hold := []string{"hold"}
	if headless {
		hold = append(hold, noTerminalFlag)
	}
	holder := exec.Command(self, append(append(hold, name, cli), args...)...)
	holder.Dir = dir
	holder.Env = append(os.Environ(), env...)
	holder.Stdout, holder.Stderr = logFile, logFile
	// A session of its own, so that closing this terminal is not a signal
	// to it.
	holder.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = holder.Start()
	logFile.Close()
	if err != nil {
		return detach.Info{}, err
	}
	gone := make(chan struct{})
	go func() {
		_ = holder.Wait()
		close(gone)
	}()
	for deadline := time.Now().Add(10 * time.Second); ; {
		if info, err := detach.Query(socket); err == nil && info.PID == holder.Process.Pid && info.SessionKey == key {
			return info, nil
		}
		select {
		case <-gone:
			return detach.Info{}, holderFailure(name)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return detach.Info{}, i18n.Errorf("the session could not be started: see %s", logPath)
		}
	}
}

// What a session's name is made of, and what is not: a run of anything
// else (and of dashes) becomes one dash.
var (
	terminalNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	unsafeInName        = regexp.MustCompile(`[^A-Za-z0-9._]+`)
)

// terminalName is a name no session in the directory is held under,
// starting from base.
func terminalName(dir, base string) (string, error) {
	base = strings.Trim(unsafeInName.ReplaceAllString(base, "-"), "-.")
	if base == "" {
		base = "session"
	}
	// A socket's address has room for about a hundred bytes, and the name
	// may get a number after it.
	room := 100 - len(dir) - len("/.sock") - 4
	if room < 8 {
		return "", i18n.Errorf("the path of the state directory is too long to put a socket in: %s", dir)
	}
	if len(base) > room {
		base = base[:room]
	}
	for n := 1; n < 1000; n++ {
		name := base
		if n > 1 {
			name += "-" + strconv.Itoa(n)
		}
		_, err := detach.Query(filepath.Join(dir, name+".sock"))
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return name, nil
		}
	}
	return "", i18n.Errorf("too many sessions are running under the name %s", base)
}

// noTerminalFlag has agcrew hold start the session at once, without the
// terminal that a launcher brings: nobody is there to show it to.
const noTerminalFlag = "--no-terminal"

// cmdHold is the process that holds a session: agcrew hold
// [--no-terminal] <name> <cli> [args]. It is started by a launcher or by
// agcrew start, not by hand.
func cmdHold(args []string) (int, error) {
	firstAttach, headless := 15*time.Second, false
	if len(args) > 0 && args[0] == noTerminalFlag {
		firstAttach, headless, args = 0, true, args[1:]
	}
	if len(args) < 2 {
		return 2, errors.New("usage: agcrew hold <name> <cli> [args]")
	}
	name, cli := args[0], args[1]
	if _, ok := launchers[cli]; !ok || !terminalNamePattern.MatchString(name) {
		return 2, errors.New("usage: agcrew hold <name> <cli> [args]")
	}
	dir := terminalsDir()
	socket := filepath.Join(dir, name+".sock")
	self, err := os.Executable()
	if err != nil {
		return 1, err
	}
	cwd, err := workingDir()
	if err != nil {
		return 1, err
	}
	cfg, err := config.Require()
	if err != nil {
		return 1, err
	}
	launch := exec.Command(self, args[1:]...)
	launch.Env = append(os.Environ(), terminalSockEnv+"="+socket, holderLoginEnv+"="+cfg.LoginID())
	var answer func([]byte) []byte
	if headless {
		answer = answerer(startupQuestions[cli])
	}

	// There is no terminal to hang up on this process; whatever sends it
	// that signal does not mean the session.
	signal.Ignore(syscall.SIGHUP)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	code, err := detach.Serve(ctx, detach.Options{
		Socket:      socket,
		Command:     launch,
		Info:        detach.Info{Name: name, CLI: cli, Dir: cwd, LoginID: cfg.LoginID(), SessionKey: os.Getenv(resumeKeyEnv)},
		FirstAttach: firstAttach,
		Answer:      answer,
		// Into the log: it is the only place left that says why a session
		// nobody was looking at has ended.
		Unseen: func(output []byte) {
			if text := plainText(output); text != "" {
				fmt.Fprintln(os.Stderr, text)
			}
		},
	})
	logPath := filepath.Join(dir, name+".log")
	if err != nil {
		// Into the log as well: whoever started this may be gone.
		fmt.Fprintln(os.Stderr, "agcrew:", err)
	} else if said, statErr := os.Stat(logPath); statErr == nil && said.Size() == 0 {
		_ = os.Remove(logPath)
	}
	return code, err
}

// What a terminal is told that is not text: escape sequences, and the
// control characters other than a new line.
var (
	escapeSequence = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[PX^_][^\x1b]*\x1b\\|\x1b[ -/]*[0-~]`)
	controlChar    = regexp.MustCompile(`[\x00-\x09\x0b-\x1f\x7f]`)
	blankLines     = regexp.MustCompile(`\n\s*\n+`)
	// What a full-screen program draws its frames with.
	drawing = regexp.MustCompile(`[\x{2500}-\x{259F}\x{2800}-\x{28FF}]+`)
)

// plainText is what a session wrote to its terminal, as lines a person
// can read in a log.
func plainText(output []byte) string {
	text := strings.ReplaceAll(string(output), "\r\n", "\n")
	text = escapeSequence.ReplaceAllString(text, "")
	text = controlChar.ReplaceAllString(text, "")
	text = drawing.ReplaceAllString(text, " ")
	return strings.TrimSpace(blankLines.ReplaceAllString(text, "\n"))
}

// attachTo shows a held session on this terminal until the session ends
// or the person leaves it, and returns the exit code to leave with.
func attachTo(held detach.Info) int {
	outcome, code, err := detach.Attach(held.Socket, os.Stdin, os.Stdout)
	if outcome == detach.Exited {
		return code
	}
	// The session may have come online, and got its codename, since.
	if latest, queryErr := detach.Query(held.Socket); queryErr == nil {
		held = latest
	}
	switch outcome {
	case detach.Detached:
		// A local build may be newer than the installed agcrew on PATH.
		command := "agcrew"
		if strings.ContainsRune(os.Args[0], filepath.Separator) {
			command = shellQuote(os.Args[0])
		}
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: %[1]s keeps running. To return, run %[2]s attach %[1]s\n", held.Label(), command))
		return 0
	case detach.Taken:
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: %s is now shown on another terminal\n", held.Label()))
		return 0
	}
	// The screen is as the program left it; below it, on a line of its own.
	fmt.Fprint(os.Stderr, "\r\n", i18n.Tf("agcrew: the connection to %s was lost: %v\n", held.Label(), err))
	return 1
}

// pickHeld is the running session the arguments mean: the one named, by
// its codename or the start of it; with no name, the one running in this
// directory, or (when anywhere is set) the only one there is.
func pickHeld(args []string, anywhere bool) (detach.Info, error) {
	if len(args) > 1 {
		return detach.Info{}, errors.New(i18n.T("name one session; agcrew ls lists the ones that are running"))
	}
	held := visibleHeld()
	if len(held) == 0 {
		return detach.Info{}, errors.New(i18n.T("no session is running"))
	}
	if len(args) == 1 {
		want := args[0]
		for _, match := range []func(detach.Info) bool{
			func(h detach.Info) bool { return h.Codename == want || h.Name == want },
			func(h detach.Info) bool { return strings.HasPrefix(h.Label(), want) || strings.HasPrefix(h.Name, want) },
		} {
			var found []detach.Info
			for _, h := range held {
				if match(h) {
					found = append(found, h)
				}
			}
			switch len(found) {
			case 0:
			case 1:
				return found[0], nil
			default:
				return detach.Info{}, i18n.Errorf("more than one running session matches %s; agcrew ls lists them", want)
			}
		}
		return detach.Info{}, i18n.Errorf("no running session is called %s; agcrew ls lists them", want)
	}
	cwd, _ := workingDir()
	here := slices.DeleteFunc(slices.Clone(held), func(h detach.Info) bool { return h.Dir != cwd })
	switch {
	case len(here) == 1:
		return here[0], nil
	case len(here) == 0 && len(held) == 1 && anywhere:
		return held[0], nil
	}
	return detach.Info{}, errors.New(i18n.T("say which session: agcrew ls lists the ones that are running"))
}

func cmdAttach(args []string) (int, error) {
	if !pty.Supported {
		return 1, errors.New(i18n.T("on this system a session stays on the terminal it was started in; there is none to attach to"))
	}
	if !pty.IsTerminal(os.Stdin) || !pty.IsTerminal(os.Stdout) {
		return 1, errors.New(i18n.T("agcrew attach shows a session on a terminal, and this is not one"))
	}
	held, err := pickHeld(args, true)
	if err != nil {
		if len(args) != 1 {
			return 1, err
		}
		// Not running: one that was online from here before is started
		// again, on this terminal.
		r, startErr := startable(args)
		if startErr != nil {
			if _, known := startErr.(notKnown); known {
				return 1, err
			}
			return 1, startErr
		}
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: %s was not running; starting it again\n", r.Codename))
		if held, err = wake(r, false); err != nil {
			return 1, err
		}
	}
	return attachTo(held), nil
}

// cmdLs lists the running sessions; with -a also the ones that have
// ended and can be started again. With -q it prints their names and
// nothing else, one to a line: what the shell completes a name from.
func cmdLs(args []string) error {
	quiet, all := false, false
	for _, a := range args {
		switch a {
		case "-q":
			quiet = true
		case "-a", "--all":
			all = true
		case "-aq", "-qa":
			quiet, all = true, true
		default:
			return i18n.Errorf("unknown argument: %s", a)
		}
	}
	held := visibleHeld()
	var ended, elsewhere []agentRecord
	if all {
		if cfg, err := config.Load(); err == nil {
			for _, r := range knownAgents(cfg.ServerURL, cfg.KnownOwner()) {
				if _, running := r.heldAs(held); running {
					continue
				}
				if r.alive() {
					elsewhere = append(elsewhere, r)
				} else {
					ended = append(ended, r)
				}
			}
		}
	}
	if quiet {
		for _, h := range held {
			fmt.Println(h.Label())
		}
		for _, r := range ended {
			fmt.Println(r.Codename)
		}
		return nil
	}
	if len(held)+len(ended)+len(elsewhere) == 0 {
		if all {
			fmt.Fprint(os.Stderr, i18n.T("No session is running, and none is known that could be started.\n"))
		} else {
			fmt.Fprint(os.Stderr, i18n.T("No session is running.\n"))
		}
		return nil
	}
	home, _ := os.UserHomeDir()
	short := func(dir string) string {
		if home != "" && (dir == home || strings.HasPrefix(dir, home+string(filepath.Separator))) {
			return "~" + dir[len(home):]
		}
		return dir
	}
	width := 0
	for _, h := range held {
		width = max(width, len(h.Label()))
	}
	for _, r := range slices.Concat(ended, elsewhere) {
		width = max(width, len(r.Codename))
	}
	row := func(label, cli string, at time.Time, dir, note string) {
		line := fmt.Sprintf("%-*s  %-8s  %s  %s", width, label, cli, at.Local().Format("2006-01-02 15:04"), short(dir))
		if note != "" {
			line += "  " + note
		}
		fmt.Println(line)
	}
	for _, h := range held {
		note := ""
		switch {
		case !h.Online:
			note = i18n.T("(not online)")
		case h.Attached:
			note = i18n.T("(on a terminal)")
		}
		row(h.Label(), h.CLI, h.Started, h.Dir, note)
	}
	for _, r := range elsewhere {
		row(r.Codename, r.CLI, r.Online, r.Directory, i18n.T("(on the terminal it was started in)"))
	}
	for _, r := range ended {
		row(r.Codename, r.CLI, r.Online, r.Directory, i18n.T("(ended; agcrew start brings it back)"))
	}
	return nil
}

func cmdStop(args []string) error {
	held, err := pickHeld(args, false)
	if err != nil {
		return err
	}
	if err := detach.Stop(held.Socket); err != nil {
		return err
	}
	fmt.Fprint(os.Stderr, i18n.Tf("agcrew: %s was stopped\n", held.Label()))
	return nil
}

// startupQuestion is a question a CLI stops at when it starts, which is
// answered for the person when the session is started with nobody at its
// terminal. shows is what the screen has to show, compared with all the
// blanks taken out: a full-screen program places its words with cursor
// movements as often as with spaces. It names the choice the cursor is on
// as well, so that keys only confirm what the screen says they confirm.
type startupQuestion struct {
	shows []string
	keys  string
}

// startupQuestions are the questions answered that way, by launcher. They
// are the ones the launcher itself brings about, with the answer the
// person gave every time they started the session at a terminal; a
// question about anything else is left for a person.
var startupQuestions = map[string][]startupQuestion{
	// Asked at every start, because the launcher loads the channel with
	// --dangerously-load-development-channels.
	"claude": {{
		shows: []string{"Loadingdevelopmentchannels", "❯1.Iamusingthisforlocaldevelopment"},
		keys:  "\r",
	}},
}

var blanks = regexp.MustCompile(`\s+`)

// answerer is what a session held without a terminal is answered with:
// each of the questions once, when the screen shows all of it.
func answerer(questions []startupQuestion) func(unseen []byte) []byte {
	if len(questions) == 0 {
		return nil
	}
	answered := make([]bool, len(questions))
	return func(unseen []byte) []byte {
		screen := blanks.ReplaceAllString(plainText(unseen), "")
	next:
		for i, question := range questions {
			if answered[i] {
				continue
			}
			for _, text := range question.shows {
				if !strings.Contains(screen, text) {
					continue next
				}
			}
			answered[i] = true
			return []byte(question.keys)
		}
		return nil
	}
}
