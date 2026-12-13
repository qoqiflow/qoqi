package program_test

import (
	"bytes"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/qoqiflow/qoqi/internal/compiler"
	"github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/wasmrt"
)

const flowSource = `
import std.flow;
import std.flow.{Flow};

struct Order { id: String; }

fn total(n: Int) -> Float { return n * 1.5; }

struct Checkout {
    order: Order;
}

impl Flow<String> for Checkout {
    fn run() -> String {
        let n = 3;
        stage paid;
        return "${total(n)} ${0.1 + 0.2} ${self.order.id}";
    }
}

fn main() -> Int { return 0; }
`

func compile(t *testing.T, src string) *compiler.Result {
	t.Helper()
	errs := errors.NewHandler()
	res := compiler.Compile(src, "main.qi", errs)
	if errs.HasErrors() || res.Program == nil {
		t.Fatal("does not compile")
	}
	return res
}

// TestEncodeDecode: a program read back is the same program: the same
// IR, written the same, under the same fingerprint, with its lines.
func TestEncodeDecode(t *testing.T) {
	res := compile(t, flowSource)
	p := res.Program
	data, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := program.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if back.Fingerprint() != p.Fingerprint() || p.Fingerprint() == "" {
		t.Errorf("fingerprints differ: %s, %s", p.Fingerprint(), back.Fingerprint())
	}
	again, err := ir.Encode(back.IR)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := ir.Encode(p.IR)
	if !bytes.Equal(first, again) {
		t.Error("the IR read back is not written the same")
	}
	if p.IR.Dump() != back.IR.Dump() {
		t.Error("the IR read back does not read the same")
	}
	if !reflect.DeepEqual(p.Lines, back.Lines) || len(p.Lines) == 0 {
		t.Errorf("lines differ, or none: %v", back.Lines)
	}
	// The same source compiled again is the same version
	if compile(t, flowSource).Program.Fingerprint() != p.Fingerprint() {
		t.Error("the same source compiled twice has two fingerprints")
	}
}

// TestManifest: the manifest has the flows, their stages, the steps.
func TestManifest(t *testing.T) {
	m := compile(t, flowSource).Program.Manifest
	run := m.Run("Checkout")
	if run == nil {
		t.Fatalf("no run of Checkout in %v", m.Names())
	}
	stage := m.Stage("Checkout", "paid")
	if stage == nil || !reflect.DeepEqual(stage.Vars, []string{"self", "n"}) || stage.Shape["n"] != "Int" {
		t.Errorf("the stage paid: %+v", stage)
	}
	if f := m.Fields("Checkout"); f["self.order"] == "" {
		t.Errorf("the fields of Checkout: %v", f)
	}
	if m.Function("total") == nil || m.Function("total").Arity != 1 {
		t.Errorf("total: %+v", m.Function("total"))
	}
}

func TestRefusesAnotherFormat(t *testing.T) {
	if _, err := program.Decode([]byte(`{"ir": {"format": "qoqi.ir/0", "functions": []}}`)); err == nil {
		t.Error("a program of another format is read")
	}
}

// TestEveryCaseReadsBack: every program of the end-to-end cases is the
// same once read back.
func TestEveryCaseReadsBack(t *testing.T) {
	files, _ := filepath.Glob("../../test/e2e/cases/*.qi")
	n := 0
	for _, file := range files {
		errs := errors.NewHandler()
		res, err := compiler.CompileFile(file, errs)
		if err != nil || res.Program == nil {
			continue
		}
		n++
		data, err := res.Program.Encode()
		if err != nil {
			t.Errorf("%s: %v", file, err)
			continue
		}
		back, err := program.Decode(data)
		if err != nil {
			t.Errorf("%s: %v", file, err)
			continue
		}
		if back.IR.Dump() != res.IR.Dump() || back.Fingerprint() != res.Program.Fingerprint() {
			t.Errorf("%s is not the same read back", file)
		}
		// The same module is made of it
		a, errA := wasmrt.Generate(res, nil)
		b, errB := wasmrt.Generate(&compiler.Result{IR: back.IR}, nil)
		if (errA == nil) != (errB == nil) || errA == nil && !bytes.Equal(a.Wasm, b.Wasm) {
			t.Errorf("%s: another module is made of it read back", file)
		}
	}
	if n < 50 {
		t.Errorf("only %d cases compiled", n)
	}
}
