package report

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
)

type Display struct {
	CLI      string `json:"cli,omitempty"`
	Model    string `json:"model,omitempty"`
	HostName string `json:"host_name,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	OS       string `json:"os,omitempty"`
	Arch     string `json:"arch,omitempty"`
}

type Runtime struct {
	State        string   `json:"state,omitempty"`
	Repo         string   `json:"repo,omitempty"`
	CWD          string   `json:"cwd,omitempty"`
	Task         string   `json:"task,omitempty"`
	Summary      string   `json:"summary,omitempty"`
	ContextUsed  *int64   `json:"context_used,omitempty"`
	ContextLimit *int64   `json:"context_limit,omitempty"`
	TokensUsed   *int64   `json:"tokens_used,omitempty"`
	Quota        string   `json:"quota,omitempty"`
	Agents       []string `json:"agents,omitempty"`
	CPUPercent   *float64 `json:"cpu_percent,omitempty"`
	MemoryUsed   *int64   `json:"memory_used,omitempty"`
	MemoryTotal  *int64   `json:"memory_total,omitempty"`
	DiskFree     *int64   `json:"disk_free,omitempty"`
	DiskTotal    *int64   `json:"disk_total,omitempty"`
	IPs          []string `json:"ips,omitempty"`
}

type Reporter struct {
	mu             sync.Mutex
	display        Display
	activity       Runtime
	waiting        bool
	thread         string
	lastAction     string
	agents         func() []string
	current        func() bool
	dir            string
	runtimeChanged chan struct{}
	displayChanged chan struct{}
	avatarChanged  chan struct{}
}

func newReporter() *Reporter {
	return &Reporter{
		runtimeChanged: make(chan struct{}, 1),
		displayChanged: make(chan struct{}, 1),
		avatarChanged:  make(chan struct{}, 1),
	}
}

func Crew(cli string) *Reporter {
	r := newReporter()
	r.display.CLI = cli
	r.dir, _ = os.Getwd()
	return r
}

func Master(custom, dir string, current func() bool, agents func() []string) *Reporter {
	r := newReporter()
	r.display = hostDisplay(custom)
	r.dir = dir
	r.agents = agents
	r.current = current
	return r
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Refresh after every exchange, including when a REST call replaced the
// session. The server clears the model and runtime on exchange.
func (r *Reporter) Refresh() {
	signal(r.runtimeChanged)
	signal(r.displayChanged)
	signal(r.avatarChanged)
}

// Never reauthenticate or follow redirects on behalf of a report. A failure
// here must not replace the session used by chat or forward a private body.
var sender = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (r *Reporter) send(ctx context.Context, c *chat.Client, route, typ string, data []byte) bool {
	token := c.Token()
	if token == "" {
		return false
	}
	method := http.MethodPut
	if data == nil {
		method = http.MethodDelete
	}
	req, err := http.NewRequestWithContext(ctx, method, c.ServerURL+"/api/v4/agentcrew/members/me/"+route, bytes.NewReader(data))
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if typ != "" {
		req.Header.Set("Content-Type", typ)
	}
	// A different owner may have signed in during the system sample.
	if ctx.Err() != nil || r.current != nil && !r.current() {
		return false
	}
	res, err := sender.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}

// One worker per endpoint. Snapshots are taken after the previous request
// returns, so a slow request can never overwrite a later change.
func watch(ctx context.Context, changed chan struct{}, interval time.Duration, update func(bool)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			update(true)
		case <-changed:
			// Coalesce bursts (in particular token updates while streaming).
			select {
			case <-ctx.Done():
				return
			case <-time.After(250 * time.Millisecond):
			}
			select {
			case <-changed:
			default:
			}
			update(false)
		}
	}
}

func (r *Reporter) Run(ctx context.Context, c *chat.Client) {
	var workers sync.WaitGroup
	defer workers.Wait()
	workers.Go(func() {
		var sent Display
		ok := false
		watch(ctx, r.displayChanged, time.Minute, func(periodic bool) {
			r.mu.Lock()
			d := r.display
			r.mu.Unlock()
			if periodic && ok && sent == d {
				return
			}
			data, _ := json.Marshal(d)
			ok = r.send(ctx, c, "display", "application/json", data)
			sent = d
		})
	})
	var repo, cwd string
	var sample sampler
	if r.agents == nil {
		root := projectRoot(r.dir)
		if root != "" {
			repo = label(filepath.Base(root))
		}
		if os.Getenv("AGENTCREW_REPORT_CWD") == "1" {
			cwd = singleLine(r.dir, 1024)
		}
		workers.Go(func() {
			// Pin this directory for the whole session. A later rename or
			// replacement of the project path cannot redirect the scan.
			var tree *os.Root
			defer func() {
				if tree != nil {
					tree.Close()
				}
			}()
			original, err := os.Stat(root)
			if err != nil {
				return
			}
			var last [32]byte
			watch(ctx, r.avatarChanged, time.Minute, func(periodic bool) {
				if tree == nil {
					opened, err := os.OpenRoot(root)
					if err != nil {
						return
					}
					actual, err := opened.Stat(".")
					if err != nil || !os.SameFile(original, actual) {
						opened.Close()
						return
					}
					tree = opened
				}
				data, typ, known := avatar(tree, filepath.Base(root))
				if !known {
					return
				}
				sum := sha256.Sum256(data)
				if periodic && last == sum {
					return
				}
				if r.send(ctx, c, "avatar", typ, data) {
					last = sum
				} else {
					last = [32]byte{}
				}
			})
		})
	} else {
		// Sample once before the first heartbeat to get an interval for CPU.
		sample.sample(&Runtime{})
	}
	interval := time.Minute
	if r.agents != nil {
		interval = 10 * time.Second
	}
	var sentAt time.Time
	var previous []string
	watch(ctx, r.runtimeChanged, interval, func(periodic bool) {
		if c.Token() == "" {
			return
		}
		r.mu.Lock()
		snapshot := r.activity
		if r.waiting {
			snapshot.State = "waiting_approval"
			snapshot.Task = i18n.T("Waiting for tool approval")
		}
		r.mu.Unlock()
		snapshot.Repo, snapshot.CWD = repo, cwd
		if r.agents != nil {
			snapshot.Agents = names(r.agents())
			if periodic && time.Since(sentAt) < 55*time.Second && slices.Equal(previous, snapshot.Agents) {
				return
			}
			previous = snapshot.Agents
			sample.sample(&snapshot)
			disk(r.dir, &snapshot)
			if os.Getenv("AGENTCREW_REPORT_IPS") == "1" {
				snapshot.IPs = addresses()
			}
		}
		data, _ := json.Marshal(snapshot)
		if len(data) <= 64<<10 {
			r.send(ctx, c, "runtime", "application/json", data)
			sentAt = time.Now()
		}
	})
}
