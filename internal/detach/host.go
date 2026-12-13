// Package detach keeps a session's terminal apart from the terminal the
// person looks at it through, the way screen and tmux do: the session runs
// on a pseudo-terminal held by a process of its own, and a terminal
// attaches to that process over a socket, leaves, and comes back.
package detach

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/pty"
)

// Info describes a session that is being held.
type Info struct {
	LoginID    string `json:"login_id,omitempty"`
	SessionKey string `json:"session_key,omitempty"`
	Name       string `json:"name"`
	Codename   string `json:"codename,omitempty"`
	// Online follows the live socket, even while the CLI stays open.
	Fresh    bool      `json:"fresh,omitempty"`
	Online   bool      `json:"online,omitempty"`
	CLI      string    `json:"cli"`
	Dir      string    `json:"dir"`
	PID      int       `json:"pid"`
	Started  time.Time `json:"started"`
	Attached bool      `json:"attached"`
	// Socket is where it was found; List fills it in.
	Socket string `json:"-"`
}

// Label is the name to call the session by: the agent's codename once the
// session is online, the name it was started under before that.
func (i Info) Label() string {
	if i.Codename != "" {
		return i.Codename
	}
	return i.Name
}

// Options is what Serve holds a session with.
type Options struct {
	Socket  string
	Command *exec.Cmd // not started yet
	Info    Info      // Name, CLI and Dir
	// FirstAttach is how long to wait for the terminal that started the
	// session, so that the session starts at that terminal's size and
	// nothing it prints is lost. Zero starts at once, at Size.
	FirstAttach time.Duration
	Size        pty.Size
	// Unseen is given what the session wrote last when it ends without a
	// terminal having been attached since: nobody saw why it ended.
	Unseen func(output []byte)
	// Answer is asked, each time the session writes with no terminal
	// attached, what to type for it: it is given the end of what nobody
	// saw and returns the keys, or nil. It is how a question the session
	// stops at is answered when nobody is there. It is called from one
	// goroutine.
	Answer func(unseen []byte) (keys []byte)
}

// answerDelay is how long after a question was drawn its answer is typed:
// a program draws its question a moment before it reads keys.
const answerDelay = 300 * time.Millisecond

// unseenKept is how much of what nobody saw is kept for Options.Unseen.
const unseenKept = 8 << 10

// How long a terminal gets to take what the session wrote before it is
// given up on, and how long a session gets to end when asked to.
const (
	writeTimeout = 10 * time.Second
	stopGrace    = 10 * time.Second
)

type host struct {
	mu       sync.Mutex
	info     Info
	modes    modes
	master   *os.File
	process  *os.Process
	size     pty.Size
	terminal *terminal
	// unseen is the end of what the session wrote while no terminal was
	// attached; a terminal attaching empties it.
	unseen   []byte
	answer   func(unseen []byte) []byte
	waiting  []net.Conn // those that asked for the end and wait for it
	attached chan struct{}
	stopped  chan struct{}
	stopOnce sync.Once
}

// terminal is one attached terminal.
type terminal struct {
	conn  net.Conn
	write sync.Mutex
}

func (t *terminal) send(data []byte) error {
	t.write.Lock()
	defer t.write.Unlock()
	_ = t.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err := t.conn.Write(data)
	return err
}

// finish sends the last of it and hangs up.
func (t *terminal) finish(data []byte) {
	_ = t.send(data)
	_ = t.conn.Close()
}

