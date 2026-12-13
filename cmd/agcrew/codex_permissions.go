package main

import (
	"strings"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/codex"
)

// codexPermissionArgs takes permission overrides out of the remote UI's
// arguments. Leave invalid or conflicting options to Codex's own parser.
func codexPermissionArgs(args []string) ([]string, codex.Permissions) {
	var p codex.Permissions
	var out []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			out = append(out, args[i:]...)
			break
		}
		switch arg {
		case "--yolo", "--dangerously-bypass-approvals-and-sandbox", "--approve-for-me":
			if p != (codex.Permissions{}) {
				return args, codex.Permissions{}
			}
			if arg == "--approve-for-me" {
				p = codex.Permissions{Sandbox: "workspace-write", ApprovalPolicy: "on-request", ApprovalsReviewer: "auto_review", InitialOnly: true}
			} else {
				p = codex.Permissions{Sandbox: "danger-full-access", ApprovalPolicy: "never"}
			}
			continue
		}

		flag, value, inline := strings.Cut(arg, "=")
		if len(arg) > 2 && (arg[:2] == "-a" || arg[:2] == "-s" || arg[:2] == "-c") {
			flag, value, inline = arg[:2], strings.TrimPrefix(arg[2:], "="), true
		}
		switch flag {
		case "-a", "--ask-for-approval", "-s", "--sandbox", "-c", "--config":
		default:
			out = append(out, arg)
			continue
		}
		start := i
		if !inline {
			i++
			if i == len(args) || strings.HasPrefix(args[i], "-") {
				return args, codex.Permissions{}
			}
			value = args[i]
		}
		if flag == "-c" || flag == "--config" {
			key, v, _ := strings.Cut(value, "=")
			switch strings.TrimSpace(key) {
			case "approval_policy":
				flag = "-a"
			case "sandbox_mode":
				flag = "-s"
			case "approvals_reviewer":
				flag = "reviewer"
			default:
				out = append(out, args[start:i+1]...)
				continue
			}
			value = strings.TrimSpace(v)
			if n := len(value); n >= 2 && (value[0] == '"' || value[0] == '\'') && value[n-1] == value[0] {
				value = value[1 : n-1]
			}
		}
		switch flag {
		case "-a", "--ask-for-approval":
			if p.ApprovalPolicy != "" || (value != "never" && value != "on-request") {
				return args, codex.Permissions{}
			}
			p.ApprovalPolicy = value
		case "-s", "--sandbox":
			if p.Sandbox != "" || (value != "read-only" && value != "workspace-write" && value != "danger-full-access") {
				return args, codex.Permissions{}
			}
			p.Sandbox = value
		case "reviewer":
			if p.ApprovalsReviewer != "" || (value != "user" && value != "auto_review" && value != "guardian_subagent") {
				return args, codex.Permissions{}
			}
			p.ApprovalsReviewer = value
		}
	}
	return out, p
}
