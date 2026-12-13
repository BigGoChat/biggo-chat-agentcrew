package main

import (
	"os"
	"strings"
)

// bootID changes each time the machine starts, so that a process id
// written down before a restart is not taken for a process of today.
func bootID() string {
	id, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(id))
}
