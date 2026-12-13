package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
)

// Codex may keep the writer alive briefly after the last UI closes.
// Probe the existing lock only. Never create or unlink it, and leave the
// final decision to Codex when it opens the thread.
func codexWriterBusy(id string) bool {
	if !uuidPattern.MatchString(id) {
		return false
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		dir, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		home = filepath.Join(dir, ".codex")
	}
	path := filepath.Join(home, "thread-writer-locks", strings.ToLower(id)+".lock")
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	return errors.Is(syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

func codexBusyError() error {
	return errors.New(i18n.T("Codex still has this conversation open. Close it in other apps and retry after Codex releases it."))
}

// Wait before signing in: an unsuccessful resume must not revoke a
// working bridge, change the last session, or trigger a fresh conversation.
func waitForCodexWriter(id string, wait time.Duration, out io.Writer) error {
	if !codexWriterBusy(id) {
		return nil
	}
	if wait <= 0 {
		return codexBusyError()
	}
	fmt.Fprintln(out, i18n.T("agcrew: close this conversation in other windows. It will resume automatically when Codex releases it."))
	start := time.Now()
	shown := -1
	for codexWriterBusy(id) {
		elapsed := time.Since(start)
		left := wait - elapsed
		if left <= 0 {
			fmt.Fprintln(out)
			return errors.New(i18n.T("timed out waiting for Codex. Close this conversation everywhere, then retry the same agcrew command."))
		}
		seconds := int(elapsed / time.Second)
		if seconds != shown {
			// Update one line so reattaching does not replay a page of ticks.
			line := i18n.Tf("Waiting for Codex (%d s). Ctrl-C cancels.", seconds)
			if terminalSock != "" {
				line = i18n.Tf("Waiting for Codex (%d s). Ctrl-\\ waits in the background. Ctrl-C cancels.", seconds)
			}
			fmt.Fprint(out, "\r", line)
			shown = seconds
		}
		time.Sleep(min(left, 500*time.Millisecond))
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, i18n.T("Codex released the conversation. Resuming now."))
	return nil
}
