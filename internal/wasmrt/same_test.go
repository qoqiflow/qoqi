package wasmrt

import (
	"bytes"
	"context"
	"testing"

	"github.com/qoqiflow/qoqi/internal/compiler"
	qerrors "github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/vm"
)

// sameAsVM runs a program on the VM and on wasm: both must print the same
// and fail the same way.
func sameAsVM(t *testing.T, src string) {
	t.Helper()
	errs := qerrors.NewHandler()
	res := compiler.CompileOptions(src, "same.qi", compiler.Options{}, errs)
	if errs.HasErrors() {
		t.Fatalf("compiling: %v", errs.Diagnostics)
	}
	var vmOut bytes.Buffer
	machine := vm.NewVM()
	machine.SetOutput(&vmOut)
	_, vmErr := machine.Exec(res.Chunk)

	mod, err := Generate(res, nil)
	if err != nil {
		t.Fatal(err)
	}
	var wasmOut bytes.Buffer
	_, wasmErr := RunMain(context.Background(), mod, Config{Out: &wasmOut, SourceLine: errs.SourceLine})
	if vmOut.String() != wasmOut.String() {
		t.Errorf("the VM printed\n%s\nwasm printed\n%s", vmOut.String(), wasmOut.String())
	}
	if (vmErr == nil) != (wasmErr == nil) || (vmErr != nil && vmErr.Error() != wasmErr.Error()) {
		t.Errorf("the VM failed with\n%v\nwasm with\n%v", vmErr, wasmErr)
	}
}

func TestStringsAsTheVM(t *testing.T) {
	sameAsVM(t, `
import std.strings;

fn main() {
    let texts = ["Hello World", "  padded  ", "\t tabs \n", "Ünïcödé Straße", " étoile ", "", "a,b,,c", "日本語テキスト", " nbsp "];
    for t in texts {
        println(t.upper(), t.lower(), "[" + t.trim() + "]", "[" + t.trimStart() + "]", "[" + t.trimEnd() + "]");
        println(t.len(), t.byteLength(), t.indexOf("e"), t.lastIndexOf("e"), t.indexOf(""), t.lastIndexOf(""));
        println(t.split(","), t.split(" "), t.replace("e", "E"), t.repeat(2), t.hash());
        if t.len() >= 2 {
            println(t.substring(1, t.len() - 1), t.substring(0, t.len()));
        }
    }
    println(["a", "b", "c"].join("-"), [].join(","), ["x"].join(""));
    println("abc".split(""), "日本".split(""));
}
`)
}

func TestStringFailuresAsTheVM(t *testing.T) {
	sameAsVM(t, `
fn main() {
    println("abc".substring(2, 5));
}
`)
	sameAsVM(t, `
fn main() {
    println("abc".replace("", "x"));
}
`)
	sameAsVM(t, `
fn main() {
    println("ab".repeat(-1));
}
`)
}
