package natives

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// Signals: a program that listens for them is told when it is asked to
// stop (Ctrl-C, or kill sending SIGTERM), and stops the way it chooses: a
// server finishes the requests it is answering, a tool removes its
// temporary files.
//
// Each listener of the program has a channel of its own here, and every
// signal goes to all of them. Waiting for one is waiting in the
// background: it does not keep a program alive whose other tasks are
// done.

type signalState struct {
	mu          sync.Mutex
	subscribers map[int64]chan string
	last        int64
	terminate   chan os.Signal // SIGTERM, asked for once a program listens
}

func (c *Context) signalsOf() *signalState {
	if c.signals == nil {
		c.signals = &signalState{subscribers: map[int64]chan string{}}
	}
	return c.signals
}

// Deliver gives a signal to the program, from any thread: "interrupt"
// for Ctrl-C, "terminate" for SIGTERM. It reports whether the program
// listens for signals; when it does not, it is up to the caller to stop
// it (see Interrupt).
func (c *Context) Deliver(name string) bool {
	s := c.signalsOf()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, subscriber := range s.subscribers {
		select {
		case subscriber <- name:
		default: // A listener that has not taken the last ones yet
		}
	}
	return len(s.subscribers) > 0
}

// subscribe makes a listener, and has SIGTERM delivered from then on.
func (s *signalState) subscribe(c *Context) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.terminate == nil {
		s.terminate = make(chan os.Signal, 1)
		signal.Notify(s.terminate, syscall.SIGTERM)
		go func() {
			for range s.terminate {
				if !c.Deliver("terminate") {
					os.Exit(143)
				}
			}
		}()
	}
	s.last++
	s.subscribers[s.last] = make(chan string, 4)
	return s.last
}

func init() {
	register("std.os",
		// A listener of signals: its number
		Native{"listenSignals", 0, func(c *Context, args []Value) (Value, error) {
			return int64(c.signalsOf().subscribe(c)), nil
		}},
		// The next signal a listener hears: "interrupt" or "terminate"
		Native{"nextSignal", 1, func(c *Context, args []Value) (Value, error) {
			id, err := argInt(args, 0)
			if err != nil {
				return nil, err
			}
			s := c.signalsOf()
			s.mu.Lock()
			subscriber := s.subscribers[id]
			s.mu.Unlock()
			if subscriber == nil {
				return nil, nil
			}
			quit := c.done()
			var name string
			if gone := c.background(func() {
				select {
				case name = <-subscriber:
				case <-quit:
				}
			}); gone != nil {
				return nil, gone
			}
			return str(name)
		}},
	)
}