// Serve runs the command on a pseudo-terminal and holds it until the
// command ends, serving the terminals that attach at the socket meanwhile.
// It returns the command's exit code. Cancelling ctx ends the session.
func Serve(ctx context.Context, opts Options) (int, error) {
	// A socket file left by a process that is gone would refuse the name.
	if _, err := Query(opts.Socket); errors.Is(err, syscall.ECONNREFUSED) {
		_ = os.Remove(opts.Socket)
	} else if !errors.Is(err, os.ErrNotExist) {
		return 1, errors.New("detach: a session is already held at " + opts.Socket)
	}
	listener, err := net.Listen("unix", opts.Socket)
	if err != nil {
		return 1, err
	}
	defer os.Remove(opts.Socket)
	defer listener.Close()
	if err := os.Chmod(opts.Socket, 0o600); err != nil {
		return 1, err
	}

	h := &host{info: opts.Info, size: opts.Size, answer: opts.Answer, attached: make(chan struct{}, 1), stopped: make(chan struct{})}
	h.info.PID, h.info.Started = os.Getpid(), time.Now()
	if h.size.Rows == 0 || h.size.Cols == 0 {
		h.size = pty.Size{Rows: 40, Cols: 120}
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go h.serve(conn)
		}
	}()
	go func() {
		select {
		case <-ctx.Done():
			h.stop()
		case <-h.stopped:
		}
	}()

	if opts.FirstAttach > 0 {
		select {
		case <-h.attached:
		case <-time.After(opts.FirstAttach):
			return 1, errors.New("detach: no terminal attached")
		case <-h.stopped:
			return 1, nil
		}
	}

	h.mu.Lock()
	master, err := pty.Start(opts.Command, h.size)
	if err != nil {
		h.mu.Unlock()
		return 1, err
	}
	h.master, h.process = master, opts.Command.Process
	h.mu.Unlock()
	defer func() {
		// Under the lock: a resize must not meet a closed terminal.
		h.mu.Lock()
		h.master = nil
		h.mu.Unlock()
		master.Close()
	}()

	drained := make(chan struct{})
	go func() {
		defer close(drained)
		buf := make([]byte, 32<<10)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				h.output(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	code := 0
	if err := opts.Command.Wait(); err != nil {
		code = 1
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() >= 0 {
			code = exit.ExitCode()
		}
	}
	h.stopOnce.Do(func() { close(h.stopped) })
	// What the command wrote last is still on its way. A process it left
	// behind may hold the terminal open for good, so not for long.
	select {
	case <-drained:
	case <-time.After(500 * time.Millisecond):
	}

	h.mu.Lock()
	last, waiting, unseen := h.terminal, h.waiting, h.unseen
	h.terminal, h.waiting = nil, nil
	reset := h.modes.reset()
	h.mu.Unlock()
	if opts.Unseen != nil && len(unseen) > 0 {
		opts.Unseen(unseen)
	}
	if last != nil {
		var status [4]byte
		binary.BigEndian.PutUint32(status[:], uint32(code))
		last.finish(append(frame(frameOutput, reset), frame(frameExit, status[:])...))
	}
	for _, conn := range waiting {
		conn.Close()
	}
	return code, nil
}

// output is what the session wrote: followed for the modes it sets, and
// passed to the terminal that is attached. With none attached it is read
// all the same, or the session would stop at a full buffer.
func (h *host) output(data []byte) {
	h.mu.Lock()
	h.modes.feed(data)
	t := h.terminal
	var unseen []byte
	if t == nil {
		h.unseen = append(h.unseen, data...)
		if over := len(h.unseen) - unseenKept; over > 0 {
			h.unseen = append(h.unseen[:0], h.unseen[over:]...)
		}
		if h.answer != nil {
			unseen = append(unseen, h.unseen...)
		}
	}
	h.mu.Unlock()
	if t == nil {
		if unseen != nil {
			if keys := h.answer(unseen); len(keys) > 0 {
				time.AfterFunc(answerDelay, func() { h.typed(keys) })
			}
		}
		return
	}
	if t.send(frame(frameOutput, data)) != nil {
		h.leave(t)
		t.conn.Close()
	}
}

// typed is keys for the session that no terminal sent.
func (h *host) typed(keys []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A terminal that attached meanwhile has somebody at it to answer.
	if h.master != nil && h.terminal == nil {
		_, _ = h.master.Write(keys)
	}
}

func (h *host) leave(t *terminal) {
	h.mu.Lock()
	if h.terminal == t {
		h.terminal = nil
	}
	h.mu.Unlock()
}

// stop ends the session: asks first, the way closing its terminal would,
// and does not take no for an answer.
func (h *host) stop() {
	h.stopOnce.Do(func() { close(h.stopped) })
	h.mu.Lock()
	process := h.process
	h.mu.Unlock()
	if process == nil {
		return
	}
	_ = process.Signal(syscall.SIGTERM)
	time.AfterFunc(stopGrace, func() {
		// The command leads a session of its own: its process group is
		// everything it started that did not move away.
		_ = syscall.Kill(-process.Pid, syscall.SIGKILL)
	})
}

func (h *host) serve(conn net.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, payload, err := readFrame(conn)
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		conn.Close()
		return
	}
	switch kind {
	case frameAttach:
		if size, ok := frameSize(payload); ok {
			h.attach(conn, size)
			return
		}
	case frameInfo:
		h.mu.Lock()
		info := h.info
		info.Attached = h.terminal != nil
		h.mu.Unlock()
		if data, err := json.Marshal(info); err == nil {
			_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			_, _ = conn.Write(frame(frameInfo, data))
		}
	case frameLabel:
		if len(payload) <= 128 {
			h.mu.Lock()
			h.info.Codename = string(payload)
			h.mu.Unlock()
		}
	case frameOnline, frameOffline:
		h.mu.Lock()
		h.info.Online = kind == frameOnline
		h.info.Fresh = string(payload) == "fresh"
		h.mu.Unlock()
	case frameStop:
		h.mu.Lock()
		h.waiting = append(h.waiting, conn)
		h.mu.Unlock()
		h.stop()
		return
	}
	conn.Close()
}

