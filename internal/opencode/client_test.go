package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// A fake of each server version: the routes the bridge uses, with the
// shapes captured from opencode 1.19.6 and 2.4.1.
func fakeServer(t *testing.T, major int) (*httptest.Server, *[]string) {
	var mu sync.Mutex
	calls := []string{}
	mux := http.NewServeMux()
	note := func(r *http.Request) string {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+" "+string(body))
		mu.Unlock()
		if u, p, ok := r.BasicAuth(); !ok || u != "opencode" || p != "pw" {
			t.Errorf("%s %s without the password", r.Method, r.URL.Path)
		}
		return string(body)
	}
	if major >= 2 {
		mux.HandleFunc("POST /api/session", func(w http.ResponseWriter, r *http.Request) {
			note(r)
			fmt.Fprint(w, `{"data":{"id":"ses_new","projectID":"p","time":{"created":1}}}`)
		})
		mux.HandleFunc("GET /api/session/{id}", func(w http.ResponseWriter, r *http.Request) {
			note(r)
			fmt.Fprintf(w, `{"data":{"id":%q,"parentID":"ses_parent"}}`, r.PathValue("id"))
		})
		mux.HandleFunc("POST /api/session/{id}/prompt", func(w http.ResponseWriter, r *http.Request) {
			note(r)
			fmt.Fprint(w, `{"data":{"id":"msg_1","type":"user"}}`)
		})
		mux.HandleFunc("POST /api/session/{id}/permission/{rid}/reply", func(w http.ResponseWriter, r *http.Request) {
			note(r)
			w.WriteHeader(http.StatusNoContent)
		})
		mux.HandleFunc("GET /api/event", func(w http.ResponseWriter, r *http.Request) {
			note(r)
			fmt.Fprint(w, "data: {\"id\":\"evt_1\",\"type\":\"server.connected\",\"data\":{}}\n\n: heartbeat\n\n")
			fmt.Fprint(w, "data: {\"id\":\"evt_2\",\"type\":\"session.execution.started\",\"data\":{\"sessionID\":\"ses_a\"},\"durable\":{\"seq\":2}}\n\n")
		})
	} else {
		mux.HandleFunc("POST /session", func(w http.ResponseWriter, r *http.Request) {
			note(r)
			fmt.Fprint(w, `{"id":"ses_new"}`)
		})
		mux.HandleFunc("GET /session/{id}", func(w http.ResponseWriter, r *http.Request) {
			note(r)
			fmt.Fprintf(w, `{"id":%q,"parentID":"ses_parent"}`, r.PathValue("id"))
		})
		mux.HandleFunc("POST /session/{id}/prompt_async", func(w http.ResponseWriter, r *http.Request) {
			note(r)
			w.WriteHeader(http.StatusNoContent)
		})
		mux.HandleFunc("POST /permission/{rid}/reply", func(w http.ResponseWriter, r *http.Request) {
			note(r)
			fmt.Fprint(w, "true")
		})
		mux.HandleFunc("GET /event", func(w http.ResponseWriter, r *http.Request) {
			note(r)
			fmt.Fprint(w, "data: {\"type\":\"session.status\",\"properties\":{\"sessionID\":\"ses_a\",\"status\":{\"type\":\"busy\"}}}\n\n")
		})
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestBothVersionsAreSpokenTheirOwnWay(t *testing.T) {
	for _, tc := range []struct {
		major                int
		prompt, reply, event string
		eventData            string
	}{
		{1, `POST /session/ses_a/prompt_async {"parts":[{"text":"hi","type":"text"}]}`, `POST /permission/per_1/reply {"reply":"once"}`, "session.status", `"status":{"type":"busy"}`},
		{2, `POST /api/session/ses_a/prompt {"delivery":"queue","text":"hi"}`, `POST /api/session/ses_a/permission/per_1/reply {"decision":"once"}`, "session.execution.started", `"sessionID":"ses_a"`},
	} {
		srv, calls := fakeServer(t, tc.major)
		c := New(srv.URL, "pw", tc.major)
		ctx := context.Background()
		s, err := c.CreateSession(ctx)
		if err != nil || s.ID != "ses_new" {
			t.Fatalf("v%d create: %+v %v", tc.major, s, err)
		}
		if s, err := c.GetSession(ctx, "ses_child"); err != nil || s.ID != "ses_child" || s.ParentID != "ses_parent" {
			t.Errorf("v%d get: %+v %v", tc.major, s, err)
		}
		if err := c.PromptAsync(ctx, "ses_a", "hi"); err != nil {
			t.Errorf("v%d prompt: %v", tc.major, err)
		}
		if err := c.ReplyPermission(ctx, "ses_a", "per_1", "once"); err != nil {
			t.Errorf("v%d reply: %v", tc.major, err)
		}
		var got []Event
		streamCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = c.stream(streamCtx, func(ev Event) { got = append(got, ev) })
		cancel()
		var seen *Event
		for i := range got {
			if got[i].Type == tc.event {
				seen = &got[i]
			}
		}
		if seen == nil || !strings.Contains(string(seen.Properties), tc.eventData) {
			t.Errorf("v%d events: %+v", tc.major, got)
		}
		joined := strings.Join(*calls, "\n")
		for _, want := range []string{tc.prompt, tc.reply} {
			// Compare the bodies as JSON, whatever the key order.
			method, rest, _ := strings.Cut(want, " ")
			path, body, _ := strings.Cut(rest, " ")
			found := false
			for _, call := range *calls {
				m, r, _ := strings.Cut(call, " ")
				p, b, _ := strings.Cut(r, " ")
				if m == method && p == path && sameJSON(b, body) {
					found = true
				}
			}
			if !found {
				t.Errorf("v%d: no call %s in:\n%s", tc.major, want, joined)
			}
		}
	}
}

func sameJSON(a, b string) bool {
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	return fmt.Sprint(x) == fmt.Sprint(y)
}
