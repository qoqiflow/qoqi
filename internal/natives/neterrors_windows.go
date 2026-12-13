package natives

import (
	"errors"

	"golang.org/x/sys/windows"
)

// refusedConnection reports whether nothing listened where a connection
// was asked for. Windows says it with an error of its sockets of its own.
func refusedConnection(err error) bool {
	return errors.Is(err, windows.WSAECONNREFUSED)
}

// addressInUse reports whether the port asked to listen on is taken.
func addressInUse(err error) bool {
	return errors.Is(err, windows.WSAEADDRINUSE)
}
