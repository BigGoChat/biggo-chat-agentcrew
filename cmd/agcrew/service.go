package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/master"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/pty"
)

// The AgentMaster as a service of the account: started by the system's
// service manager when the computer starts (systemd, given lingering) or
// when the person logs in (launchd), and started again if it fails.

const (
	// serviceEnv is set by the service manager for the AgentMaster it
	// starts.
	serviceEnv   = "AGENTCREW_MASTER_SERVICE"
	serviceUnit  = "agentcrew-master.service"
	serviceLabel = "one.bgo.agentcrew.master"
)

// carriedEnv is what the service is given of the environment it was set up
// from. A service manager starts its services with a bare environment, in
// which the CLIs are not found (they are installed under the home
// directory), and the sessions the AgentMaster starts get what it has.
// No credentials: the sessions sign in with the saved login.
var carriedEnv = []string{
	"PATH", "LANG", "LANGUAGE", "LC_ALL", "LC_MESSAGES", i18n.Variable,
	"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME",
	"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy",
	maxSessionsEnv, masterNameEnv, "AGENTCREW_REPORT_IPS", "AGENTCREW_REPORT_CWD",
	"AGENTCREW_CLAUDE_BIN", "AGENTCREW_CODEX_BIN", "AGENTCREW_GROK_BIN", "AGENTCREW_OPENCODE_BIN", "AGENTCREW_AGY_BIN",
}

func carried() [][2]string {
	var env [][2]string
	for _, name := range carriedEnv {
		if value, ok := os.LookupEnv(name); ok && value != "" {
			switch strings.ToUpper(name) {
			case "HTTP_PROXY", "HTTPS_PROXY":
				// Persist only plain endpoints. A URL can carry credentials even
				// when the scheme is omitted.
				endpoint := value
				if !strings.Contains(endpoint, "://") {
					endpoint = "http://" + endpoint
				}
				u, err := url.Parse(endpoint)
				if err != nil || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
					continue
				}
			}
			env = append(env, [2]string{name, value})
		}
	}
	return env
}

// serviceFile is where the service is described: systemd looks in the
// home directory's .config whatever this shell's XDG_CONFIG_HOME says.
func serviceFile() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "linux":
		return filepath.Join(home, ".config", "systemd", "user", serviceUnit), nil
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", serviceLabel+".plist"), nil
	}
	return "", errors.New(i18n.T("starting the AgentMaster by itself is supported on Linux (systemd) and macOS"))
}

// systemdQuote quotes a word of a unit file: % and $ would be expanded.
func systemdQuote(s string) string {
	s = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$").Replace(s)
	return `"` + s + `"`
}

func systemdUnit(exe string, env [][2]string) string {
	var b strings.Builder
	b.WriteString("# Written by agcrew master enable; agcrew master disable removes it.\n")
	b.WriteString("[Unit]\nDescription=agentcrew AgentMaster: brings ended agent sessions back\n\n[Service]\n")
	fmt.Fprintf(&b, "ExecStart=%s master\n", systemdQuote(exe))
	fmt.Fprintf(&b, "Environment=%s\n", systemdQuote(serviceEnv+"=1"))
	for _, kv := range env {
		fmt.Fprintf(&b, "Environment=%s\n", systemdQuote(kv[0]+"="+kv[1]))
	}
	b.WriteString("Restart=on-failure\nRestartSec=10\n")
	// The sessions it starts are its children, and they are not to end
	// when it is stopped or restarted.
	b.WriteString("KillMode=process\n\n[Install]\nWantedBy=default.target\n")
	return b.String()
}

func plistEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func launchdPlist(exe string, env [][2]string, logPath string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Written by agcrew master enable; agcrew master disable removes it. -->
<plist version="1.0">
<dict>
	<key>Label</key><string>` + serviceLabel + `</string>
	<key>ProgramArguments</key><array><string>` + plistEscape(exe) + `</string><string>master</string></array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>` + serviceEnv + `</key><string>1</string>
`)
	for _, kv := range env {
		fmt.Fprintf(&b, "\t\t<key>%s</key><string>%s</string>\n", plistEscape(kv[0]), plistEscape(kv[1]))
	}
	b.WriteString(`	</dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
	<key>ThrottleInterval</key><integer>10</integer>
	<key>AbandonProcessGroup</key><true/>
	<key>ProcessType</key><string>Background</string>
	<key>StandardOutPath</key><string>` + plistEscape(logPath) + `</string>
	<key>StandardErrorPath</key><string>` + plistEscape(logPath) + `</string>
</dict>
</plist>
`)
	return b.String()
}

func masterLog() string { return filepath.Join(config.StateDir(), "master.log") }

// manage runs the service manager and says what it said when it fails.
func manage(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		if text := strings.TrimSpace(string(out)); text != "" {
			return fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), text)
		}
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func launchdDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

// runningMaster is the AgentMaster that answers, if one does.
func runningMaster() (master.Reply, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reply, err := master.Ask(ctx, masterSock(), master.Request{Do: master.DoStatus})
	return reply, err == nil
}

// enableMaster has the service manager start the AgentMaster now and from
// now on. Run again, it takes the environment and the executable anew and
// restarts the service on them.
func enableMaster() error {
	if !pty.Supported {
		return errors.New(i18n.T("on this system a session runs on the terminal it is started in, so there is nothing an AgentMaster could start"))
	}
	file, err := serviceFile()
	if err != nil {
		return err
	}
	if reply, ok := runningMaster(); ok && !reply.Service {
		return i18n.Errorf("an AgentMaster is running in a terminal (process %d); end it with Ctrl-C first, then run this again", reply.PID)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(config.StateDir(), 0o700); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "linux":
		if err := os.WriteFile(file, []byte(systemdUnit(exe, carried())), 0o644); err != nil {
			return err
		}
		for _, args := range [][]string{{"daemon-reload"}, {"enable", serviceUnit}, {"restart", serviceUnit}} {
			if err := manage("systemctl", append([]string{"--user"}, args...)...); err != nil {
				return err
			}
		}
	case "darwin":
		// A service that is loaded is not read again; unload it first.
		if err := unloadMaster(); err != nil {
			return err
		}
		if err := os.WriteFile(file, []byte(launchdPlist(exe, carried(), masterLog())), 0o644); err != nil {
			return err
		}
		if err := manage("launchctl", "bootstrap", launchdDomain(), file); err != nil {
			return err
		}
	}

	reply, ok := awaitMaster(true, 15*time.Second)
	if !ok {
		return i18n.Errorf("the AgentMaster was set up to start by itself but is not answering; %s says why", masterLogHint())
	}
	if runtime.GOOS == "linux" && !lingering() {
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: the AgentMaster is running (process %d) and starts by itself when you log in; it ends when you log out. For it to start with the computer instead, run: loginctl enable-linger\n", reply.PID))
	} else if runtime.GOOS == "linux" {
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: the AgentMaster is running (process %d) and starts by itself when the computer starts\n", reply.PID))
	} else {
		fmt.Fprint(os.Stderr, i18n.Tf("agcrew: the AgentMaster is running (process %d) and starts by itself when you log in\n", reply.PID))
	}
	fmt.Fprint(os.Stderr, i18n.Tf("agcrew: it finds the CLIs on the PATH this was run with; after installing a CLI elsewhere, run agcrew master enable again. Its log: %s\n", masterLogHint()))
	return nil
}

// awaitMaster waits for an AgentMaster to answer, or with running false
// for none to.
func awaitMaster(running bool, wait time.Duration) (master.Reply, bool) {
	for deadline := time.Now().Add(wait); ; time.Sleep(200 * time.Millisecond) {
		ctx, cancel := context.WithTimeout(context.Background(), min(5*time.Second, max(time.Millisecond, time.Until(deadline))))
		reply, err := master.Ask(ctx, masterSock(), master.Request{Do: master.DoStatus})
		cancel()
		if (running && err == nil && reply.Service) || (!running && errors.Is(err, master.ErrNotRunning) && master.Stopped(masterSock())) {
			return reply, true
		}
		if time.Now().After(deadline) {
			return reply, false
		}
	}
}

func masterLogHint() string {
	if runtime.GOOS == "linux" {
		return "journalctl --user -u " + serviceUnit
	}
	return masterLog()
}

// lingering reports whether this account's services run from the time the
// computer starts, rather than from when its user logs in.
func lingering() bool {
	me, err := user.Current()
	if err != nil {
		return false
	}
	out, err := exec.Command("loginctl", "show-user", me.Username, "-p", "Linger", "--value").Output()
	return err == nil && strings.TrimSpace(string(out)) == "yes"
}

// A failed bootout is harmless only if launchd confirms the service
// was not loaded. Missing domains and permission errors must surface.
func unloadMaster() error {
	target := launchdDomain() + "/" + serviceLabel
	err := manage("launchctl", "bootout", target)
	if err != nil {
		out, check := exec.Command("launchctl", "print", target).CombinedOutput()
		if check != nil && strings.Contains(string(out), "Could not find service") {
			return nil
		}
	}
	return err
}

// disableMaster stops the service and has it no longer start by itself.
// The sessions it started keep running.
func disableMaster() error {
	file, err := serviceFile()
	if err != nil {
		return err
	}
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		return errors.New(i18n.T("the AgentMaster is not set up to start by itself"))
	}
	switch runtime.GOOS {
	case "linux":
		if err := manage("systemctl", "--user", "disable", "--now", serviceUnit); err != nil {
			return err
		}
	case "darwin":
		if err := unloadMaster(); err != nil {
			return err
		}
	}
	if _, ok := awaitMaster(false, 10*time.Second); !ok {
		return errors.New(i18n.T("could not confirm that AgentMaster stopped; the service file was kept"))
	}
	if err := os.Remove(file); err != nil {
		return err
	}
	if runtime.GOOS == "linux" {
		if err := manage("systemctl", "--user", "daemon-reload"); err != nil {
			return err
		}
	}
	fmt.Fprint(os.Stderr, i18n.T("agcrew: the AgentMaster has ended and no longer starts by itself. The sessions it started keep running\n"))
	return nil
}

// serviceSetUp reports whether the AgentMaster is set up to start by
// itself.
func serviceSetUp() bool {
	file, err := serviceFile()
	if err != nil {
		return false
	}
	_, err = os.Stat(file)
	return err == nil
}

// restartService has the service run the executable that is installed
// now; agcrew update calls it. The sessions it started keep running.
func restartService() error {
	switch runtime.GOOS {
	case "linux":
		return manage("systemctl", "--user", "restart", serviceUnit)
	case "darwin":
		return manage("launchctl", "kickstart", "-k", launchdDomain()+"/"+serviceLabel)
	}
	return nil
}
