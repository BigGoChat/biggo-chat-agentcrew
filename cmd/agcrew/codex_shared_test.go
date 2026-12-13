package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSharedCodexRequiresOptInAndKnownDaemon(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("AGENTCREW_CODEX_SHARED", "")
	exe := filepath.Join(home, "codex")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n[ \"$*\" = 'app-server daemon version' ] || exit 1\nprintf '%s' \"$TEST_DAEMON\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "app-server-control", "app-server-control.sock")
	set := func(path, version, status string) {
		data, _ := json.Marshal(map[string]string{"status": status, "socketPath": path, "appServerVersion": version})
		t.Setenv("TEST_DAEMON", string(data))
	}
	wasHeadless := headlessWake
	defer func() { headlessWake = wasHeadless }()
	headlessWake = false
	set(want, "0.177.4", "running")
	if sharedCodexSocket(exe, idB) != "" {
		t.Fatal("shared by default")
	}
	t.Setenv("AGENTCREW_CODEX_SHARED", "1")
	if got := sharedCodexSocket(exe, idB); got != want {
		t.Fatalf("socket %q", got)
	}
	headlessWake = true
	if sharedCodexSocket(exe, idB) != "" {
		t.Fatal("shared on unattended wake")
	}
	headlessWake = false
	for _, v := range [][3]string{{want, "0.177.4", "stopped"}, {want, "unknown", "running"}, {want + ".other", "0.177.3", "running"}} {
		set(v[0], v[1], v[2])
		if sharedCodexSocket(exe, idB) != "" {
			t.Fatal(v)
		}
	}
	holdCodexWriter(t, idB)
	set(filepath.Join(os.Getenv("CODEX_HOME"), "app-server-control", "app-server-control.sock"), "0.177.3", "running")
	if sharedCodexSocket(exe, idB) != "" {
		t.Fatal("skipped another writer")
	}
}

func TestCodexAsksWithdrawnOnSwitch(t *testing.T) {
	a := &codexAsks{open: map[string]context.CancelFunc{}, changes: map[string]string{}}
	a.reset("a")
	cancelled := false
	a.add("1", func() { cancelled = true })
	a.notified("serverRequest/resolved", json.RawMessage(`{"threadId":"b","requestId":1}`))
	if cancelled {
		t.Fatal("foreign resolution")
	}
	a.notified("item/started", json.RawMessage(`{"threadId":"a","item":{"type":"fileChange","id":"x"}}`))
	if len(a.changes) != 1 {
		t.Fatal("missing change")
	}
	a.reset("b")
	a.notified("item/started", json.RawMessage(`{"threadId":"a","item":{"type":"fileChange","id":"x"}}`))
	if !cancelled || len(a.changes) != 0 || len(a.open) != 0 {
		t.Fatal("stale requests")
	}
}
