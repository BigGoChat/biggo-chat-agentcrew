// Package agy is the client of a running Antigravity CLI (`agy`): it
// sends a user message into a conversation and answers a permission
// prompt. What it sends shows up in the conversation the user has on
// screen.
//
// Checked against agy 1.5.24.
package agy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

const (
	conversationService = "product.v1.ConversationService"
	languageServer      = "exa.language_server_pb.LanguageServerService"
)

// TokenEnv is the variable agy takes the token from that a client has to
// present. agy does not pass the variable on to the hooks, MCP servers and
// shell commands it starts.
const TokenEnv = "ANTIGRAVITY_SERVER_CSRF_TOKEN"

type Client struct {
	Address string // host:port
	Token   string
	HTTP    *http.Client
}

func New(address, token string) *Client {
	return &Client{Address: address, Token: token, HTTP: &http.Client{}}
}

var listeningPattern = regexp.MustCompile(`(?m)listening on .*port at (\d+) for HTTP\s*$`)

// AddressFromLog finds the address to connect to in what agy has logged so
// far.
func AddressFromLog(log []byte) (string, bool) {
	m := listeningPattern.FindSubmatch(log)
	if m == nil {
		return "", false
	}
	return "127.0.0.1:" + string(m[1]), true
}

// Error is a failure the server reported, in Connect's JSON form.
type Error struct {
	Method  string
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("agy %s: %s", e.Method, e.Message)
	}
	return fmt.Sprintf("agy %s: HTTP %d", e.Method, e.Status)
}

// NotFound reports whether err says the conversation does not exist.
func NotFound(err error) bool {
	e, ok := err.(*Error)
	return ok && e.Code == "not_found"
}

