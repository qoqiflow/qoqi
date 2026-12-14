package runner

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowd"
	"github.com/qoqiflow/qoqi/internal/natives"
)

type backend interface {
	Start(id, flow string, fields []byte) error
	Send(id, inbox, key string, data []byte) (bool, error)
	View(id string) (flowd.View, error)
	Cancel(id, reason string) error
	Close() error
}

type engine struct {
	backend
	local    *flowd.Embedded
	stopping chan struct{}
	active   sync.WaitGroup
}

// engines scopes handles to a single main. The scheduler may park a task
// in result while another sends a message or closes the engine.
type engines struct {
	packageOf func() (*flowd.Package, error)
	mu        sync.Mutex
	last      int64
	handles   map[int64]*engine
	closed    bool
	interrupt chan struct{}
	serving   int
}

func (s *engines) Open(address string, workers int64, upgrade, remote bool, token string) (int64, error) {
	// Do not hold the handle table lock across DNS, database startup or
	// the daemon handshake. Other tasks may be using an existing engine.
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return 0, errors.New("application closed")
	}
	e := &engine{stopping: make(chan struct{})}
	if remote {
		r, err := connect(address, token)
		if err != nil {
			return 0, err
		}
		e.backend = r
	} else {
		pkg, err := s.packageOf()
		if err != nil {
			return 0, err
		}
		local, err := flowd.OpenEmbedded(pkg, address, int(workers), upgrade)
		if err != nil {
			return 0, err
		}
		e.backend, e.local = local, local
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = e.Close()
		return 0, errors.New("application closed")
	}
	defer s.mu.Unlock()
	s.last++
	s.handles[s.last] = e
	return s.last, nil
}

func (s *engines) close(id int64) error {
	s.mu.Lock()
	e := s.handles[id]
	if e != nil {
		delete(s.handles, id)
		close(e.stopping)
	}
	s.mu.Unlock()
	if e == nil {
		return nil
	}
	e.active.Wait()
	return e.Close()
}

func (s *engines) shutdown() {
	s.mu.Lock()
	s.closed = true
	var ids []int64
	for id := range s.handles {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		if err := s.close(id); err != nil {
			fmt.Fprintln(os.Stderr, "closing flow engine:", err)
		}
	}
}

func (s *engines) interruptServe() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.serving == 0 {
		return false
	}
	select {
	case <-s.interrupt:
		return false
	default:
		close(s.interrupt)
	}
	return true
}

func (s *engines) Call(handle int64, op, id, target string, value natives.Value, key string, timeout int64) (natives.Value, error) {
	if op == "close" {
		return nil, s.close(handle)
	}
	s.mu.Lock()
	e := s.handles[handle]
	if e != nil {
		e.active.Add(1)
	}
	s.mu.Unlock()
	if e == nil {
		return nil, errors.New("flow engine is closed")
	}
	defer e.active.Done()
	if e.local != nil {
		if err := e.local.Err(); err != nil {
			return nil, err
		}
	}
	if op == "serve" {
		if e.local == nil {
			return nil, errors.New("serve requires an embedded engine")
		}
		term := make(chan os.Signal, 1)
		signal.Notify(term, syscall.SIGTERM)
		defer signal.Stop(term)
		s.mu.Lock()
		s.serving++
		s.mu.Unlock()
		defer func() { s.mu.Lock(); s.serving--; s.mu.Unlock() }()
		select {
		case <-term:
		case <-s.interrupt:
		case <-e.stopping:
		case <-e.local.Done():
			return nil, e.local.Err()
		}
		return nil, nil
	}
	if id == "" {
		return nil, errors.New("an instance needs an id")
	}
	switch op {
	case "start":
		obj, ok := value.(*natives.Object)
		if !ok || obj.Type == "" {
			return nil, errors.New("start needs an instance of a flow")
		}
		data, err := natives.DataOf(obj)
		if err != nil {
			return nil, err
		}
		return nil, e.Start(id, obj.Type, data)
	case "send":
		if target == "" {
			return nil, errors.New("send needs an inbox")
		}
		data, err := natives.DataOf(value)
		if err != nil {
			return nil, err
		}
		return e.Send(id, target, key, data)
	case "cancel":
		if target == "" {
			target = "cancelled from outside"
		}
		return nil, e.Cancel(id, target)
	case "status":
		v, err := e.View(id)
		return v.Status, err
	case "result":
		if timeout < 0 || timeout > int64((1<<63-1)/time.Millisecond) {
			return nil, errors.New("invalid result timeout")
		}
		until := time.Now().Add(time.Duration(timeout) * time.Millisecond)
		for {
			if e.local != nil {
				if err := e.local.Err(); err != nil {
					return nil, err
				}
			}
			v, err := e.View(id)
			if err != nil {
				return nil, err
			}
			switch v.Status {
			case "done":
				return natives.ValueOfData(v.Result)
			case "stopped":
				return nil, fmt.Errorf("stopped: %s", v.Stopped)
			case "failed":
				reason := v.Cancel
				if v.Ended != "" {
					reason = v.Ended
				}
				return nil, fmt.Errorf("failed: %s", reason)
			}
			left := time.Until(until)
			if left <= 0 {
				return nil, fmt.Errorf("%s is not finished (%s)", id, v.Status)
			}
			select {
			case <-e.stopping:
				return nil, errors.New("flow engine is closed")
			case <-time.After(min(25*time.Millisecond, left)):
			}
		}
	default:
		return nil, errors.New("unknown engine operation")
	}
}
