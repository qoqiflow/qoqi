package compiler

import (
	"context"
	"fmt"
	"io"
	"testing"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/token"
	"github.com/qoqiflow/qoqi/internal/wasmrt"
)

// machineOf makes the machine a compiled program runs on, printing to out,
// holding heapLimit bytes at most (0 for no limit).
func machineOf(t testing.TB, result *Result, out io.Writer, heapLimit uint64) *wasmrt.Machine {
	t.Helper()
	if result.Program == nil {
		t.Fatal("the compilation produced no program")
	}
	mod, err := wasmrt.ModuleOf(result.Program)
	if err != nil {
		t.Fatalf("the machine cannot run it: %v", err)
	}
	if out == nil {
		out = io.Discard
	}
	m, err := wasmrt.New(context.Background(), mod, wasmrt.Config{
		Out: out, Program: result.Program, SourceLine: result.Program.SourceLine, HeapLimit: heapLimit,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

// execute runs the main of a compiled program: what it returned, or how it
// failed.
func execute(t testing.TB, result *Result, out io.Writer) (core.Value, error) {
	t.Helper()
	return machineOf(t, result, out, 0).Run("main")
}

// formatValue writes a value main returned.
func formatValue(v core.Value) string { return fmt.Sprintf("%#v", v) }

// isInt says whether a value is the Int n.
func isInt(v core.Value, n int64) bool {
	got, ok := v.(int64)
	return ok && got == n
}

// functionOf finds a function of the compiled program by its name: nil
// when the program has none by that name.
func functionOf(result *Result, name string) *ir.Function {
	for _, fn := range result.IR.Functions {
		if fn.Name == name {
			return fn
		}
	}
	return nil
}

// firstPlace is the position of the first instruction of a function that
// has one.
func firstPlace(fn *ir.Function) (token.Position, bool) {
	for _, block := range fn.Blocks {
		for _, instr := range block.Instructions {
			if instr.Pos.File != "" {
				return instr.Pos, true
			}
		}
	}
	return token.Position{}, false
}

// stringsOf is every text the program holds as a constant.
func stringsOf(result *Result) []string {
	var all []string
	for _, fn := range result.IR.Functions {
		for _, block := range fn.Blocks {
			for _, instr := range block.Instructions {
				for _, op := range instr.Operands {
					if c, ok := op.(*ir.Constant); ok {
						if s, ok := c.Val.(string); ok {
							all = append(all, s)
						}
					}
					if c, ok := op.(ir.Constant); ok {
						if s, ok := c.Val.(string); ok {
							all = append(all, s)
						}
					}
				}
			}
		}
	}
	return all
}
