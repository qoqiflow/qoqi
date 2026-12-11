//go:build !windows

package main

import (
	"os"
	"syscall"
)

// alive reports whether a process is running: signal 0 is delivered to
// none, and is refused only for a process that is not there.
func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return process.Signal(syscall.Signal(0)) == nil
}
