package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	localmaster "github.com/BigGoChat/biggo-chat-agentcrew/internal/master"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/report"
)

// The stand-in forwards the MCP environment from the launcher, including
// the socket on which the bridge announces it has come online.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "--mcp-config" {
		var cfg struct {
			MCPServers map[string]struct {
				Command string
				Env     map[string]string
			}
		}
		if json.Unmarshal([]byte(os.Args[2]), &cfg) != nil {
			os.Exit(2)
		}
		server := cfg.MCPServers["agentcrew"]
		for k, v := range server.Env {
			os.Setenv(k, v)
		}
		_ = syscall.Exec(server.Command, []string{server.Command, "mcp"}, os.Environ())
		os.Exit(2)
	}
	os.Exit(m.Run())
}

// Use only a disposable local site. The caller destroys its entire database
// after the test, including both accounts, tokens, rooms, members and posts.
func TestMemberRuntimeAndWake(t *testing.T) {
	site := os.Getenv("E2E_RUNTIME_URL")
	if site == "" {
		t.Skip("set E2E_RUNTIME_URL to a disposable local server")
	}
	u, err := url.Parse(site)
	if err != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() {
		t.Fatal("expected loopback HTTP server")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var token string
	api := func(method, path string, body, out any) string {
		t.Helper()
		var data []byte
		typ := "application/json"
		if raw, ok := body.([]byte); ok {
			data, typ = raw, "image/png"
		} else if body != nil {
			data, _ = json.Marshal(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, site+"/api/v4"+path, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", typ)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode/100 != 2 {
			t.Fatalf("%s %s: %d", method, path, res.StatusCode)
		}
		if raw, ok := out.(*[]byte); ok {
			*raw, err = io.ReadAll(io.LimitReader(res.Body, 1<<20))
			if err != nil {
				t.Fatal(err)
			}
		} else if out != nil {
			if err := json.NewDecoder(res.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
		return res.Header.Get("Token")
	}
	newAccount := func() string {
		token = ""
		user := "runtime" + strings.ToLower(rand.Text()[:10])
		password := rand.Text() + "aA1!"
		api("POST", "/users", map[string]string{"username": user, "email": user + "@example.org", "password": password}, nil)
		token = api("POST", "/users/login", map[string]string{"login_id": user, "password": password}, nil)
		var issued struct{ Token string }
		api("POST", "/agentcrew/tokens", map[string]string{"description": "runtime"}, &issued)
		if token == "" || issued.Token == "" {
			t.Fatal("no test credentials")
		}
		return issued.Token
	}
	firstKey := newAccount()
	firstOwner := token
	bin, err := filepath.Abs("../../bin/agcrew")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "acr-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	project := filepath.Join(dir, "project")
	icon := filepath.Join(project, "webapp/channels/src/images/favicon/android-chrome-192x192.png")
	if err := os.MkdirAll(filepath.Dir(icon), 0700); err != nil {
		t.Fatal(err)
	}
	art := func(c color.RGBA) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		img.Set(0, 0, c)
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	blue := art(color.RGBA{B: 255, A: 255})
	if file := os.Getenv("E2E_PROJECT_ICON"); file != "" {
		blue, err = os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(icon, blue, 0600); err != nil {
		t.Fatal(err)
	}
	// Substitute only the terminal UI. The launcher, MCP bridge, session
	// exchanges, sockets, master, local PTY and WebSocket are real.
	stub, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	loginFile := filepath.Join(dir, "config", "agentcrew", "config.json")
	login := func(key string) {
		t.Helper()
		if err := config.WriteJSON(loginFile, config.Config{ServerURL: site, Token: key}); err != nil {
			t.Fatal(err)
		}
	}
	login(firstKey)
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = project
		cmd.Env = []string{
			"HOME=" + dir, "PATH=" + os.Getenv("PATH"), "XDG_STATE_HOME=" + dir + "/s",
			"AGENTCREW_NO_UPDATE_CHECK=1", "AGENTCREW_LANG=en",
			"AGENTCREW_CLAUDE_BIN=" + stub, "XDG_CONFIG_HOME=" + dir + "/config",
			"AGENTCREW_MASTER_NAME=lab", "AGENTCREW_HEARTBEAT=1s",
		}
		return cmd
	}
	start := func(args ...string) func() {
		cmd := command(args...)
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return func() { input.Close(); _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait() }
	}
	until := func(label string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(18 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
			if ok() {
				t.Log(label)
				return
			}
		}
		t.Fatalf("timeout: %s", label)
	}
	type member struct {
		report.Display
		ID             string `json:"user_id"`
		OwnerID        string `json:"owner_id"`
		Codename, Kind string
		Picture        int64 `json:"last_picture_update"`
		Override       bool  `json:"avatar_override"`
	}
	var crew, master member
	members := func() {
		var list []member
		api("GET", "/agentcrew/members", nil, &list)
		for _, m := range list {
			if m.Kind == "master" {
				master = m
			} else {
				crew = m
			}
		}
	}
	type entry struct {
		Live   bool
		At     int64 `json:"reported_at"`
		Report report.Runtime
	}
	details := func(m member) entry {
		var e entry
		api("GET", "/agentcrew/members/"+m.ID+"/details", nil, &e)
		return e
	}
	stopCrew := start("claude")
	defer func() {
		if stopCrew != nil {
			stopCrew()
		}
	}()
	until("automatic project image, CLI and live report", func() bool {
		members()
		return crew.CLI == "claude" && crew.Picture > 0 && details(crew).Live
	})
	picture := func() []byte {
		var data []byte
		api("GET", "/users/"+crew.ID+"/image", nil, &data)
		return data
	}
	original := picture()
	if len(original) == 0 {
		t.Fatal("missing image")
	}
	initial := details(crew)
	if !initial.Live || initial.Report.Repo != "project" || initial.Report.CWD != "" || crew.Model != "" {
		t.Fatal("crew runtime or privacy defaults")
	}
	stopMaster := start("master")
	defer func() { stopMaster() }()
	until("master display, resources and live crew", func() bool {
		members()
		if master.HostName != "lab" || master.OS == "" || master.Arch == "" {
			return false
		}
		e := details(master)
		return e.Live && e.Report.DiskTotal != nil && len(e.Report.IPs) == 0 && slices.Equal(e.Report.Agents, []string{crew.Codename})
	})
	target := "/agentcrew/members/" + crew.ID
	api("PUT", target+"/avatar", art(color.RGBA{R: 255, A: 255}), nil)
	members()
	if !crew.Override {
		t.Fatal("owner override")
	}
	override := crew.Picture
	if err := os.Remove(icon); err != nil {
		t.Fatal(err)
	}
	api("POST", target+"/sessions/revoke", nil, nil)
	until("session exchanged, runtime restored, owner image preserved", func() bool {
		members()
		e := details(crew)
		return e.Live && e.At > initial.At && crew.Override && crew.Picture == override
	})
	api("DELETE", target+"/avatar", nil, nil)
	members()
	until("removing the owner override reveals fallback after automatic deletion", func() bool {
		members()
		return !crew.Override && crew.Picture != override && !bytes.Equal(original, picture())
	})
	var list []entry
	api("GET", "/agentcrew/dashboard", nil, &list)
	if len(list) != 2 {
		t.Fatal("expected two members")
	}
	for _, e := range list {
		if !e.Live || e.Report.CWD != "" || e.Report.Task != "" || e.Report.MemoryTotal != nil || len(e.Report.IPs) > 0 {
			t.Fatal("dashboard visibility")
		}
	}
	stopCrew()
	stopCrew = nil
	api("POST", target+"/sessions/revoke", nil, nil)
	if details(crew).Live {
		t.Fatal("revoked session still live")
	}
	// Restart the master to force a new scan with the crew stopped.
	oldReport := details(master).At
	stopMaster()
	stopMaster = start("master")
	until("stopped crew remains wakeable", func() bool {
		e := details(master)
		return e.Live && e.At > oldReport && slices.Contains(e.Report.Agents, crew.Codename)
	})
	var rooms []struct {
		Master bool   `json:"is_master"`
		ID     string `json:"channel_id"`
	}
	api("GET", "/agentcrew/rooms", nil, &rooms)
	var room string
	for _, r := range rooms {
		if r.Master {
			room = r.ID
		}
	}
	if room == "" {
		t.Fatal("missing master room")
	}
	var stopped bool
	defer func() {
		if !stopped {
			_ = command("stop", crew.Codename).Run()
		}
	}()
	api("POST", "/posts", map[string]string{"channel_id": room, "message": fmt.Sprintf("@%s %s", master.Codename, crew.Codename)}, nil)
	until("same member online after owner room request", func() bool { return details(crew).Live })
	until("master acknowledged successful wake", func() bool {
		var list struct {
			Posts map[string]struct {
				User    string `json:"user_id"`
				Message string
			}
		}
		api("GET", "/channels/"+room+"/posts", nil, &list)
		for _, p := range list.Posts {
			if p.User == master.ID && strings.Contains(p.Message, "is back online") && strings.Contains(p.Message, crew.Codename) {
				return true
			}
		}
		return false
	})

	// Keep one master process across both accounts. Observe the room via its
	// local socket because server reports can remain visible for three minutes.
	if err := command("stop", crew.Codename).Run(); err != nil {
		t.Fatal(err)
	}
	stopped = true
	api("POST", target+"/sessions/revoke", nil, nil)
	socket := filepath.Join(dir, "s", "agentcrew", "master.sock")
	status := func() localmaster.Reply {
		t.Helper()
		reply, err := localmaster.Ask(ctx, socket, localmaster.Request{Do: localmaster.DoStatus})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	checkSocket := func(allowed bool) {
		t.Helper()
		if crew.OwnerID == "" {
			t.Fatal("missing owner")
		}
		req := localmaster.Request{Do: localmaster.DoStatus, Server: site, OwnerID: crew.OwnerID, Name: crew.Codename}
		reply, err := localmaster.Ask(ctx, socket, req)
		if err != nil || reply.Result != localmaster.Listed || (!allowed && len(reply.Agents) != 0) ||
			(allowed && (len(reply.Agents) != 1 || reply.Agents[0].Codename != crew.Codename)) {
			t.Fatalf("account A socket list: allowed=%v, count=%d, err=%v", allowed, len(reply.Agents), err)
		}
		if !allowed {
			req.Do = localmaster.DoWake
			reply, err = localmaster.Ask(ctx, socket, req)
			if err != nil || reply.Result != localmaster.Unknown {
				t.Fatalf("stale wake: result=%s, err=%v", reply.Result, err)
			}
		}
	}
	checkSocket(true)
	originalMaster := master
	pid := status().PID
	reported := details(master).At
	secondKey := newAccount()
	login(secondKey)
	until("account B takes over the same master without A's crew", func() bool {
		members()
		if master.ID == originalMaster.ID {
			return false
		}
		e := details(master)
		local := status()
		return local.PID == pid && local.Room == master.Codename && e.Live && len(e.Report.Agents) == 0
	})
	checkSocket(false)
	// Same project, different login. Fail before launching the terminal.
	wrong := command("claude", "--continue")
	out, err := wrong.CombinedOutput()
	if err == nil || !bytes.Contains(out, []byte("the current login does not match the saved session")) {
		t.Fatalf("cross-account --continue did not reject the saved session: %v", err)
	}
	t.Log("account B cannot continue account A's session")
	token = firstOwner
	if details(originalMaster).At != reported {
		t.Fatal("account A received another report")
	}
	api("POST", "/posts", map[string]string{"channel_id": room, "message": "@" + originalMaster.Codename + " " + crew.Codename}, nil)
	if err := os.Remove(loginFile); err != nil {
		t.Fatal(err)
	}
	until("logout disconnects B", func() bool { return status().Room == "" })
	checkSocket(false)
	login(firstKey)
	until("account A reconnects after logout", func() bool {
		e := details(originalMaster)
		local := status()
		return local.PID == pid && local.Room == originalMaster.Codename && e.Live && e.At > reported && slices.Equal(e.Report.Agents, []string{crew.Codename})
	})
	checkSocket(true)
	if details(crew).Live {
		t.Fatal("replayed a wake from the signed-out interval")
	}
	stopCrew = start("claude", "--continue")
	until("account A resumes the original crew with --continue", func() bool {
		return details(crew).Live
	})
}
