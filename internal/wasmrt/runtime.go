// Package wasmrt runs a program compiled by wasmgen: the runtime module
// (runtime/*.c, built to runtime/runtime.wasm), the module of the program,
// and the host functions both call, on wazero. See docs/internals/wasm.md.
package wasmrt

import (
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

//go:embed runtime/runtime.wasm
var runtimeWasm []byte

var (
	heapBaseOnce sync.Once
	heapBase     uint32
	heapBaseErr  error
)

// HeapBase is where the runtime's own data ends: the statics of a program
// start there (wasmgen.Options.HeapBase).
func HeapBase() (uint32, error) {
	heapBaseOnce.Do(func() { heapBase, heapBaseErr = exportedGlobal(runtimeWasm, "__heap_base") })
	return heapBase, heapBaseErr
}

// exportedGlobal reads the value of an exported i32 constant global from a
// module, without instantiating it.
func exportedGlobal(wasm []byte, name string) (uint32, error) {
	if len(wasm) < 8 {
		return 0, errors.New("not a wasm module")
	}
	var globals []uint32
	imported := 0
	index := -1
	for at := 8; at < len(wasm); {
		id := wasm[at]
		size, n := binary.Uvarint(wasm[at+1:])
		body := wasm[at+1+n : at+1+n+int(size)]
		at += 1 + n + int(size)
		switch id {
		case 2: // imports: imported globals come first in the index space
			count, k := binary.Uvarint(body)
			p := k
			for i := 0; i < int(count); i++ {
				for j := 0; j < 2; j++ {
					l, k := binary.Uvarint(body[p:])
					p += k + int(l)
				}
				kind := body[p]
				p++
				switch kind {
				case 0:
					_, k := binary.Uvarint(body[p:])
					p += k
				case 1:
					p++
					p += limitsSize(body[p:])
				case 2:
					p += limitsSize(body[p:])
				case 3:
					p += 2
					imported++
				}
			}
		case 6:
			count, k := binary.Uvarint(body)
			p := k
			for i := 0; i < int(count); i++ {
				p += 2               // type, mutability
				if body[p] == 0x41 { // i32.const
					val, k := sleb(body[p+1:])
					globals = append(globals, uint32(val))
					p += 1 + k
				} else {
					globals = append(globals, 0)
				}
				// skip to the end opcode
				for body[p] != 0x0B {
					p++
				}
				p++
			}
		case 7:
			count, k := binary.Uvarint(body)
			p := k
			for i := 0; i < int(count); i++ {
				l, k := binary.Uvarint(body[p:])
				p += k
				export := string(body[p : p+int(l)])
				p += int(l)
				kind := body[p]
				p++
				idx, k := binary.Uvarint(body[p:])
				p += k
				if kind == 3 && export == name {
					index = int(idx) - imported
				}
			}
		}
	}
	if index < 0 || index >= len(globals) {
		return 0, errors.New("the runtime exports no " + name)
	}
	return globals[index], nil
}

func limitsSize(b []byte) int {
	flags := b[0]
	_, k := binary.Uvarint(b[1:])
	n := 1 + k
	if flags&1 != 0 {
		_, k := binary.Uvarint(b[n:])
		n += k
	}
	return n
}

// sleb reads a signed LEB128 number.
func sleb(b []byte) (int64, int) {
	var result int64
	var shift uint
	for i, c := range b {
		result |= int64(c&0x7F) << shift
		shift += 7
		if c&0x80 == 0 {
			if shift < 64 && c&0x40 != 0 {
				result |= -1 << shift
			}
			return result, i + 1
		}
	}
	return 0, len(b)
}

// RuntimeID names the runtime: a module is made for one, its statics laid
// out after its data.
func RuntimeID() string {
	h := sha256.Sum256(runtimeWasm)
	return hex.EncodeToString(h[:])
}

type packed struct {
	Runtime string          `json:"runtime"`
	Module  *wasmgen.Result `json:"module"`
}

// Pack writes a module, to be run elsewhere: a version deployed to a
// daemon, compiled where it is written.
func Pack(res *wasmgen.Result) ([]byte, error) {
	return json.Marshal(packed{Runtime: RuntimeID(), Module: res})
}

// Unpack reads what Pack wrote; a module made for another runtime is
// refused.
func Unpack(data []byte) (*wasmgen.Result, error) {
	var p packed
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("cannot read a module: %v", err)
	}
	if p.Runtime != RuntimeID() || p.Module == nil {
		return nil, fmt.Errorf("the module was made for another runtime (%.12s, not %.12s)", p.Runtime, RuntimeID())
	}
	return p.Module, nil
}
