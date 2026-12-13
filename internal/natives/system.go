package natives

import (
	cryptorand "crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// reasonOf says why the operating system refused something, without the
// name of the operation and the path, which the program already knows:
// "no such file or directory", "permission denied", "is a directory".
// A refusal of a kind the library tells apart is said in the same words
// on every system; another in the system's own.
func reasonOf(err error) string {
	if reason, ok := reasons[kindOfFileError(err)]; ok {
		return reason
	}
	for {
		inner := errors.Unwrap(err)
		if inner == nil {
			return err.Error()
		}
		err = inner
	}
}

// reasons are the words of each kind of refusal.
var reasons = map[string]string{
	"not found":         "no such file or directory",
	"permission denied": "permission denied",
	"is a directory":    "is a directory",
	"not a directory":   "not a directory",
	"already exists":    "file exists",
}

// kindOfFileError sorts a failure of the file system into the kinds the
// standard library tells apart (std.io.ErrorKind). Where the system says
// less, the path says the rest: Windows reads a folder as an "incorrect
// function", and finds no file under a path that goes through a file.
func kindOfFileError(err error) string {
	var failed *fs.PathError
	at := ""
	if errors.As(err, &failed) {
		at = failed.Path
	}
	switch {
	case errors.Is(err, syscall.EISDIR):
		return "is a directory"
	// Windows says a path it cannot find both ways: the path tells which
	case errors.Is(err, fs.ErrNotExist):
		if at != "" && throughFile(at) {
			return "not a directory"
		}
		return "not found"
	case errors.Is(err, syscall.ENOTDIR):
		return "not a directory"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, fs.ErrExist):
		return "already exists"
	}
	if info, statErr := os.Stat(at); at != "" && statErr == nil && info.IsDir() {
		return "is a directory"
	}
	return "other"
}

// throughFile reports whether a path goes through a file, as if it were
// a folder: its nearest part that is there, itself included, is not a
// folder.
func throughFile(path string) bool {
	for dir := path; ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err == nil {
			return !info.IsDir()
		}
		if parent := filepath.Dir(dir); parent == dir {
			return false
		}
	}
}

var errIsDirectory = syscall.EISDIR

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// start is when the process started; std.time.ticks counts from it.
var start = time.Now()

