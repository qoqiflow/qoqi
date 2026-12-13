//go:build !windows

package natives

import (
	"errors"
	"syscall"
)

// refusedConnection reports whether nothing listened where a connection
// was asked for.
func refusedConnection(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED)
}

// addressInUse reports whether the port asked to listen on is taken.
func addressInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}
