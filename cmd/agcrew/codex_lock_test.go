package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
)

func holdCodexWriter(t *testing.T, id string) *os.File {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	dir := filepath.Join(home, "thread-writer-locks")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, id+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestCodexWriterReleasedAfterClose(t *testing.T) {
	writer := holdCodexWriter(t, idB)
	if !codexWriterBusy(idB) || codexWriterBusy(idA) || codexWriterBusy("../"+idB) {
		t.Fatal("writer check did not match just the requested thread")
	}
	var output strings.Builder
	if err := waitForCodexWriter(idB, 0, &output); err == nil || output.Len() != 0 {
		t.Fatal("a noninteractive resume must refuse a busy thread without a countdown")
	}
	synctest.Test(t, func(t *testing.T) {
		if err := waitForCodexWriter(idB, 90*time.Second, &output); err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("timeout: %v", err)
		}
		if strings.Count(output.String(), "\r") != 90 || !strings.Contains(output.String(), "(0 s)") ||
			!strings.Contains(output.String(), "(89 s)") || strings.Contains(output.String(), "background") || strings.Contains(output.String(), "Resuming now") {
			t.Fatalf("unexpected countdown: %q", output.String())
		}
	})
	if !codexWriterBusy(idB) {
		t.Fatal("probe disturbed the original lock")
	}
	output.Reset()
	before := terminalSock
	terminalSock = "held.sock"
	defer func() { terminalSock = before }()
	synctest.Test(t, func(t *testing.T) {
		time.AfterFunc(1500*time.Millisecond, func() {
			if err := writer.Close(); err != nil {
				t.Error(err)
			}
		})
		if err := waitForCodexWriter(idB, 90*time.Second, &output); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(output.String(), "(1 s)") || !strings.Contains(output.String(), "background") || !strings.Contains(output.String(), "Resuming now") {
			t.Fatalf("missing progress or resume notice: %q", output.String())
		}
	})
	if _, err := os.Stat(writer.Name()); err != nil || codexWriterBusy(idB) {
		t.Fatal("a leftover file without a writer should not block resume")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(writer.Name()), idA+".lock")); !os.IsNotExist(err) {
		t.Fatal("probe created a lock file")
	}
}

func TestCodexBusyResumeBeforeSignIn(t *testing.T) {
	holdCodexWriter(t, idB)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("CODEX_THREAD_ID", idB)
	t.Setenv("AGENTCREW_SERVER_URL", "https://chat.example")
	t.Setenv("AGENTCREW_TOKEN", "test")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTCREW_CODEX_BIN", self)
	t.Chdir(t.TempDir())
	cfg, err := config.Require()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.RememberOwner("owner"); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteJSON(lastSessionPath(), sessionRecord{SessionKey: idA}); err != nil {
		t.Fatal(err)
	}
	recordSession(idA, idB)
	if err := config.WriteJSON(hashed("sessions", cfg.ServerURL+"\n"+idA), map[string]int{"started_at": 1}); err != nil {
		t.Fatal(err)
	}
	if status := codexBridgeStatus(cfg); !strings.Contains(status, "agcrew codex resume "+idB) || !strings.Contains(status, "still has") {
		t.Errorf("missing lock hint: %s", status)
	}
	wasHeadless := headlessWake
	headlessWake = true
	defer func() { headlessWake = wasHeadless }()
	for _, args := range [][]string{{"--continue"}, {"--yolo", "resume", idB}} {
		if err := cmdCodex(args); err == nil || err.Error() != codexBusyError().Error() {
			t.Errorf("locked thread %q: %v", args, err)
		}
	}
	if codexResumeID([]string{"--", "resume", idB}) != "" {
		t.Fatal("prompt interpreted as a resume")
	}
	r := agentRecord{CLI: "codex", SessionKey: idA, Directory: ".", ServerURL: cfg.ServerURL, OwnerID: "owner"}
	if _, err := wake(r, true); err == nil || err.Error() != codexBusyError().Error() {
		t.Errorf("headless wake: %v", err)
	}
}
