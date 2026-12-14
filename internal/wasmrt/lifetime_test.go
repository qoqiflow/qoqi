package wasmrt

import (
	"context"
	"io"
	"runtime"
	"testing"
	"time"
	"weak"
)

func TestCloseJoinsContextObserver(t *testing.T) {
	old := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(old)
	mod, _ := compileModule(t, "fn main() { println(1); }")
	for i := 0; i < 100; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		a, err := New(ctx, mod, Config{Out: io.Discard})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Run("main"); err != nil {
			t.Fatal(err)
		}
		a.Close()
		cancel()
		b, err := New(context.Background(), mod, Config{Out: io.Discard})
		if err != nil {
			t.Fatal(err)
		}
		runtime.Gosched()
		_, err = b.Run("main")
		b.Close()
		if err != nil {
			t.Fatalf("run B after close and cancel of A, iteration %d: %v", i, err)
		}
	}
}

func TestModuleIDDoesNotRetainModule(t *testing.T) {
	mod, _ := compileModule(t, "fn main(){ println(42); }")
	w := weak.Make(mod)
	ModuleID(mod)
	mod = nil
	for range 15 {
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
	}
	if w.Value() != nil {
		t.Fatal("module retained after ModuleID")
	}
}
