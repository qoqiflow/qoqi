// Package runner runs a program the way qoqi run does: with the limits it
// was given, stopped by Ctrl-C where it is, ending the process with the
// status it ends with.
package runner

import (
	"fmt"
	"os"
	"strings"

	"github.com/qoqiflow/qoqi/internal/core"
)

// Limits bounds a run. Zero means the machine's default.
type Limits struct {
	HeapMB   int
	MaxDepth int
}

// InterruptedStatus is what a process stopped by Ctrl-C ends with: 128
// plus the number of the signal.
const InterruptedStatus = 130

// Finish ends a run as qoqi run does: with the failure said on stderr and
// status 1, with the status the program asked for, or with the Int main
// returned.
func Finish(result core.Value, err error, exit func(int)) {
	if err != nil {
		LeaveIfAsked(err, exit)
		fmt.Fprint(os.Stderr, strings.TrimRight(err.Error(), "\n")+"\n")
		exit(1)
		return
	}
	if n, ok := result.(int64); ok {
		exit(int(n & 0xFF))
	}
}

// LeaveIfAsked ends the process with the status the program asked for, if
// the run ended by a call of std.os.exit and not by a failure. A program
// stopped from the keyboard ends as the shell expects, having said where
// it was.
func LeaveIfAsked(err error, exit func(int)) {
	if status, asked := core.ExitCode(err); asked {
		exit(status & 0xFF)
	}
	if core.IsInterrupted(err) {
		fmt.Fprint(os.Stderr, strings.TrimRight(err.Error(), "\n")+"\n")
		exit(InterruptedStatus)
	}
}