// attach makes conn the terminal the session is shown on, until it leaves
// or another takes its place.
func (h *host) attach(conn net.Conn, size pty.Size) {
	t := &terminal{conn: conn}
	h.mu.Lock()
	if old := h.terminal; old != nil {
		go old.finish(append(frame(frameOutput, h.modes.leave()), frame(frameTaken, nil)...))
	}
	h.terminal = t
	h.unseen = nil
	if h.master == nil {
		// The terminal the session starts on: it starts at this size.
		h.size = size
		select {
		case h.attached <- struct{}{}:
		default:
		}
	} else {
		// This terminal has seen none of it: put it in the state the
		// program left the last one in, and have the program draw again.
		_ = t.send(frame(frameOutput, h.modes.restore()))
		h.redraw(size)
	}
	h.mu.Unlock()

	for {
		kind, payload, err := readFrame(conn)
		if err != nil {
			h.leave(t)
			conn.Close()
			return
		}
		switch kind {
		case frameInput:
			h.mu.Lock()
			master := h.master
			h.mu.Unlock()
			if master != nil {
				_, _ = master.Write(payload)
			}
		case frameResize:
			if size, ok := frameSize(payload); ok {
				h.mu.Lock()
				h.resize(size)
				h.mu.Unlock()
			}
		case frameDetach:
			h.mu.Lock()
			if h.terminal == t {
				h.terminal = nil
			}
			reset := h.modes.leave()
			h.mu.Unlock()
			t.finish(append(frame(frameOutput, reset), frame(frameDetached, nil)...))
			return
		}
	}
}

// resize is called with h.mu held.
func (h *host) resize(size pty.Size) {
	h.size = size
	if h.master != nil {
		_ = pty.SetSize(h.master, size)
	}
}

// redraw makes the program draw its screen again for a terminal of the
// given size. Programs draw again when the size changes, and the system
// only tells them when it really does: for a terminal of the size the
// last one had, the size is changed and changed back. Called with h.mu
// held.
func (h *host) redraw(size pty.Size) {
	if size != h.size || size.Cols < 2 {
		h.resize(size)
		return
	}
	_ = pty.SetSize(h.master, pty.Size{Rows: size.Rows, Cols: size.Cols - 1})
	time.AfterFunc(100*time.Millisecond, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		// Whatever the size is by now, a resize since then included.
		if h.master != nil {
			_ = pty.SetSize(h.master, h.size)
		}
	})
}
