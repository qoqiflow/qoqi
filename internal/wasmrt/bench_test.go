package wasmrt

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/compiler"
	qerrors "github.com/qoqiflow/qoqi/internal/errors"
)

// The programs of test/bench, compiled beforehand:
//
//	go test ./internal/wasmrt -run '^$' -bench Programs
func BenchmarkPrograms(b *testing.B) {
	files, _ := filepath.Glob("../../test/bench/programs/*.qi")
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".qi")
		want, _ := os.ReadFile(strings.TrimSuffix(file, ".qi") + ".expected")
		errs := qerrors.NewHandler()
		res, err := compiler.CompileFile(file, errs)
		if err != nil || errs.HasErrors() {
			b.Fatalf("%s: %v %v", file, err, errs.Diagnostics)
		}
		mod, err := Generate(res.IR, nil)
		if err != nil {
			b.Fatalf("%s: %v", file, err)
		}
		b.Run(name+"/wasm", func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				var out bytes.Buffer
				if _, err := RunMain(context.Background(), mod, Config{Out: &out}); err != nil || out.String() != string(want) {
					b.Fatalf("%v\n%s", err, out.String())
				}
			}
		})
	}
}
