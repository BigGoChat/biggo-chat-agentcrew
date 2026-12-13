package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/codex"
)

// Never start, stop or unlock a managed daemon. Only use versions for
// which the MCP metadata and turn events have been tested together.
func sharedCodexSocket(bin, id string) string {
	if headlessWake || os.Getenv("AGENTCREW_CODEX_SHARED") != "1" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, bin, "app-server", "daemon", "version").Output()
	var info struct{ Status, SocketPath, AppServerVersion string }
	if err != nil || json.Unmarshal(raw, &info) != nil || info.Status != "running" || (info.AppServerVersion != "0.177.3" && info.AppServerVersion != "0.177.4") {
		return ""
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		dir, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		home = filepath.Join(dir, ".codex")
	}
	expected, err := filepath.Abs(filepath.Join(home, "app-server-control", "app-server-control.sock"))
	if err != nil || info.SocketPath != expected {
		return ""
	}
	if id != "" && codexWriterBusy(id) {
		c, err := codex.Dial(ctx, expected, nil, nil)
		if err != nil {
			return ""
		}
		defer c.Close()
		// A different app-server may own the lock.
		var page struct {
			Data       []string
			NextCursor string
		}
		for {
			params := map[string]string{}
			if page.NextCursor != "" {
				params["cursor"] = page.NextCursor
			}
			raw, err := c.Call(ctx, "thread/loaded/list", params)
			page.NextCursor = ""
			if err != nil || json.Unmarshal(raw, &page) != nil {
				return ""
			}
			if slices.Contains(page.Data, id) {
				break
			}
			if page.NextCursor == "" {
				return ""
			}
		}
	}
	return expected
}
