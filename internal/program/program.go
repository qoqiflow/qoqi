// Package program is a program as it is deployed, stored and run: its IR
// (internal/ir), encoded and versioned (ir.Format), with what the runtime
// of flows, the lock and qoqi gen read of it, its manifest; and the lines
// of source its places name, for the traces of its failures.
//
// A program is known by its fingerprint, the hash of its encoding: two
// programs compiled the same are the same version. What a backend makes
// of a program (its module, its bytecode) is kept with it (Cached), and
// goes when it goes.
package program

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"github.com/qoqiflow/qoqi/internal/ir"
)

// Program is a version of a program.
type Program struct {
	IR       *ir.Program
	Manifest *Manifest

	// Lines are the lines of source the places of the IR name, by file
	Lines map[string]map[int]string

	once    sync.Once
	encoded []byte
	print   string
	err     error

	mu    sync.Mutex
	cache map[string]*made
}

type made struct {
	once  sync.Once
	value any
	err   error
}

// New is the program of an IR. line gives the text of a line of source,
// for the places of the IR; nil for none.
func New(prog *ir.Program, line func(file string, n int) (string, bool)) *Program {
	p := &Program{IR: prog, Manifest: ManifestOf(prog)}
	if line != nil {
		p.Lines = map[string]map[int]string{}
		for _, fn := range prog.Functions {
			for _, b := range fn.Blocks {
				for _, in := range b.Instructions {
					pos := in.Pos
					if pos.Line == 0 {
						continue
					}
					if _, ok := p.Lines[pos.File][pos.Line]; ok {
						continue
					}
					if text, ok := line(pos.File, pos.Line); ok {
						if p.Lines[pos.File] == nil {
							p.Lines[pos.File] = map[int]string{}
						}
						p.Lines[pos.File][pos.Line] = text
					}
				}
			}
		}
	}
	return p
}

// SourceLine is the text of a line of the source of the program.
func (p *Program) SourceLine(file string, n int) (string, bool) {
	text, ok := p.Lines[file][n]
	return text, ok
}

// stored is a program as Encode writes it: its IR, and its lines.
type stored struct {
	IR    json.RawMessage           `json:"ir"`
	Lines map[string]map[int]string `json:"lines,omitempty"`
}

func (p *Program) encode() {
	p.once.Do(func() {
		code, err := ir.Encode(p.IR)
		if err != nil {
			p.err = err
			return
		}
		if p.print, p.err = fingerprint(p.IR); p.err != nil {
			return
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		p.err = enc.Encode(stored{IR: code, Lines: p.Lines})
		p.encoded = buf.Bytes()
	})
}

// Encode is the program as it is deployed and stored.
func (p *Program) Encode() ([]byte, error) {
	p.encode()
	return p.encoded, p.err
}

// Fingerprint names the version: "sha256:" and the hash of its code,
// without its places.
func (p *Program) Fingerprint() string {
	p.encode()
	return p.print
}

// Decode reads what Encode wrote.
func Decode(data []byte) (*Program, error) {
	var s stored
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("not a program: %w", err)
	}
	prog, err := ir.Decode(s.IR)
	if err != nil {
		return nil, err
	}
	p := &Program{IR: prog, Manifest: ManifestOf(prog), Lines: s.Lines}
	print, err := fingerprint(prog)
	if err != nil {
		return nil, err
	}
	p.once.Do(func() {
		p.encoded, p.print = data, print
	})
	return p, nil
}

// fingerprint is the hash of what a program does, its places left out: a
// comment, moving lines, makes no other version.
func fingerprint(prog *ir.Program) (string, error) {
	code, err := ir.EncodeCode(prog)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(code)), nil
}

// Cached is what make makes of the program, made once: a backend's module
// or bytecode, by the name of the backend and its version.
func (p *Program) Cached(key string, make func() (any, error)) (any, error) {
	p.mu.Lock()
	if p.cache == nil {
		p.cache = map[string]*made{}
	}
	m := p.cache[key]
	if m == nil {
		m = &made{}
		p.cache[key] = m
	}
	p.mu.Unlock()
	m.once.Do(func() { m.value, m.err = make() })
	return m.value, m.err
}

// Names are the names of the functions of the manifest, in order.
func (m *Manifest) Names() []string {
	names := make([]string, 0, len(m.Functions))
	for name := range m.Functions {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// FormatOf is the format of the IR of a program as Encode wrote it:
// "bytecode" for what a qoqi of before the IR kept, "" when it says none.
func FormatOf(data []byte) string {
	if len(data) > 0 && !json.Valid(data) {
		return "bytecode"
	}
	var s struct {
		IR struct {
			Format string `json:"format"`
		} `json:"ir"`
	}
	json.Unmarshal(data, &s)
	return s.IR.Format
}

// Files are the source files the places of the program name.
func (p *Program) Files() []string {
	seen := map[string]bool{}
	var files []string
	for _, fn := range p.IR.Functions {
		for _, b := range fn.Blocks {
			for _, in := range b.Instructions {
				if f := in.Pos.File; f != "" && !seen[f] {
					seen[f] = true
					files = append(files, f)
				}
			}
		}
	}
	sort.Strings(files)
	return files
}
