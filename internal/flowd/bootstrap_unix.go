//go:build !windows

package flowd

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockSQLiteInit(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX)
}
