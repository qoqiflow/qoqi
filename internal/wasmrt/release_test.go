package wasmrt

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// TestModulesAreLetGo: what the machines of a module keep (the module
// compiled, its instances left) goes once nothing holds the module.
func TestModulesAreLetGo(t *testing.T) {
	count := func() int {
		n := 0
		modules.Range(func(_, _ any) bool { n++; return true })
		return n
	}
	// What earlier tests left goes first
	for range 20 {
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
	}
	before := count()
	var held *wasmgen.Result
	for i := range 5 {
		mod, _ := compileModule(t, fmt.Sprintf("fn main() { println(%d); }", i))
		m, err := New(context.Background(), mod, Config{Out: &bytes.Buffer{}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Run("main"); err != nil {
			t.Fatal(err)
		}
		m.Close()
		held = mod
	}
	for range 50 {
		runtime.GC()
		if count() <= before+1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := count() - before; n != 1 {
		t.Errorf("expected the module held kept, and only it: %d kept", n)
	}
	runtime.KeepAlive(held)
}
