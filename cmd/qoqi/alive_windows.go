package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// stillActive is what Windows gives as the exit code of a process that
// has not ended (STILL_ACTIVE).
const stillActive = 259

// alive reports whether a process is running. Windows has no signal 0:
// the process is asked for its exit code, which one still running does
// not have yet. One that belongs to another user is there all the same.
func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return true
	}
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	var code uint32
	if err := windows.GetExitCodeProcess(process, &code); err != nil {
		return false
	}
	return code == stillActive
}
