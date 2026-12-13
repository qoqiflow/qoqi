package wasmrt

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/core"
)

const spin = `fn spin() -> Int {
	let n = 0;
	while n >= 0 { n = (n + 1) % 1000; }
	return n;
}
fn main() -> Int { return spin(); }`

func kindOf(t *testing.T, err error) core.ErrorKind {
	t.Helper()
	var re *core.RuntimeError
	if !errors.As(err, &re) {
		t.Fatalf("expected a runtime error, got %v", err)
	}
	return re.Kind
}

// TestStepBudget: a program that runs past its steps stops, which attempt
// does not catch.
func TestStepBudget(t *testing.T) {
	mod, _ := compileModule(t, spin)
	m, err := New(context.Background(), mod, Config{Out: &bytes.Buffer{}, Steps: 1_000_000})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	_, err = m.Run("main")
	if k := kindOf(t, err); k != core.KindBudget {
		t.Fatalf("expected the budget to stop it, got %s: %v", k, err)
	}
	if !strings.Contains(err.Error(), "1000000 steps") {
		t.Errorf("expected the steps in the message: %v", err)
	}
}

// TestInterruptWhileTheGCWaits: a program that loops is interrupted even
// as garbage collections run, which wait for its goroutine to come back
// into Go (fuel slices).
func TestInterruptWhileTheGCWaits(t *testing.T) {
	mod, _ := compileModule(t, spin)
	m, err := New(context.Background(), mod, Config{Out: &bytes.Buffer{}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	done := make(chan error, 1)
	go func() {
		_, err := m.Run("main")
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	runtime.GC()
	m.Interrupt()
	select {
	case err := <-done:
		if k := kindOf(t, err); k != core.KindInterrupted {
			t.Fatalf("expected an interruption, got %s: %v", k, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the program went on after it was interrupted")
	}
}

// TestPermit: a native the machine does not permit fails where it is
// called.
func TestPermit(t *testing.T) {
	mod, _ := compileModule(t, `import std.os; fn main() { println(os.hostname()); }`)
	m, err := New(context.Background(), mod, Config{Out: &bytes.Buffer{}, Permit: func(name string) bool { return !strings.HasPrefix(name, "std.os.") }})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	_, err = m.Run("main")
	if err == nil || !strings.Contains(err.Error(), "not permitted") {
		t.Fatalf("expected the native refused, got %v", err)
	}
}
