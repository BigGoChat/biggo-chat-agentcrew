package report

import (
	"encoding/json"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
)

// Only record activity categories. Never derive text from the user's
// messages, tool arguments, filenames, diffs, titles or model output.
func (r *Reporter) Waiting(open bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if open != r.waiting {
		r.waiting = open
		signal(r.runtimeChanged)
	}
}

func (r *Reporter) Select(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.thread == id {
		return
	}
	r.thread = id
	r.activity = Runtime{}
	r.lastAction = ""
	r.model("")
	signal(r.runtimeChanged)
}

func (r *Reporter) model(name string) {
	name = label(name)
	if r.display.Model != name {
		r.display.Model = name
		signal(r.displayChanged)
	}
}

func (r *Reporter) Turn(id string, working bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id != r.thread {
		return
	}
	r.turn(working)
}

func (r *Reporter) turn(working bool) {
	a := &r.activity
	if working {
		if a.State == "working" {
			return
		}
		r.lastAction = ""
		a.State, a.Task = "working", i18n.T("Processing the current request")
	} else {
		if a.State == "working" {
			a.Summary = r.lastAction
			if a.Summary == "" {
				a.Summary = i18n.T("Last turn ended")
			}
		}
		a.State, a.Task = "idle", ""
	}
	signal(r.runtimeChanged)
}

func value(n *int64) *int64 {
	if n == nil {
		return nil
	}
	return measured(*n)
}

// Codex filters notifications to the selected main thread. The
// subscription reply can arrive after the user has already switched.
func (r *Reporter) Codex(method string, params json.RawMessage) {
	switch method {
	case "thread/started", "thread/resume", "thread/settings/updated", "thread/status/changed", "turn/started", "turn/completed", "thread/tokenUsage/updated", "account/rateLimits/updated", "item/started", "item/completed":
	default:
		return
	}
	type status struct{ Type string }
	var p struct {
		ThreadID string
		Thread   struct {
			ID, Model string
			Status    status
		}
		Model          string
		ThreadSettings struct{ Model string }
		Status         status
		Item           struct{ Type string }
		Turn           struct{ Status string }
		TokenUsage     struct {
			Last, Total        struct{ TotalTokens *int64 }
			ModelContextWindow *int64
		}
		RateLimits struct{ Primary *struct{ UsedPercent *int } }
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	a := &r.activity
	if method == "account/rateLimits/updated" {
		a.Quota = ""
		if primary := p.RateLimits.Primary; primary != nil && primary.UsedPercent != nil {
			if n := *primary.UsedPercent; n >= 0 && n <= 100 {
				a.Quota = i18n.Tf("Primary quota used: %d%%", n)
			}
		}
		signal(r.runtimeChanged)
		return
	}
	if method == "thread/started" || method == "thread/resume" {
		if method == "thread/started" {
			p.Model = p.Thread.Model
		}
		p.ThreadID = p.Thread.ID
		p.Status = p.Thread.Status
	}
	if p.ThreadID == "" || p.ThreadID != r.thread {
		return
	}
	switch method {
	case "thread/settings/updated":
		r.model(p.ThreadSettings.Model)
	case "thread/started", "thread/resume", "thread/status/changed":
		if method == "thread/started" || method == "thread/resume" {
			r.model(p.Model)
		}
		switch p.Status.Type {
		case "active":
			r.turn(true)
		case "idle":
			r.turn(false)
		case "systemError", "notLoaded":
			a.State, a.Task = "", ""
		}
	case "turn/started":
		r.turn(true)
	case "turn/completed":
		r.turn(false)
		switch p.Turn.Status {
		case "failed":
			a.Summary = i18n.T("Last turn failed")
		case "interrupted":
			a.Summary = i18n.T("Last turn interrupted")
		}
	case "item/started", "item/completed":
		var task, summary string
		switch p.Item.Type {
		case "commandExecution":
			task, summary = i18n.T("Running a command"), i18n.T("Ran a command")
		case "fileChange":
			task, summary = i18n.T("Editing files"), i18n.T("Processed file changes")
		case "mcpToolCall":
			task, summary = i18n.T("Using a tool"), i18n.T("Called a tool")
		default:
			return
		}
		if method == "item/started" {
			r.turn(true)
			a.Task = task
		} else {
			r.lastAction = summary
			a.Summary = summary
			if a.State == "working" {
				a.Task = i18n.T("Processing the current request")
			}
		}
	case "thread/tokenUsage/updated":
		a.ContextUsed = value(p.TokenUsage.Last.TotalTokens)
		a.ContextLimit = value(p.TokenUsage.ModelContextWindow)
		a.TokensUsed = value(p.TokenUsage.Total.TotalTokens)
	}
	signal(r.runtimeChanged)
}
