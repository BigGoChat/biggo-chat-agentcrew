package detach

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/pty"
)

func TestModesAreRestoredAndReset(t *testing.T) {
	var m modes
	// Split in the middle of sequences, as reads from a terminal are.
	for _, chunk := range []string{
		"\x1b[?1049h\x1b[?10", "00;1006h\x1b[?25l\x1b[?2004h",
		"\x1b]0;a title with \x1b[?47h in it\x07",
		"\x1b[>1u\x1b[?2026h\x1b=", "\x1b[>4;2m\x1b[?1000l",
	} {
		m.feed([]byte(chunk))
	}
	if !m.onAlternateScreen() {
		t.Error("the alternate screen was entered")
	}
	if got, want := string(m.restore()), "\x1b[?1049h\x1b[?25l\x1b[?1006h\x1b[?2004h\x1b=\x1b[>1u\x1b[>4;2m"; got != want {
		t.Errorf("restore\n got %q\nwant %q", got, want)
	}
	if got, want := string(m.reset()), "\x1b[0m\x1b[?25h\x1b[?1006l\x1b[?2004l\x1b[?2026l\x1b[?1049l\x1b>\x1b[<1u\x1b[>4m"; got != want {
		t.Errorf("reset\n got %q\nwant %q", got, want)
	}

	m.feed([]byte("\x1b[<1u\x1b[?1049l\x1b[?25h\x1b[?1006l\x1b[?2004l\x1b[?2026l\x1b>\x1b[>4m"))
	if got := string(m.restore()); got != "" {
		t.Errorf("a program that put everything back leaves nothing to restore, got %q", got)
	}
	if got := string(m.reset()); got != "\x1b[0m" {
		t.Errorf("and nothing to reset, got %q", got)
	}
}

func TestDetachKeyIsTakenOutOfWhatIsTyped(t *testing.T) {
	for typed, want := range map[string]string{
		"abc":              "abc",
		"ab\x1ccd":         "ab",
		"\x1c":             "",
		"ab\x1b[92;5ucd":   "ab",
		"\x1b[92;5u\x1c":   "",
		"\x1b[A\x1b[92;6u": "\x1b[A\x1b[92;6u",
	} {
		got, leave := beforeDetachKey([]byte(typed))
		if string(got) != want || leave != (len(want) != len(typed)) {
			t.Errorf("%q: got %q, %v", typed, got, leave)
		}
	}
}

