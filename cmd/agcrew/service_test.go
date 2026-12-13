package main

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTheServiceIsGivenTheCLIsPathButNoCredentials(t *testing.T) {
	t.Setenv("PATH", "/work/u/.local/bin:/usr/bin")
	t.Setenv("AGENTCREW_TOKEN", "secret-token")
	t.Setenv("AGENTCREW_SERVER_URL", "https://chat.example")
	t.Setenv("XDG_STATE_HOME", "")
	env := map[string]string{}
	for _, kv := range carried() {
		env[kv[0]] = kv[1]
	}
	if env["PATH"] != "/work/u/.local/bin:/usr/bin" {
		t.Errorf("PATH = %q", env["PATH"])
	}
	for _, name := range []string{"AGENTCREW_TOKEN", "AGENTCREW_SERVER_URL", "XDG_STATE_HOME"} {
		if _, ok := env[name]; ok {
			t.Errorf("%s is carried", name)
		}
	}
}

func TestTheSystemdUnitKeepsTheSessionsWhenItStops(t *testing.T) {
	unit := systemdUnit("/work/u/my bin/agcrew", [][2]string{{"PATH", "/a:/b"}, {"LANG", `100% "C" $HOME`}})
	for _, want := range []string{
		`ExecStart="/work/u/my bin/agcrew" master`,
		`Environment="AGENTCREW_MASTER_SERVICE=1"`,
		`Environment="PATH=/a:/b"`,
		`Environment="LANG=100%% \"C\" $$HOME"`,
		"Restart=on-failure",
		"KillMode=process",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, want+"\n") {
			t.Errorf("the unit lacks %s:\n%s", want, unit)
		}
	}
}

func TestTheLaunchdJobIsAPropertyList(t *testing.T) {
	plist := launchdPlist("/work/u/bin/agcrew", [][2]string{{"PATH", "/a:/b"}, {"LANG", "a<b&c"}}, "/work/u/state/master.log")
	decoder := xml.NewDecoder(strings.NewReader(plist))
	var text []string
	for {
		token, err := decoder.Token()
		if err != nil {
			if err.Error() != "EOF" {
				t.Fatalf("not well-formed: %v\n%s", err, plist)
			}
			break
		}
		if data, ok := token.(xml.CharData); ok {
			if s := strings.TrimSpace(string(data)); s != "" {
				text = append(text, s)
			}
		}
	}
	joined := strings.Join(text, "|")
	for _, want := range []string{"Label|one.bgo.agentcrew.master", "/work/u/bin/agcrew|master", "AGENTCREW_MASTER_SERVICE|1", "LANG|a<b&c", "AbandonProcessGroup", "StandardErrorPath|/work/u/state/master.log"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the job lacks %s: %s", want, joined)
		}
	}
}

func TestProxyCredentialsAreNotPersisted(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://alex:secret@proxy.example")
	t.Setenv("http_proxy", "alex:secret@proxy.example")
	t.Setenv("https_proxy", "https://proxy.example/?token=secret")
	t.Setenv("HTTPS_PROXY", "http://proxy.example:8080")
	env := carried()
	for _, file := range []string{systemdUnit("agcrew", env), launchdPlist("agcrew", env, "log")} {
		if strings.Contains(file, "secret") || !strings.Contains(file, "proxy.example:8080") {
			t.Fatal("unexpected proxy settings")
		}
	}
}

func TestUnloadMasterChecksLaunchdFailure(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, test := range []struct {
		message string
		ok      bool
	}{{"Could not find service", true}, {"Operation not permitted", false}} {
		if err := os.WriteFile(filepath.Join(dir, "launchctl"), []byte("#!/bin/sh\nif [ \"$1\" = print ]; then echo '"+test.message+"'; fi\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := unloadMaster(); (err == nil) != test.ok {
			t.Fatalf("%s: %v", test.message, err)
		}
	}
}

func TestDisableWaitsForServiceLock(t *testing.T) {
	stateDir(t)
	lock, err := os.OpenFile(masterSock()+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if _, ok := awaitMaster(false, time.Millisecond); ok {
		t.Fatal("accepted a missing socket while the service was running")
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if _, ok := awaitMaster(false, time.Second); !ok {
		t.Fatal("stopped service not recognized")
	}
}
