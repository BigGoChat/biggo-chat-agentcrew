package main

import (
	"slices"
	"testing"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/codex"
)

func TestCodexPermissionArgs(t *testing.T) {
	yolo := codex.Permissions{Sandbox: "danger-full-access", ApprovalPolicy: "never"}
	read := codex.Permissions{Sandbox: "read-only", ApprovalPolicy: "on-request"}
	for _, c := range []struct {
		args, ui []string
		want     codex.Permissions
	}{
		{[]string{"--yolo"}, nil, yolo},
		{[]string{"resume", idB, "--yolo", "-m", "x"}, []string{"resume", idB, "-m", "x"}, yolo},
		{[]string{"--dangerously-bypass-approvals-and-sandbox", "--continue"}, []string{"--continue"}, yolo},
		{[]string{"-s", "read-only", "resume", idB, "-a", "on-request"}, []string{"resume", idB}, read},
		{[]string{"--sandbox=read-only", "--ask-for-approval", "on-request", "--search"}, []string{"--search"}, read},
		{[]string{"-sread-only", "-a=on-request", "--", "--yolo"}, []string{"--", "--yolo"}, read},
		{[]string{"-c", "model=x", "-c", `sandbox_mode="read-only"`, "--config=approval_policy='on-request'"}, []string{"-c", "model=x"}, read},
		{[]string{"-anever"}, nil, codex.Permissions{ApprovalPolicy: "never"}},
		{[]string{"--approve-for-me"}, nil, codex.Permissions{Sandbox: "workspace-write", ApprovalPolicy: "on-request", ApprovalsReviewer: "auto_review", InitialOnly: true}},
	} {
		orig := slices.Clone(c.args)
		got, p := codexPermissionArgs(c.args)
		if !slices.Equal(got, c.ui) || p != c.want || !slices.Equal(orig, c.args) {
			t.Errorf("%q: UI %q, permissions %+v, original now %q", orig, got, p, c.args)
		}
	}
	for _, args := range [][]string{
		{"--", "--yolo"}, {"-m", "x", "--search"}, {"--sandbox"}, {"-a", "invalid"},
		{"--approve-for-me", "--yolo"}, {"--sandbox", "read-only", "-s", "workspace-write"},
		{"-c", "model=--yolo"}, {"-c", "approval_policy={granular={}}"},
	} {
		if got, p := codexPermissionArgs(args); !slices.Equal(got, args) || p != (codex.Permissions{}) {
			t.Errorf("should leave %q to Codex, got %q, %+v", args, got, p)
		}
	}
}
