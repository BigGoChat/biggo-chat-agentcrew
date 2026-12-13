//go:build linux || darwin

// Package pty opens pseudo-terminals and switches a terminal to raw mode,
// with nothing but the system calls: what a session needs to keep running
// after the terminal it was started in has gone.
//
// The calls differ from one system to the next, and each is written for
// the systems it was run on. Elsewhere Supported is false and nothing here
// works: a session then stays on the terminal it was started in.
package pty

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

// Supported reports whether this system has pseudo-terminals as this
// package knows them.
const Supported = true

// Size is a terminal's size in character cells.
type Size struct{ Rows, Cols uint16 }

// winsize is struct winsize of <sys/ioctl.h>.
type winsize struct{ row, col, xpixel, ypixel uint16 }

func ioctl(fd, request, arg uintptr) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, request, arg); errno != 0 {
		return errno
	}
	return nil
}

// Start runs the command on a new pseudo-terminal of the given size, as
// the leader of a session of its own with that terminal as its controlling
// terminal, and returns the side the caller reads the screen from and
// writes the keys to.
func Start(cmd *exec.Cmd, size Size) (*os.File, error) {
	master, slaveName, err := Open()
	if err != nil {
		return nil, err
	}
	slave, err := os.OpenFile(slaveName, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, err
	}
	defer slave.Close()
	if err := SetSize(master, size); err != nil {
		master.Close()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
	cmd.SysProcAttr.Setctty = true
	cmd.SysProcAttr.Ctty = 0 // the child's stdin
	if err := cmd.Start(); err != nil {
		master.Close()
		return nil, err
	}
	return master, nil
}

// SetSize tells the terminal its size; the programs on it get SIGWINCH
// when it differs from the size it had.
func SetSize(f *os.File, size Size) error {
	ws := winsize{row: size.Rows, col: size.Cols}
	return ioctl(f.Fd(), syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&ws)))
}

// GetSize is the size of the terminal f is open on.
func GetSize(f *os.File) (Size, error) {
	var ws winsize
	if err := ioctl(f.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&ws))); err != nil {
		return Size{}, err
	}
	return Size{Rows: ws.row, Cols: ws.col}, nil
}

// IsTerminal reports whether f is open on a terminal.
func IsTerminal(f *os.File) bool {
	var t syscall.Termios
	return ioctl(f.Fd(), getTermios, uintptr(unsafe.Pointer(&t))) == nil
}

// MakeRaw puts the terminal in raw mode: every key goes to the reader as
// it is typed, nothing is echoed, and Ctrl-C is a byte and not a signal.
// The returned function puts back what was there.
func MakeRaw(f *os.File) (restore func(), err error) {
	var old syscall.Termios
	if err := ioctl(f.Fd(), getTermios, uintptr(unsafe.Pointer(&old))); err != nil {
		return nil, err
	}
	raw := old
	raw.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP |
		syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	raw.Oflag &^= syscall.OPOST
	raw.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Cflag &^= syscall.CSIZE | syscall.PARENB
	raw.Cflag |= syscall.CS8
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if err := ioctl(f.Fd(), setTermios, uintptr(unsafe.Pointer(&raw))); err != nil {
		return nil, err
	}
	return func() { _ = ioctl(f.Fd(), setTermios, uintptr(unsafe.Pointer(&old))) }, nil
}
