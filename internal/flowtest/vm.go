package flowtest

import (
	"fmt"
	"io"

	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/vm"
)

// The trials on the VM.

type vmCaller struct {
	host *vm.VM
	args []vm.Value
}

func (c vmCaller) key() any                      { return c.host }
func (c vmCaller) output() io.Writer             { return c.host.Output() }
func (c vmCaller) int(i int) (int64, error)      { return vm.ArgInt(c.args, i) }
func (c vmCaller) string(i int) (string, error)  { return vm.ArgString(c.args, i) }
func (c vmCaller) data(i int) ([]byte, error)    { return c.host.DataOf(c.args[i]) }
func (c vmCaller) function(i int) (string, bool) { return vm.FunctionName(c.args[i]) }

func (c vmCaller) program() (*program.Program, error) {
	prog, ok := c.host.Chunk().Program.(*program.Program)
	if !ok {
		return nil, fmt.Errorf("a trial runs a program compiled from its source")
	}
	return prog, nil
}

func (c vmCaller) standIn(i int) (stepFn, bool) {
	if _, ok := vm.FunctionName(c.args[i]); !ok {
		return nil, false
	}
	host, fn := c.host, c.host.Pin(c.args[i])
	return func(given [][]byte) ([]byte, []vm.Undo, error) {
		args := make([]vm.Value, len(given))
		for i, data := range given {
			v, err := host.ValueOfData(data)
			if err != nil {
				return nil, nil, err
			}
			args[i] = host.Pin(v)
		}
		host.TakeUndos("")
		result, err := host.CallValue(fn, args)
		undos := host.TakeUndos("")
		if err != nil {
			return nil, nil, err
		}
		data, err := host.DataOf(result)
		if err != nil {
			name, _ := vm.FunctionName(fn)
			return nil, nil, fmt.Errorf("what the function standing for a step returned (%s): %v", name, err)
		}
		return data, undos, nil
	}, true
}

func init() {
	for name, n := range trialNatives {
		n := n
		vm.RegisterNative("std.flow."+name, n.arity, func(host *vm.VM, args []vm.Value) (vm.Value, error) {
			result, err := n.fn(vmCaller{host: host, args: args})
			if err != nil {
				return vm.NewNull(), err
			}
			switch r := result.(type) {
			case int64:
				return vm.NewInt(r), nil
			case data:
				return host.ValueOfData(r)
			}
			return vm.NewNull(), nil
		})
	}
}