func init() {
	// write wraps writing a text to a file. It reports whether it worked;
	// when it did not, the reason is kept for std.io.problem.
	write := func(name string, flags int) Native {
		return Native{name, 2, func(c *Context, args []Value) (Value, error) {
			path, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			text, err := argString(args, 1)
			if err != nil {
				return nil, err
			}
			file, err := os.OpenFile(path, flags, 0644)
			if err != nil {
				c.problemOf, c.problem = kindOfFileError(err), reasonOf(err)
				return bool(false), nil
			}
			_, writeErr := file.WriteString(text)
			closeErr := file.Close()
			if writeErr != nil || closeErr != nil {
				c.problemOf, c.problem = kindOfFileError(firstError(writeErr, closeErr)), reasonOf(firstError(writeErr, closeErr))
				return bool(false), nil
			}
			return bool(true), nil
		}}
	}

	register("std.io",
		// A line of input without its end of line, or null at the end
		Native{"readLine", 0, func(c *Context, args []Value) (Value, error) {
			// Other tasks go on while the line is typed
			input := c.input()
			var line string
			var err error
			if gone := c.blocking(func() {
				c.inLock.Lock()
				line, err = input.ReadString('\n')
				c.inLock.Unlock()
			}); gone != nil {
				return nil, gone
			}
			if err != nil && (err != io.EOF || line == "") {
				return nil, nil
			}
			return str(strings.TrimRight(line, "\r\n"))
		}},
		// That many bytes of input as a text, or null if the input ends
		// before: for what comes in pieces of a known size, not in lines
		Native{"readBytes", 1, func(c *Context, args []Value) (Value, error) {
			count, err := argInt(args, 0)
			if err != nil {
				return nil, err
			}
			if count < 0 || count > maxBody {
				return nil, fmt.Errorf("cannot read %d bytes at once", count)
			}
			input := c.input()
			buffer := make([]byte, count)
			var failed error
			if gone := c.blocking(func() {
				c.inLock.Lock()
				_, failed = io.ReadFull(input, buffer)
				c.inLock.Unlock()
			}); gone != nil {
				return nil, gone
			}
			if failed != nil {
				return nil, nil
			}
			return str(string(buffer))
		}},
		// The content of a file, or null if it cannot be read; the reason
		// is then kept for std.io.problem
		Native{"readText", 1, func(c *Context, args []Value) (Value, error) {
			path, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				c.problemOf, c.problem = kindOfFileError(err), reasonOf(err)
				return nil, nil
			}
			return str(string(data))
		}},
		// The bytes of a file in base64, or null if it cannot be read; the
		// reason is then kept for std.io.problem
		Native{"readEncoded", 1, func(c *Context, args []Value) (Value, error) {
			path, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				c.problemOf, c.problem = kindOfFileError(err), reasonOf(err)
				return nil, nil
			}
			return str(base64.StdEncoding.EncodeToString(data))
		}},
		write("writeText", os.O_WRONLY|os.O_CREATE|os.O_TRUNC),
		write("appendText", os.O_WRONLY|os.O_CREATE|os.O_APPEND),
		// What is known about the last reading or writing of a file that
		// did not work: its kind, then the message of the operating system
		Native{"problem", 0, func(c *Context, args []Value) (Value, error) {
			return strs([]string{c.problemOf, c.problem})
		}},
		Native{"exists", 1, func(c *Context, args []Value) (Value, error) {
			path, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			_, statErr := os.Stat(path)
			return bool(statErr == nil), nil
		}},
		// Deletes a file or an empty folder: whether it worked, the reason
		// kept for problem
		Native{"removeFile", 1, func(c *Context, args []Value) (Value, error) {
			path, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			if err := os.Remove(path); err != nil {
				return c.failedFile(err, bool(false))
			}
			return bool(true), nil
		}},
		// Writes to the error output, which print and println do not reach
		Native{"printError", 1, func(c *Context, args []Value) (Value, error) {
			text, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			fmt.Fprint(os.Stderr, text)
			return nil, nil
		}},
		// The value of an environment variable, or null if it is not set
		Native{"env", 1, func(c *Context, args []Value) (Value, error) {
			name, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			value, ok := os.LookupEnv(name)
			if !ok {
				return nil, nil
			}
			return str(value)
		}},
	)

	register("std.time",
		// Milliseconds since 1 January 1970. It, and every number std.random
		// draws, goes through the OnDraw hook: a flow replayed from its
		// stage is given back what it drew
		Native{"now", 0, func(c *Context, args []Value) (Value, error) {
			return int64(c.draw(Drawn{Of: "now", Int: c.now()}).Int), nil
		}},
		// Microseconds since the program started, for measuring durations:
		// unlike now it never jumps when the clock is set
		Native{"ticks", 0, func(c *Context, args []Value) (Value, error) {
			return int64(time.Since(start).Microseconds()), nil
		}},
	)

	register("std.random",
		Native{"seed", 1, func(c *Context, args []Value) (Value, error) {
			n, err := argInt(args, 0)
			if err != nil {
				return nil, err
			}
			c.rng = rand.New(rand.NewSource(n))
			return nil, nil
		}},
		// A whole number from 0 up to, not including, the limit
		Native{"below", 1, func(c *Context, args []Value) (Value, error) {
			limit, err := argInt(args, 0)
			if err != nil {
				return nil, err
			}
			if limit <= 0 {
				return nil, fmt.Errorf("the limit must be at least 1, got %d", limit)
			}
			return int64(c.draw(Drawn{Of: fmt.Sprintf("below %d", limit), Int: c.random().Int63n(limit)}).Int), nil
		}},
		// A whole number from low to high, both included: the numbers
		// below would give, moved up to low
		Native{"between", 2, func(c *Context, args []Value) (Value, error) {
			low, err := argInt(args, 0)
			if err != nil {
				return nil, err
			}
			high, err := argInt(args, 1)
			if err != nil {
				return nil, err
			}
			if low > high {
				return nil, fmt.Errorf("the low end %d is above the high end %d", low, high)
			}
			return int64(c.draw(Drawn{Of: fmt.Sprintf("between %d %d", low, high), Int: low + c.random().Int63n(high-low+1)}).Int), nil
		}},
		// A number from 0 up to, not including, 1
		Native{"float", 0, func(c *Context, args []Value) (Value, error) {
			return float64(c.draw(Drawn{Of: "float", Float: c.random().Float64()}).Float), nil
		}},
		// A version 4 UUID from the system's secure generator: never the
		// same twice, whatever seed the program gave
		Native{"uuid", 0, func(c *Context, args []Value) (Value, error) {
			var b [16]byte
			if _, err := cryptorand.Read(b[:]); err != nil {
				return nil, err
			}
			b[6] = b[6]&0x0f | 0x40
			b[8] = b[8]&0x3f | 0x80
			return str(c.draw(Drawn{Of: "uuid", Text: fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])}).Text)
		}},
		// That many bytes from the secure generator, in hexadecimal
		Native{"token", 1, func(c *Context, args []Value) (Value, error) {
			n, err := argInt(args, 0)
			if err != nil {
				return nil, err
			}
			if n < 1 || n > 1024 {
				return nil, fmt.Errorf("a token is 1 to 1024 bytes, not %d", n)
			}
			b := make([]byte, n)
			if _, err := cryptorand.Read(b); err != nil {
				return nil, err
			}
			return str(c.draw(Drawn{Of: fmt.Sprintf("token %d", n), Text: hex.EncodeToString(b)}).Text)
		}},
	)
}
