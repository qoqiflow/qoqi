package wasmgen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/compiler"
	"github.com/qoqiflow/qoqi/internal/errors"
)

// A call that suspends keeps the locals alive there, not every local of
// its function. Keeping all of them, every call of a main with many
// calls and many locals had them all alive to the block that keeps the
// frame: wazero made more machine code of it than arm64 takes in one
// function (16 MB), and qoqi could not run the program on a Mac.
func TestASuspensionKeepsWhatIsAlive(t *testing.T) {
	const n = 300
	var sb strings.Builder
	sb.WriteString("fn main() -> Int {\n    let f = fn(i: Int) -> Int { return i + 1; };\n    let xs: [Int] = [];\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, "    let v%d = f(%d);\n    xs.push(v%d);\n", i, i, i)
	}
	fmt.Fprintf(&sb, "    return xs.len() + v0 + v%d;\n}\n", n-1)
	errs := errors.NewHandler()
	result := compiler.Compile(sb.String(), "test.qi", errs)
	if errs.HasErrors() {
		t.Fatalf("does not compile: %v", errs.Diagnostics)
	}

	most, calls := 0, 0
	observeLive = func(fn string, live map[*inst][]uint32) {
		if fn != "main" {
			return
		}
		for _, locals := range live {
			calls++
			most = max(most, len(locals))
		}
	}
	defer func() { observeLive = nil }()
	if _, err := Generate(result.IR, Options{}); err != nil {
		t.Fatal(err)
	}
	if calls < n {
		t.Fatalf("expected main to have at least %d calls that can suspend, found %d", n, calls)
	}
	// f, xs, v0, the closure main runs in, and what the call is given
	if most > 8 {
		t.Errorf("expected each suspension of main to keep a few locals, one keeps %d", most)
	}
}
