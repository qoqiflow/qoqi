package wasmgen

import (
	"fmt"

	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/natives"
)

// hostValue is the function of the module a function of the host is as a
// value (let f = strings.fromCode): one that takes its arguments and
// calls it with them. Its number, made the first time it is asked for.
func (g *gen) hostValue(name string) (int, error) {
	if i, ok := g.funcIndex[name]; ok {
		return i, nil
	}
	arity, ok := natives.Args(name)
	if !ok {
		return 0, fmt.Errorf("unsupported by the wasm backend: the host function %s as a value", name)
	}
	fn := &ir.Function{Name: "$host " + name}
	next := 0
	reg := func() *ir.Register {
		next++
		fn.RegCount = next
		return &ir.Register{ID: next}
	}
	call := &ir.Instruction{Op: ir.OpCall, Operands: []ir.Value{}}
	callee := reg()
	for k := 0; k < arity; k++ {
		p := reg()
		fn.Params = append(fn.Params, p)
	}
	call.Operands = append(call.Operands, *callee)
	for _, p := range fn.Params {
		call.Operands = append(call.Operands, *p)
	}
	call.Dest = reg()
	b := &ir.BasicBlock{ID: 0, Instructions: []*ir.Instruction{
		{Op: ir.OpMov, Dest: callee, Operands: []ir.Value{ir.Constant{Val: name, Type: "FuncRef"}}},
		call,
		{Op: ir.OpRet, Operands: []ir.Value{*call.Dest}},
	}}
	fn.Blocks, fn.EntryBlock = []*ir.BasicBlock{b}, b

	i := g.afterHelpers + len(g.hostValues)
	g.hostValues = append(g.hostValues, fn)
	g.funcIndex[name] = i
	g.funcIndex[fn.Name] = i
	return i, nil
}
