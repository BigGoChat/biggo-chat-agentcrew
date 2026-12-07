package agy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAddressFromLog(t *testing.T) {
	log := "I1205 server.go:1] Language server listening on random port at 40123 for HTTPS (gRPC)\n" +
		"I1205 server.go:2] Language server listening on random port at 38819 for HTTP\n" +
		"I1205 server.go:3] something else at 1 for HTTP later\n"
	if address, ok := AddressFromLog([]byte(log)); !ok || address != "127.0.0.1:38819" {
		t.Errorf("address = %q, %v", address, ok)
	}
	// The line may still be half written when the log is read.
	for _, partial := range []string{"", "Language server listening on random port at 388", "listening on random port at 40123 for HTTPS (gRPC)\n"} {
		if address, ok := AddressFromLog([]byte(partial)); ok {
			t.Errorf("%q gave %q", partial, address)
		}
	}
}

// fakeServer answers like agy and remembers what it was
// asked.
type fakeServer struct {
	t       *testing.T
	answers map[string]string // method → body; a leading "!" makes it a 404
	asked   map[string]map[string]any
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Connect-Protocol-Version") != "1" {
		f.t.Errorf("%s: not a Connect JSON call: %s %v", method, r.Method, r.Header)
	}
	if r.Header.Get("x-antigravity-csrf-token") != "secret" || r.Header.Get("x-codeium-csrf-token") != "secret" {
		f.t.Errorf("%s: the token did not come along", method)
	}
	body, _ := io.ReadAll(r.Body)
	var asked map[string]any
	if err := json.Unmarshal(body, &asked); err != nil {
		f.t.Errorf("%s: body %q: %v", method, body, err)
	}
	f.asked[r.URL.Path] = asked
	answer := f.answers[method]
	if strings.HasPrefix(answer, "!") {
		w.WriteHeader(http.StatusNotFound)
		answer = answer[1:]
	}
	_, _ = io.WriteString(w, answer)
}

