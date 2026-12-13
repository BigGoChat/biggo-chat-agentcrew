package report

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
)

func TestProjectArt(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	icon := func(name string, width int, c color.RGBA) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		var data bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, width, 1))
		img.Set(0, 0, c)
		if err := png.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, append(data.Bytes(), []byte("private")...), 0600); err != nil {
			t.Fatal(err)
		}
	}
	red := color.RGBA{R: 255, A: 255}
	blue := color.RGBA{B: 255, A: 255}
	check := func(want color.RGBA) {
		t.Helper()
		data, typ, known := avatar(root, filepath.Base(dir))
		if !known || bytes.Contains(data, []byte("private")) {
			t.Fatal("missing result or leaked metadata")
		}
		if want.A == 0 {
			if data != nil {
				t.Fatal("unexpected artwork")
			}
			return
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil || typ != "image/png" || color.RGBAModel.Convert(img.At(0, 0)) != want {
			t.Fatalf("unexpected icon (%v)", err)
		}
	}
	for _, path := range []string{"tests/logo.png", "node_modules/icon.png", "private/logo.png", "webapp/channels/src/images/favicon/android-chrome-192x192-unread.png"} {
		icon(path, 1, red)
	}
	for name, target := range map[string]string{"logo.png": "private/logo.png", "public": "private"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	icon("icon.png", 2049, red)
	if err := os.WriteFile(filepath.Join(dir, "agentcrew.png"), make([]byte, maxImage+1), 0600); err != nil {
		t.Fatal(err)
	}
	check(color.RGBA{})
	icon("webapp/channels/src/images/favicon/android-chrome-192x192.png", 1, blue)
	check(blue)
	icon("assets/logo.png", 1, red)
	check(red)
	moved := filepath.Join(t.TempDir(), "project")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}
	icon("logo.png", 1, blue)
	check(red)
	if _, _, known := avatar(nil, "gone"); known {
		t.Error("inaccessible directory cleared the image")
	}
}

func TestThreadSnapshots(t *testing.T) {
	r := Crew("codex")
	r.Select("current")
	r.Codex("thread/started", []byte(`{"thread":{"id":"current","model":"example","status":{"type":"idle"}}}`))
	if r.display.Model != "example" || r.activity.State != "idle" {
		t.Fatal(r.display, r.activity)
	}
	r.Codex("item/started", []byte(`{"threadId":"current","item":{"type":"commandExecution","command":"private"}}`))
	r.Codex("thread/tokenUsage/updated", []byte(`{"threadId":"current","tokenUsage":{"last":{"totalTokens":0},"total":{"totalTokens":123},"modelContextWindow":512}}`))
	r.Codex("account/rateLimits/updated", []byte(`{"rateLimits":{"primary":{"usedPercent":0}}}`))
	a := r.activity
	data, _ := json.Marshal(a)
	if a.State != "working" || a.Task == "" || bytes.Contains(data, []byte("private")) || a.Quota == "" || *a.ContextUsed != 0 || *a.TokensUsed != 123 || *a.ContextLimit != 512 {
		t.Fatal(string(data))
	}
	r.Codex("turn/completed", []byte(`{"threadId":"current","turn":{"status":"completed"}}`))
	if r.activity.State != "idle" || r.activity.Summary == "" || r.activity.Task != "" {
		t.Fatal(r.activity)
	}
	r.Select("next")
	r.Codex("thread/resume", []byte(`{"thread":{"id":"current","status":{"type":"active"}},"model":"old"}`))
	r.Codex("thread/settings/updated", []byte(`{"threadId":"next","threadSettings":{"model":"/private"}}`))
	r.Codex("thread/tokenUsage/updated", []byte(`{"threadId":"next","tokenUsage":{"total":{"totalTokens":-1},"modelContextWindow":9007199254740992}}`))
	data, _ = json.Marshal(r.activity)
	if r.display.Model != "" || string(data) != "{}" {
		t.Fatal(r.display, string(data))
	}
}

func TestReportsAreIndependentAndSerial(t *testing.T) {
	t.Setenv("AGENTCREW_REPORT_CWD", "")
	t.Chdir(t.TempDir())
	r := Crew("claude")
	r.Turn("", true)
	r.Waiting(true)
	var reauth, active atomic.Int32
	release := make(chan struct{})
	type result struct {
		body Runtime
		auth string
	}
	updates := make(chan result, 8)
	attempts := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/v4/agentcrew/members/me/runtime":
			if active.Add(1) != 1 {
				t.Error("concurrent runtime requests")
			}
			defer active.Add(-1)
			var a Runtime
			if req.Method != "PUT" || json.NewDecoder(req.Body).Decode(&a) != nil {
				t.Error("malformed runtime")
			}
			updates <- result{a, req.Header.Get("Authorization")}
			select {
			case <-req.Context().Done():
			case <-release:
			}
			w.WriteHeader(401)
		case "/api/v4/agentcrew/members/me/display":
			data, _ := io.ReadAll(req.Body)
			if req.Method != "PUT" || string(data) != `{"cli":"claude"}` {
				t.Error("unexpected display")
			}
			attempts <- "display"
			w.WriteHeader(404)
		case "/api/v4/agentcrew/members/me/avatar":
			if req.Method != "DELETE" {
				t.Error("missing delete")
			}
			attempts <- "avatar"
			w.WriteHeader(404)
		default:
			t.Error(req.URL.Path)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := &chat.Client{ServerURL: srv.URL, Reauth: func(context.Context) bool { reauth.Add(1); return false }}
	c.SetToken("first")
	r.Refresh()
	done := make(chan struct{})
	go func() { r.Run(ctx, c); close(done) }()
	next := func() result {
		t.Helper()
		select {
		case got := <-updates:
			return got
		case <-time.After(4 * time.Second):
			t.Fatal("no runtime")
		}
		return result{}
	}
	if got := next(); got.body.CWD != "" || got.body.State != "waiting_approval" || got.auth != "Bearer first" {
		t.Fatal(got)
	}
	for range 2 {
		select {
		case <-attempts:
		case <-time.After(2 * time.Second):
			t.Fatal("blocked by runtime")
		}
	}
	r.Waiting(false)
	r.Turn("", false)
	c.SetToken("second")
	r.Refresh()
	close(release)
	if got := next(); got.body.State != "idle" || got.auth != "Bearer second" {
		t.Fatal(got)
	}
	cancel()
	<-done
	if reauth.Load() != 0 {
		t.Fatal("report replaced the session")
	}
}

func TestMasterFields(t *testing.T) {
	for _, s := range []string{"bad\nname", "x192.0.2.1", "::1", "x/y", "x:y", "x\\y", strings.Repeat("x", 129), "a\u202eb"} {
		if label(s) != "" {
			t.Fatal(s)
		}
	}
	got := names([]string{"@no", "wrong", "foo-123456", "foo-123456", "bar-abcdef"})
	if !slices.Equal(got, []string{"foo-123456", "bar-abcdef"}) {
		t.Fatal(got)
	}
	for i := range 1100 {
		got = append(got, fmt.Sprintf("host-%06d", i))
	}
	if len(names(got)) != 1000 {
		t.Fatal("member limit")
	}
}
