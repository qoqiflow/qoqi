package flowtest

import (
	"fmt"
	"io"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/wasmrt"
)

// The trials on the WebAssembly backend: each native runs on a goroutine
// of its own (wasmrt.Extend), and calls what stands for a step back in a
// task of the test's machine.

type wasmCaller struct {
	h    *wasmrt.Host
	args []natives.Value
}

func (c wasmCaller) key() any          { return c.h.Machine() }
func (c wasmCaller) output() io.Writer { return c.h.Output() }

func (c wasmCaller) int(i int) (int64, error) {
	if n, ok := c.args[i].(int64); ok {
		return n, nil
	}
	return 0, fmt.Errorf("argument %d is not an Int", i+1)
}

func (c wasmCaller) string(i int) (string, error) {
	if s, ok := c.args[i].(string); ok {
		return s, nil
	}
	return "", fmt.Errorf("argument %d is not a String", i+1)
}

func (c wasmCaller) data(i int) ([]byte, error)    { return natives.DataOf(c.args[i]) }
func (c wasmCaller) function(i int) (string, bool) { return c.h.FunctionName(i) }

func (c wasmCaller) program() (*program.Program, error) {
	if prog := c.h.Program(); prog != nil {
		return prog, nil
	}
	return nil, fmt.Errorf("a trial runs a program compiled from its source")
}

func (c wasmCaller) standIn(i int) (stepFn, bool) {
	fn, ok := c.h.Hold(i)
	if !ok {
		return nil, false
	}
	h := c.h
	return func(given [][]byte) ([]byte, []core.Undo, error) {
		return h.Call(fn, given)
	}, true
}

func init() {
	for name, n := range trialNatives {
		n := n
		wasmrt.Extend("std.flow."+name, func(h *wasmrt.Host, args []natives.Value) (natives.Value, error) {
			result, err := n.fn(wasmCaller{h: h, args: args})
			if err != nil {
				return nil, err
			}
			if d, ok := result.(data); ok {
				return natives.ValueOfData(d)
			}
			return result, nil
		})
	}
}
