package pty

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"
)

const (
	getTermios = syscall.TIOCGETA
	setTermios = syscall.TIOCSETA
)

// Open returns the controlling side of a new pseudo-terminal and the path
// of the side a program runs on.
func Open() (*os.File, string, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, "", err
	}
	if err := ioctl(master.Fd(), syscall.TIOCPTYGRANT, 0); err != nil {
		master.Close()
		return nil, "", err
	}
	if err := ioctl(master.Fd(), syscall.TIOCPTYUNLK, 0); err != nil {
		master.Close()
		return nil, "", err
	}
	// The ioctl number carries the size of the buffer: 128 bytes.
	var name [128]byte
	if err := ioctl(master.Fd(), syscall.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))); err != nil {
		master.Close()
		return nil, "", err
	}
	if end := bytes.IndexByte(name[:], 0); end >= 0 {
		return master, string(name[:end]), nil
	}
	return master, string(name[:]), nil
}
