package wasmrt

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sort"
	"testing"

	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"

	"github.com/qoqiflow/qoqi/internal/compiler"
	qerrors "github.com/qoqiflow/qoqi/internal/errors"
)

type counter map[string]int

func (c counter) Before(ctx context.Context, mod api.Module, def api.FunctionDefinition, params []uint64, si experimental.StackIterator) {
	c[mod.Name()+"."+def.DebugName()]++
}
func (c counter) After(ctx context.Context, mod api.Module, def api.FunctionDefinition, results []uint64) {
}
func (c counter) Abort(ctx context.Context, mod api.Module, def api.FunctionDefinition, err error) {}

func TestZZCount(t *testing.T) {
	file := os.Getenv("QOQI_COUNT")
	if file == "" {
		t.Skip()
	}
	errs := qerrors.NewHandler()
	res, _ := compiler.CompileFile(file, errs)
	mod, err := Generate(res, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := counter{}
	ctx := experimental.WithFunctionListenerFactory(context.Background(), experimental.FunctionListenerFactoryFunc(func(def api.FunctionDefinition) experimental.FunctionListener { return c }))
	var out bytes.Buffer
	m, err := New(ctx, mod, Config{Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	m.ctx = ctx
	m.Run("main")
	type kv struct {
		k string
		v int
	}
	var all []kv
	for k, v := range c {
		all = append(all, kv{k, v})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].v > all[j].v })
	for i, x := range all {
		if i > 25 {
			break
		}
		fmt.Printf("%10d %s\n", x.v, x.k)
	}
}
