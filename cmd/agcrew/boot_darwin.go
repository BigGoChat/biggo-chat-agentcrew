package main

import (
	"encoding/hex"
	"syscall"
)

// bootID changes each time the machine starts, so that a process id
// written down before a restart is not taken for a process of today.
func bootID() string {
	at, err := syscall.Sysctl("kern.boottime")
	if err != nil {
		return ""
	}
	return hex.EncodeToString([]byte(at))
}
