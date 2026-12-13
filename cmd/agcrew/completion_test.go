package main

import (
	"strings"
	"testing"
)

func TestCompletionScripts(t *testing.T) {
	for shell := range completionScripts {
		script, err := completionFor(shell, "agcrew")
		if err != nil {
			t.Fatal(err)
		}
		// Every command a person runs; mcp and hook are run by the CLIs.
		for _, command := range []string{"login", "claude", "codex", "grok", "opencode", "agy", "ls", "list", "attach", "start", "stop", "rm", "master", "status", "update", "version", "completion"} {
			if !strings.Contains(script, command) {
				t.Errorf("%s: %s is not completed", shell, command)
			}
		}
		if strings.Contains(script, "{{") {
			t.Errorf("%s: a placeholder is left", shell)
		}
		// Under another name, it completes that name.
		short, _ := completionFor(shell, "ac")
		if !strings.Contains(short, " ac") || strings.Contains(short, "-c agcrew") || strings.Contains(short, "_agcrew_complete agcrew") {
			t.Errorf("%s: not for the name it was run under", shell)
		}
		// The name is evaluated by the shell.
		if odd, _ := completionFor(shell, "x;rm -rf ~"); strings.Contains(odd, "rm -rf") {
			t.Errorf("%s: a name that is not a command name went into the script", shell)
		}
	}
	if _, err := completionFor("powershell", "agcrew"); err == nil {
		t.Error("a shell without a script was accepted")
	}
}