func newFake(t *testing.T, answers map[string]string) (*Client, *fakeServer) {
	fake := &fakeServer{t: t, answers: answers, asked: map[string]map[string]any{}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return New(strings.TrimPrefix(server.URL, "http://"), "secret"), fake
}

func TestRunStateAndErrors(t *testing.T) {
	client, fake := newFake(t, map[string]string{"GetConversation": `{"conversation":{"id":"c1"},"state":{"runState":"RUN_STATE_RUNNING"}}`})
	state, err := client.RunState(context.Background(), "c1")
	if err != nil || state != Running {
		t.Errorf("state = %q, %v", state, err)
	}
	if got := fake.asked["/product.v1.ConversationService/GetConversation"]["conversationId"]; got != "c1" {
		t.Errorf("asked about %v", got)
	}

	client, _ = newFake(t, map[string]string{"GetConversation": `!{"code":"not_found","message":"conversation not found"}`})
	_, err = client.RunState(context.Background(), "gone")
	if !NotFound(err) || !strings.Contains(err.Error(), "conversation not found") {
		t.Errorf("a missing conversation: %v", err)
	}
	client, _ = newFake(t, map[string]string{"GetConversation": "!not json"})
	if _, err = client.RunState(context.Background(), "x"); err == nil || NotFound(err) || !strings.Contains(err.Error(), "not json") {
		t.Errorf("an answer that is not Connect's: %v", err)
	}
}

func TestSendUserMessage(t *testing.T) {
	client, fake := newFake(t, map[string]string{"SendUserCascadeMessage": `{}`})
	if err := client.SendUserMessage(context.Background(), "c1", "hello\nthere"); err != nil {
		t.Fatal(err)
	}
	asked := fake.asked["/exa.language_server_pb.LanguageServerService/SendUserCascadeMessage"]
	items, _ := asked["items"].([]any)
	if asked["cascadeId"] != "c1" || len(items) != 1 || items[0].(map[string]any)["text"] != "hello\nthere" {
		t.Errorf("sent %v", asked)
	}
	// Settings of its own would replace the ones the terminal UI chose.
	if _, has := asked["cascadeConfig"]; has {
		t.Error("the message carries settings")
	}
}

const stepsAnswer = `{"steps":[
 {"type":"CORTEX_STEP_TYPE_USER_INPUT","status":"CORTEX_STEP_STATUS_DONE"},
 {"type":"CORTEX_STEP_TYPE_RUN_COMMAND","status":"CORTEX_STEP_STATUS_DONE",
  "metadata":{"toolCall":{"name":"run_command"},"sourceTrajectoryStepInfo":{"trajectoryId":"t1","stepIndex":3}},
  "requestedInteraction":{"permission":{"resource":{"action":"command","target":"ls"}}}},
 {"type":"CORTEX_STEP_TYPE_RUN_COMMAND","status":"CORTEX_STEP_STATUS_WAITING",
  "metadata":{"toolCall":{"name":"run_command"},"sourceTrajectoryStepInfo":{"trajectoryId":"t1","stepIndex":5}},
  "requestedInteraction":{"permission":{"resource":{"action":"command","target":"rm -rf build"},"actionDescription":"Clean the build"}}},
 {"type":"CORTEX_STEP_TYPE_MCP_TOOL","status":"CORTEX_STEP_STATUS_WAITING",
  "metadata":{"toolCall":{"name":"call_mcp_tool"},"sourceTrajectoryStepInfo":{"trajectoryId":"t1"}},
  "requestedInteraction":{"permission":{"resource":{"action":"mcp","target":"agentcrew/reply"}}}},
 {"type":"CORTEX_STEP_TYPE_ASK","status":"CORTEX_STEP_STATUS_WAITING",
  "metadata":{"sourceTrajectoryStepInfo":{"trajectoryId":"t1","stepIndex":7}},
  "requestedInteraction":{"askQuestion":{"question":"Which one?"}}}
]}`

func TestStepsAndPermissions(t *testing.T) {
	client, fake := newFake(t, map[string]string{"GetCascadeTrajectorySteps": stepsAnswer})
	steps, err := client.Steps(context.Background(), "c1", 12)
	if err != nil || len(steps) != 5 {
		t.Fatalf("steps = %d, %v", len(steps), err)
	}
	asked := fake.asked["/exa.language_server_pb.LanguageServerService/GetCascadeTrajectorySteps"]
	if asked["cascadeId"] != "c1" || asked["stepOffset"] != float64(12) {
		t.Errorf("asked %v", asked)
	}
	var waiting []Permission
	for _, step := range steps {
		if p, ok := step.Permission(); ok {
			waiting = append(waiting, p)
		}
	}
	// Not the answered one, and not the question, which is no permission.
	if len(waiting) != 2 {
		t.Fatalf("waiting = %+v", waiting)
	}
	want := Permission{TrajectoryID: "t1", StepIndex: 5, Tool: "run_command", Action: "command", Target: "rm -rf build", Description: "Clean the build"}
	if waiting[0] != want || waiting[0].Key() != "t1:5" {
		t.Errorf("first = %+v", waiting[0])
	}
	// The server leaves a step index of 0 out.
	if waiting[1].StepIndex != 0 || waiting[1].Key() != "t1:0" || waiting[1].Target != "agentcrew/reply" {
		t.Errorf("second = %+v", waiting[1])
	}

	// Past the end the server answers with an empty object.
	client, _ = newFake(t, map[string]string{"GetCascadeTrajectorySteps": `{}`})
	if steps, err := client.Steps(context.Background(), "c1", 99); err != nil || len(steps) != 0 {
		t.Errorf("past the end: %d, %v", len(steps), err)
	}
}

func TestAnswerPermission(t *testing.T) {
	client, fake := newFake(t, map[string]string{"HandleCascadeUserInteraction": `{}`})
	p := Permission{TrajectoryID: "t1", StepIndex: 5}
	for _, allow := range []bool{true, false} {
		if err := client.AnswerPermission(context.Background(), "c1", p, allow); err != nil {
			t.Fatal(err)
		}
		asked := fake.asked["/exa.language_server_pb.LanguageServerService/HandleCascadeUserInteraction"]
		interaction, _ := asked["interaction"].(map[string]any)
		permission, _ := interaction["permission"].(map[string]any)
		if asked["cascadeId"] != "c1" || interaction["trajectoryId"] != "t1" || interaction["stepIndex"] != float64(5) || permission["allow"] != allow {
			t.Errorf("allow=%v sent %v", allow, asked)
		}
		// An answer from chat is for this call only, never a standing rule.
		if permission["scope"] != "PERMISSION_SCOPE_ONCE" {
			t.Errorf("scope = %v", permission["scope"])
		}
	}
}

func TestStepCountAndBusy(t *testing.T) {
	client, _ := newFake(t, map[string]string{"GetAllCascadeTrajectories": `{"trajectorySummaries":{"c1":{"stepCount":42,"status":"CASCADE_RUN_STATUS_IDLE"},"c2":{}}}`})
	if count, ok := client.StepCount(context.Background(), "c1"); !ok || count != 42 {
		t.Errorf("c1: %d, %v", count, ok)
	}
	// A conversation the server does not list, or lists without a count,
	// is not one with no steps.
	for _, conversation := range []string{"c2", "c3"} {
		if _, ok := client.StepCount(context.Background(), conversation); ok {
			t.Errorf("%s has a count", conversation)
		}
	}
	client, _ = newFake(t, map[string]string{"GetAllCascadeTrajectories": "!gone"})
	if _, ok := client.StepCount(context.Background(), "c1"); ok {
		t.Error("a count from a server that failed")
	}
	if !Busy(Running) || !Busy(Cancelling) || Busy("RUN_STATE_IDLE") || Busy("") {
		t.Error("Busy")
	}
}

func TestAQuestionIsReadAndAnswered(t *testing.T) {
	var step Step
	waiting := `{"type":"CORTEX_STEP_TYPE_ASK_QUESTION","status":"CORTEX_STEP_STATUS_WAITING",
		"metadata":{"sourceTrajectoryStepInfo":{"trajectoryId":"t1","stepIndex":4}},
		"requestedInteraction":{"askQuestion":{"questions":[
			{"question":"Which database?","options":[{"id":"1","text":"PostgreSQL"},{"id":"2","text":"SQLite"}]},
			{"question":"Deploy where?","isMultiSelect":true,"options":[{"id":"1","text":"staging"},{"id":"2","text":"production"}]}]}}}`
	if err := json.Unmarshal([]byte(waiting), &step); err != nil {
		t.Fatal(err)
	}
	if _, isPrompt := step.Permission(); isPrompt {
		t.Errorf("a question was read as a permission prompt")
	}
	q, ok := step.Question()
	if !ok || q.Key() != "t1:4" || len(q.Entries) != 2 || q.Entries[0].Options[1].ID != "2" || q.Entries[0].Multiple || !q.Entries[1].Multiple {
		t.Fatalf("question = %+v, ok = %v", q, ok)
	}
	step.Status = "CORTEX_STEP_STATUS_DONE"
	if _, ok := step.Question(); ok {
		t.Errorf("a question that no longer waits was read as waiting")
	}

	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/HandleCascadeUserInteraction") {
			t.Errorf("path = %s", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte("{}"))
	}))
	defer server.Close()
	client := New(strings.TrimPrefix(server.URL, "http://"), "token")
	if err := client.AnswerQuestion(context.Background(), "c1", q, []QuestionReply{{Selected: []string{"2"}}, {WriteIn: "both, after the freeze"}}); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(got)
	want := `{"cascadeId":"c1","interaction":{"askQuestion":{"responses":[` +
		`{"isMultiSelect":false,"options":[{"id":"1","text":"PostgreSQL"},{"id":"2","text":"SQLite"}],"question":"Which database?","selectedOptionIds":["2"]},` +
		`{"isMultiSelect":true,"options":[{"id":"1","text":"staging"},{"id":"2","text":"production"}],"question":"Deploy where?","writeInResponse":"both, after the freeze"}]},` +
		`"stepIndex":4,"trajectoryId":"t1"}}`
	if string(out) != want {
		t.Errorf("request = %s\nwant      %s", out, want)
	}
	if err := client.AnswerQuestion(context.Background(), "c1", q, nil); err == nil {
		t.Errorf("an answer that leaves questions out was sent")
	}
}
