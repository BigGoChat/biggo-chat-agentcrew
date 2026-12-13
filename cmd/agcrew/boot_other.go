//go:build !linux && !darwin

package main

// bootID is not known on this system: a process id is taken as it is.
func bootID() string { return "" }
