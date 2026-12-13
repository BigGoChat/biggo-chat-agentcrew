package detach

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/pty"
)

// Outcome is how an attached terminal came to leave.
type Outcome int

const (
	// Exited: the session ended.
	Exited Outcome = iota
	// Detached: the person left with the detach key; the session runs on.
	Detached
	// Taken: another terminal attached; the session runs on.
	Taken
	// Lost: the terminal went away, or the connection to the session did.
	Lost
)

// DetachKey leaves the session running and gives the terminal back:
// Ctrl-\. It is looked for in what is typed, in the two ways a terminal
// sends it (the byte, and the keyboard protocol's sequence for it).
const DetachKey = 0x1c

var detachSequences = [][]byte{{DetachKey}, []byte("\x1b[92;5u")}

// Attach shows the session held at the socket on the terminal: what is
// typed there goes to the session and what the session writes comes back,
// until the session ends, the detach key is typed, or the terminal goes
// away. When the session ended, code is its exit code.
func Attach(socket string, tty *os.File, out io.Writer) (outcome Outcome, code int, err error) {
	size, err := pty.GetSize(tty)
	if err != nil {
		return Lost, 0, err
	}
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return Lost, 0, err
	}
	defer conn.Close()
	restore, err := pty.MakeRaw(tty)
	if err != nil {
		return Lost, 0, err
	}
	defer restore()
	if _, err := conn.Write(sizeFrame(frameAttach, size)); err != nil {
		return Lost, 0, err
	}

	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGWINCH, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		for sig := range signals {
			if sig != syscall.SIGWINCH {
				// The terminal is gone. Hanging up is all there is to do:
				// the session stays with the process that holds it.
				conn.Close()
				return
			}
			if size, err := pty.GetSize(tty); err == nil {
				_, _ = conn.Write(sizeFrame(frameResize, size))
			}
		}
	}()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := tty.Read(buf)
			if n > 0 {
				typed, leave := beforeDetachKey(buf[:n])
				if len(typed) > 0 {
					if _, err := conn.Write(frame(frameInput, typed)); err != nil {
						return
					}
				}
				if leave {
					_, _ = conn.Write(frame(frameDetach, nil))
					return
				}
			}
			if err != nil {
				conn.Close()
				return
			}
		}
	}()

	for {
		kind, payload, err := readFrame(conn)
		if err != nil {
			return Lost, 0, err
		}
		switch kind {
		case frameOutput:
			if _, err := out.Write(payload); err != nil {
				return Lost, 0, err
			}
		case frameExit:
			if len(payload) == 4 {
				code = int(binary.BigEndian.Uint32(payload))
			}
			return Exited, code, nil
		case frameDetached:
			return Detached, 0, nil
		case frameTaken:
			return Taken, 0, nil
		}
	}
}

// beforeDetachKey is what was typed before the detach key, and whether the
// key was there.
func beforeDetachKey(typed []byte) ([]byte, bool) {
	at := -1
	for _, sequence := range detachSequences {
		if i := bytes.Index(typed, sequence); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	if at < 0 {
		return typed, false
	}
	return typed[:at], true
}

func ask(socket string, request []byte, timeout time.Duration) (net.Conn, error) {
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(request); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// Query asks the process holding the session at the socket to describe it.
func Query(socket string) (Info, error) {
	conn, err := ask(socket, frame(frameInfo, nil), 3*time.Second)
	if err != nil {
		return Info{}, err
	}
	defer conn.Close()
	kind, payload, err := readFrame(conn)
	if err != nil {
		return Info{}, err
	}
	var info Info
	if kind != frameInfo || json.Unmarshal(payload, &info) != nil {
		return Info{}, errors.New("detach: unexpected answer")
	}
	info.Socket = socket
	return info, nil
}

// SetCodename tells the process holding the session which agent it is.
func SetCodename(socket, codename string) error {
	conn, err := ask(socket, frame(frameLabel, []byte(codename)), 3*time.Second)
	if err != nil {
		return err
	}
	return conn.Close()
}

// ReportConnection waits for the holder to process each transition so
// a fast reconnect cannot overtake a delayed offline report.
func ReportConnection(socket string, online, fresh bool) error {
	kind := byte(frameOffline)
	if online {
		kind = frameOnline
	}
	var data []byte
	if fresh {
		data = []byte("fresh")
	}
	conn, err := ask(socket, frame(kind, data), 3*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = io.Copy(io.Discard, conn)
	return err
}

// Stop ends the session held at the socket and waits until it has ended.
func Stop(socket string) error {
	conn, err := ask(socket, frame(frameStop, nil), stopGrace+5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	// Nothing is sent back: the connection closes when the session is over.
	if _, err := conn.Read(make([]byte, 1)); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		return err
	}
	return nil
}

// List is the sessions held in the directory, oldest first. A socket that
// nothing listens at any more is a leftover and is removed.
func List(dir string) []Info {
	sockets, _ := filepath.Glob(filepath.Join(dir, "*.sock"))
	var held []Info
	for _, socket := range sockets {
		info, err := Query(socket)
		switch {
		case err == nil:
			held = append(held, info)
		case errors.Is(err, syscall.ECONNREFUSED):
			_ = os.Remove(socket)
		}
	}
	sort.Slice(held, func(i, j int) bool { return held[i].Started.Before(held[j].Started) })
	return held
}
