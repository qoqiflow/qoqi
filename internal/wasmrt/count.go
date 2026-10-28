package wasmrt

import (
	"context"
	"fmt"
	"os"
	"sort"
	"sync"

	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

// QOQI_WASM_CALLS=1 counts the calls of every function of the runtime and
// of the program, and prints the commonest when a machine is closed: what
// a profile of Go cannot see, inside the modules.
var counting = os.Getenv("QOQI_WASM_CALLS") != ""

var (
	countMu sync.Mutex
	counts  = map[string]int{}
)

type counter struct{}

func (counter) NewFunctionListener(def api.FunctionDefinition) experimental.FunctionListener {
	return calls{def.DebugName()}
}

type calls struct{ name string }

func (c calls) Before(context.Context, api.Module, api.FunctionDefinition, []uint64, experimental.StackIterator) {
	countMu.Lock()
	counts[c.name]++
	countMu.Unlock()
}
func (calls) After(context.Context, api.Module, api.FunctionDefinition, []uint64) {}
func (calls) Abort(context.Context, api.Module, api.FunctionDefinition, error)    {}

func countingCtx(ctx context.Context) context.Context {
	if !counting {
		return ctx
	}
	return experimental.WithFunctionListenerFactory(ctx, counter{})
}

func printCounts() {
	if !counting {
		return
	}
	countMu.Lock()
	defer countMu.Unlock()
	type kv struct {
		k string
		v int
	}
	var all []kv
	for k, v := range counts {
		all = append(all, kv{k, v})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].v > all[j].v })
	for i, e := range all {
		if i == 40 {
			break
		}
		fmt.Fprintf(os.Stderr, "%10d %s\n", e.v, e.k)
	}
}