// hold runs a shell script the way a session is held and returns where to
// reach it and what Serve returned once it is over.
func hold(t *testing.T, script string, firstAttach time.Duration) (string, chan int) {
	t.Helper()
	if !pty.Supported {
		t.Skip("no pseudo-terminals on this system")
	}
	// A socket's address is short; the test's own directory may not be,
	// nor the system's directory for temporary files.
	dir, err := os.MkdirTemp("/tmp", "detach-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done, ended := make(chan int, 1), make(chan struct{})
	go func() {
		defer close(ended)
		code, err := Serve(ctx, Options{
			Socket:      socket,
			Command:     exec.Command("sh", "-c", script),
			Info:        Info{Name: "test", CLI: "sh", Dir: dir},
			FirstAttach: firstAttach,
			Size:        pty.Size{Rows: 24, Cols: 80},
		})
		if err != nil {
			t.Error(err)
		}
		done <- code
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-ended:
		case <-time.After(15 * time.Second):
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := Query(socket); err == nil {
			return socket, done
		}
		if time.Now().After(deadline) {
			t.Fatal("the session never came up")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// dial attaches the way a terminal does, without a terminal.
func dial(t *testing.T, socket string, size pty.Size) net.Conn {
	t.Helper()
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := conn.Write(sizeFrame(frameAttach, size)); err != nil {
		t.Fatal(err)
	}
	return conn
}

// until reads what the session sends until the output holds want, or a
// frame of the given kind arrives when want is empty.
func until(t *testing.T, conn net.Conn, want string, kind byte) string {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var seen bytes.Buffer
	for {
		got, payload, err := readFrame(conn)
		if err != nil {
			t.Fatalf("waiting for %q %q: %v (saw %q)", want, kind, err, seen.String())
		}
		if got == frameOutput {
			seen.Write(payload)
		}
		if want == "" && got == kind || want != "" && strings.Contains(seen.String(), want) {
			return seen.String()
		}
	}
}

const echoLines = `printf 'ready\n'; while read line; do printf 'got %s\n' "$line"; done`

func TestSessionOutlivesItsTerminal(t *testing.T) {
	socket, _ := hold(t, echoLines, 0)

	first := dial(t, socket, pty.Size{Rows: 24, Cols: 80})
	first.Write(frame(frameInput, []byte("one\n")))
	until(t, first, "got one", 0)
	if info, err := Query(socket); err != nil || !info.Attached || info.Name != "test" {
		t.Fatalf("attached: %+v %v", info, err)
	}

	// The terminal is closed without a word, as a window is.
	first.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err := Query(socket)
		if err != nil {
			t.Fatal("the session went with its terminal:", err)
		}
		if !info.Attached {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still counted as attached")
		}
		time.Sleep(10 * time.Millisecond)
	}

	second := dial(t, socket, pty.Size{Rows: 30, Cols: 100})
	second.Write(frame(frameInput, []byte("two\n")))
	until(t, second, "got two", 0)

	second.Write(frame(frameDetach, nil))
	until(t, second, "", frameDetached)
	if _, err := Query(socket); err != nil {
		t.Fatal("the session went with the detach:", err)
	}
}

func TestSecondTerminalTakesOver(t *testing.T) {
	socket, _ := hold(t, echoLines, 0)
	first := dial(t, socket, pty.Size{Rows: 24, Cols: 80})
	first.Write(frame(frameInput, []byte("first\n")))
	until(t, first, "got first", 0)
	second := dial(t, socket, pty.Size{Rows: 24, Cols: 80})
	until(t, first, "", frameTaken)
	second.Write(frame(frameInput, []byte("mine\n")))
	until(t, second, "got mine", 0)
}

func TestSessionStartsAtTheSizeOfItsFirstTerminal(t *testing.T) {
	socket, done := hold(t, `stty size; exit 3`, 10*time.Second)
	conn := dial(t, socket, pty.Size{Rows: 33, Cols: 111})
	if seen := until(t, conn, "", frameExit); !strings.Contains(seen, "33 111") {
		t.Errorf("stty size said %q", seen)
	}
	select {
	case code := <-done:
		if code != 3 {
			t.Errorf("exit code %d, want 3", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")
	}
	if _, err := os.Stat(socket); !os.IsNotExist(err) {
		t.Error("the socket was left behind")
	}
}

func TestAttachedTerminalIsToldToDrawAgain(t *testing.T) {
	// The program says so each time its terminal changes size.
	socket, _ := hold(t, `trap 'printf "drew %s\n" "$(stty size)"' WINCH; while :; do sleep 0.05; done`, 0)
	first := dial(t, socket, pty.Size{Rows: 24, Cols: 80})
	until(t, first, "drew 24 80", 0)
	first.Close()
	// The same size again: the program is told all the same.
	second := dial(t, socket, pty.Size{Rows: 24, Cols: 80})
	until(t, second, "drew 24 80", 0)
}

func TestStopEndsTheSessionAndListForgetsIt(t *testing.T) {
	socket, done := hold(t, echoLines, 0)
	dir := filepath.Dir(socket)
	if err := SetCodename(socket, "work-abc123"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		held := List(dir)
		if len(held) == 1 && held[0].Label() == "work-abc123" && held[0].Socket == socket {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("list: %+v", held)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := Stop(socket); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the session did not end")
	}
	if held := List(dir); len(held) != 0 {
		t.Errorf("still listed: %+v", held)
	}

	// A socket nothing listens at is a leftover.
	stale := filepath.Join(dir, "stale.sock")
	listener, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	listener.Close()
	if held := List(dir); len(held) != 0 {
		t.Errorf("listed a leftover: %+v", held)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("the leftover socket was kept")
	}
}

// The whole way, with a terminal: Attach puts it in raw mode, passes the
// keys, leaves at the detach key and puts the terminal back.
func TestAttachOnATerminal(t *testing.T) {
	socket, done := hold(t, echoLines+`; exit 7`, 0)
	master, name, err := pty.Open()
	if err != nil {
		t.Skip("no pseudo-terminal here:", err)
	}
	defer master.Close()
	tty, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	if err := pty.SetSize(master, pty.Size{Rows: 20, Cols: 70}); err != nil {
		t.Fatal(err)
	}
	screen := make(chan string, 64)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				screen <- string(buf[:n])
			}
			if err != nil {
				close(screen)
				return
			}
		}
	}()
	see := func(want string) {
		t.Helper()
		var seen string
		timeout := time.After(10 * time.Second)
		for !strings.Contains(seen, want) {
			select {
			case s := <-screen:
				seen += s
			case <-timeout:
				t.Fatalf("the terminal never showed %q, only %q", want, seen)
			}
		}
	}
	type result struct {
		outcome Outcome
		code    int
	}
	attach := func() chan result {
		left := make(chan result, 1)
		go func() {
			outcome, code, _ := Attach(socket, tty, tty)
			left <- result{outcome, code}
		}()
		return left
	}

	left := attach()
	master.Write([]byte("typed\r"))
	see("got typed")
	master.Write([]byte{DetachKey})
	if got := <-left; got.outcome != Detached {
		t.Fatalf("outcome %v, want Detached", got.outcome)
	}
	if _, err := Query(socket); err != nil {
		t.Fatal("the session went with the detach:", err)
	}

	left = attach()
	master.Write([]byte("again\r"))
	see("got again")
	master.Write([]byte{4}) // Ctrl-D: the end of what the script reads
	if got := <-left; got.outcome != Exited || got.code != 7 {
		t.Fatalf("got %+v, want Exited with 7", got)
	}
	<-done
}

func TestSessionHeldWithoutATerminalSaysWhenItIsOnline(t *testing.T) {
	socket, _ := hold(t, "sleep 30", 0)
	if info, err := Query(socket); err != nil || info.Online {
		t.Fatalf("before the bridge is connected: %+v, %v", info, err)
	}
	for _, online := range []bool{true, false, true} {
		if err := ReportConnection(socket, online, true); err != nil {
			t.Fatal(err)
		}
		if info, err := Query(socket); err != nil || info.Online != online || !info.Fresh {
			t.Fatalf("after online=%v: %+v, %v", online, info, err)
		}
	}
}

func TestWhatNobodySawIsHandedOverWhenTheSessionEnds(t *testing.T) {
	if !pty.Supported {
		t.Skip("no pseudo-terminals on this system")
	}
	dir, err := os.MkdirTemp("/tmp", "detach-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	var unseen []byte
	code, err := Serve(context.Background(), Options{
		Socket:  filepath.Join(dir, "s.sock"),
		Command: exec.Command("sh", "-c", "echo cannot open the conversation; exit 3"),
		Info:    Info{Name: "test", CLI: "sh", Dir: dir},
		Unseen:  func(output []byte) { unseen = append(unseen, output...) },
	})
	if err != nil || code != 3 {
		t.Fatalf("Serve = %d, %v", code, err)
	}
	if !strings.Contains(string(unseen), "cannot open the conversation") {
		t.Errorf("what nobody saw = %q", unseen)
	}
}

func TestQuestionAskedWithNobodyThereIsAnswered(t *testing.T) {
	if !pty.Supported {
		t.Skip("no pseudo-terminals on this system")
	}
	dir, err := os.MkdirTemp("/tmp", "detach-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	var unseen []byte
	asked := 0
	code, err := Serve(context.Background(), Options{
		Socket:  filepath.Join(dir, "s.sock"),
		Command: exec.Command("sh", "-c", "printf 'go on? '; read answer; echo \"got $answer\"; [ \"$answer\" = yes ]"),
		Info:    Info{Name: "test", CLI: "sh", Dir: dir},
		Unseen:  func(output []byte) { unseen = append(unseen, output...) },
		Answer: func(output []byte) []byte {
			if asked == 0 && strings.Contains(string(output), "go on?") {
				asked++
				return []byte("yes\n")
			}
			return nil
		},
	})
	if err != nil || code != 0 {
		t.Fatalf("Serve = %d, %v; the session wrote %q", code, err, unseen)
	}
	if !strings.Contains(string(unseen), "got yes") {
		t.Errorf("the session wrote %q", unseen)
	}
}