func (c *Client) call(ctx context.Context, service, method string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+c.Address+"/"+service+"/"+method, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	// The two services are documented with a header each; the server
	// takes either on both.
	req.Header.Set("x-antigravity-csrf-token", c.Token)
	req.Header.Set("x-codeium-csrf-token", c.Token)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// A whole conversation's steps can come back in one answer.
	data, err = io.ReadAll(io.LimitReader(res.Body, 256<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		failure := &Error{Method: method, Status: res.StatusCode}
		if json.Unmarshal(data, failure) != nil || failure.Message == "" {
			failure.Message = strings.TrimSpace(string(data))
		}
		return failure
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Running is the run state of a conversation whose turn is under way,
// which includes one that waits for a permission. A turn that was
// cancelled is Cancelling until it has wound up.
const (
	Running    = "RUN_STATE_RUNNING"
	Cancelling = "RUN_STATE_CANCELLING"
)

// Busy reports whether the state is that of a conversation with a turn
// that has not ended yet.
func Busy(state string) bool { return state == Running || state == Cancelling }

// RunState is whether the conversation is idle or in a turn.
func (c *Client) RunState(ctx context.Context, conversation string) (string, error) {
	var out struct {
		State struct {
			RunState string `json:"runState"`
		} `json:"state"`
	}
	err := c.call(ctx, conversationService, "GetConversation", map[string]string{"conversationId": conversation}, &out)
	return out.State.RunState, err
}

// SendUserMessage gives the conversation a user message, as if it had
// been typed into the terminal UI, and returns once the server has it. A
// conversation in a turn takes it after that turn.
//
// The message carries no settings of its own (model, permissions, tools):
// the server runs it with those of the conversation's last turn. So it
// only works in a conversation the terminal UI has already had a turn in;
// in one that never had a turn, the turn fails for want of a model and
// the server still answers that it took the message.
func (c *Client) SendUserMessage(ctx context.Context, conversation, text string) error {
	return c.call(ctx, languageServer, "SendUserCascadeMessage", map[string]any{
		"cascadeId": conversation,
		"items":     []map[string]string{{"text": text}},
	}, nil)
}

// Step is the part of a conversation step the bridge reads.
type Step struct {
	Type     string `json:"type"`
	Status   string `json:"status"`
	Metadata struct {
		ToolCall struct {
			Name string `json:"name"`
		} `json:"toolCall"`
		Source struct {
			TrajectoryID string `json:"trajectoryId"`
			StepIndex    int    `json:"stepIndex"`
		} `json:"sourceTrajectoryStepInfo"`
	} `json:"metadata"`
	RequestedInteraction struct {
		Permission *struct {
			Resource struct {
				Action string `json:"action"`
				Target string `json:"target"`
			} `json:"resource"`
			ActionDescription string `json:"actionDescription"`
		} `json:"permission"`
		AskQuestion *struct {
			Questions []struct {
				Question      string `json:"question"`
				IsMultiSelect bool   `json:"isMultiSelect"`
				Options       []struct {
					ID   string `json:"id"`
					Text string `json:"text"`
				} `json:"options"`
			} `json:"questions"`
		} `json:"askQuestion"`
	} `json:"requestedInteraction"`
}

// Steps returns the conversation's steps from offset on. An offset past
// the end gives none.
func (c *Client) Steps(ctx context.Context, conversation string, offset int) ([]Step, error) {
	var out struct {
		Steps []Step `json:"steps"`
	}
	err := c.call(ctx, languageServer, "GetCascadeTrajectorySteps", map[string]any{"cascadeId": conversation, "stepOffset": offset}, &out)
	return out.Steps, err
}

// StepCount is how many steps the conversation has, without reading them.
// ok is false when the server does not say.
func (c *Client) StepCount(ctx context.Context, conversation string) (count int, ok bool) {
	var out struct {
		Summaries map[string]struct {
			StepCount *int `json:"stepCount"`
		} `json:"trajectorySummaries"`
	}
	if err := c.call(ctx, languageServer, "GetAllCascadeTrajectories", map[string]any{}, &out); err != nil {
		return 0, false
	}
	summary, known := out.Summaries[conversation]
	if !known || summary.StepCount == nil {
		return 0, false
	}
	return *summary.StepCount, true
}

// Permission is a tool call that waits for someone to allow or deny it.
// The terminal UI shows the same prompt.
type Permission struct {
	TrajectoryID string
	StepIndex    int
	Tool         string // the tool called, e.g. run_command
	Action       string // what kind of thing it asks for: command, mcp, …
	Target       string // the command line, or server/tool for an MCP tool
	Description  string // what the agent says it is for
}

// Key names the prompt among all of the server's.
func (p Permission) Key() string { return fmt.Sprintf("%s:%d", p.TrajectoryID, p.StepIndex) }

// Permission is the permission the step waits for, if it waits for one.
// Other things a step can wait for are a question to the user (see
// Question) and a form from an MCP server, which is left to the terminal
// UI.
func (s Step) Permission() (Permission, bool) {
	p := s.RequestedInteraction.Permission
	if s.Status != "CORTEX_STEP_STATUS_WAITING" || p == nil || s.Metadata.Source.TrajectoryID == "" {
		return Permission{}, false
	}
	return Permission{
		TrajectoryID: s.Metadata.Source.TrajectoryID,
		StepIndex:    s.Metadata.Source.StepIndex,
		Tool:         s.Metadata.ToolCall.Name,
		Action:       p.Resource.Action,
		Target:       p.Resource.Target,
		Description:  p.ActionDescription,
	}, true
}

// AnswerPermission allows or denies the tool call, this once. The terminal
// UI then shows the prompt as answered from another device; after a denial
// the turn goes on and the agent is told.
func (c *Client) AnswerPermission(ctx context.Context, conversation string, p Permission, allow bool) error {
	return c.call(ctx, languageServer, "HandleCascadeUserInteraction", map[string]any{
		"cascadeId": conversation,
		"interaction": map[string]any{
			"trajectoryId": p.TrajectoryID,
			"stepIndex":    p.StepIndex,
			"permission":   map[string]any{"allow": allow, "scope": "PERMISSION_SCOPE_ONCE"},
		},
	}, nil)
}

// Question is what a step waits for when the agent asked its user to
// choose. The terminal UI shows the same questions.
type Question struct {
	TrajectoryID string
	StepIndex    int
	Entries      []QuestionEntry
}

// QuestionEntry is one of the questions asked together.
type QuestionEntry struct {
	Text     string
	Multiple bool
	Options  []QuestionOption
}

// QuestionOption is a choice; it is answered with by its id.
type QuestionOption struct {
	ID   string
	Text string
}

// Key names the question among all of the server's prompts.
func (q Question) Key() string { return fmt.Sprintf("%s:%d", q.TrajectoryID, q.StepIndex) }

// Question is the question the step waits for an answer to, if it waits
// for one.
func (s Step) Question() (Question, bool) {
	asked := s.RequestedInteraction.AskQuestion
	if s.Status != "CORTEX_STEP_STATUS_WAITING" || asked == nil || len(asked.Questions) == 0 || s.Metadata.Source.TrajectoryID == "" {
		return Question{}, false
	}
	q := Question{TrajectoryID: s.Metadata.Source.TrajectoryID, StepIndex: s.Metadata.Source.StepIndex}
	for _, each := range asked.Questions {
		entry := QuestionEntry{Text: each.Question, Multiple: each.IsMultiSelect}
		for _, o := range each.Options {
			entry.Options = append(entry.Options, QuestionOption{ID: o.ID, Text: o.Text})
		}
		q.Entries = append(q.Entries, entry)
	}
	return q, true
}

// QuestionReply answers one entry: the ids of the options picked, or what
// was written instead.
type QuestionReply struct {
	Selected []string
	WriteIn  string
}

// AnswerQuestion answers the question, with one reply for each entry in
// order. The terminal UI then shows it as answered from another device.
func (c *Client) AnswerQuestion(ctx context.Context, conversation string, q Question, replies []QuestionReply) error {
	if len(replies) != len(q.Entries) {
		return fmt.Errorf("%d replies for %d questions", len(replies), len(q.Entries))
	}
	responses := make([]map[string]any, 0, len(replies))
	for i, entry := range q.Entries {
		options := make([]map[string]string, 0, len(entry.Options))
		for _, o := range entry.Options {
			options = append(options, map[string]string{"id": o.ID, "text": o.Text})
		}
		response := map[string]any{"question": entry.Text, "options": options, "isMultiSelect": entry.Multiple}
		if len(replies[i].Selected) > 0 {
			response["selectedOptionIds"] = replies[i].Selected
		} else {
			response["writeInResponse"] = replies[i].WriteIn
		}
		responses = append(responses, response)
	}
	return c.call(ctx, languageServer, "HandleCascadeUserInteraction", map[string]any{
		"cascadeId": conversation,
		"interaction": map[string]any{
			"trajectoryId": q.TrajectoryID,
			"stepIndex":    q.StepIndex,
			"askQuestion":  map[string]any{"responses": responses},
		},
	}, nil)
}
