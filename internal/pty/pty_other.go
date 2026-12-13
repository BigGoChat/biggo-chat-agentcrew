//go:build !linux && !darwin

// Package pty opens pseudo-terminals and switches a terminal to raw mode.
// It is written for Linux and macOS; on this system Supported is false
// and nothing here works, so a session stays on the terminal it was
// started in.
package pty

import (
	"errors"
	"os"
	"os/exec"
)

// Supported reports whether this system has pseudo-terminals as this
// package knows them.
const Supported = false

// Size is a terminal's size in character cells.
type Size struct{ Rows, Cols uint16 }

var errUnsupported = errors.New("pty: not supported on this system")

func Open() (*os.File, string, error)                  { return nil, "", errUnsupported }
func Start(cmd *exec.Cmd, size Size) (*os.File, error) { return nil, errUnsupported }
func SetSize(f *os.File, size Size) error              { return errUnsupported }
func GetSize(f *os.File) (Size, error)                 { return Size{}, errUnsupported }
func IsTerminal(f *os.File) bool                       { return false }
func MakeRaw(f *os.File) (func(), error)               { return nil, errUnsupported }
