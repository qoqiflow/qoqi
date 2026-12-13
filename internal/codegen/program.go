package codegen

import (
	"fmt"

	"github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/vm"
)

// CacheKey is what the bytecode of a program is kept under, with it
// (program.Cached).
var CacheKey = fmt.Sprintf("vm/%d", vm.Format)

// ChunkOf is the bytecode of a program, made once.
func ChunkOf(p *program.Program) (*vm.Chunk, error) {
	made, err := p.Cached(CacheKey, func() (any, error) {
		errs := errors.NewHandler()
		for file, lines := range p.Lines {
			errs.AddSource(file, lines)
		}
		g := NewGenerator(p.IR, p.IR.Hosts, errs)
		chunk := g.Generate()
		if errs.HasErrors() {
			return nil, fmt.Errorf("the program cannot be made bytecode: %s", errs.Diagnostics[0].Message)
		}
		chunk.Types, chunk.Held, chunk.Traits = p.IR.Types, p.IR.Held, p.IR.Traits
		chunk.Program = p
		return chunk, nil
	})
	if err != nil {
		return nil, err
	}
	return made.(*vm.Chunk), nil
}

// Keep has a program keep the bytecode compiled with it.
func Keep(p *program.Program, chunk *vm.Chunk) {
	chunk.Program = p
	p.Cached(CacheKey, func() (any, error) { return chunk, nil })
}
