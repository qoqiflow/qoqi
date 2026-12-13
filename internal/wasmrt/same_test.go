package wasmrt

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/qoqiflow/qoqi/internal/compiler"
	qerrors "github.com/qoqiflow/qoqi/internal/errors"
)

// sameAsVM runs a program on wasm: it must print what the VM printed, and
// fail as it did, kept in testdata/asthevm by the name of the test and
// the number of the program in it, from when the VM was there to ask.
var asked = map[string]int{}

func sameAsVM(t *testing.T, src string) {
	t.Helper()
	errs := qerrors.NewHandler()
	res := compiler.CompileOptions(src, "same.qi", compiler.Options{}, errs)
	if errs.HasErrors() {
		t.Fatalf("compiling: %v", errs.Diagnostics)
	}
	asked[t.Name()]++
	base := filepath.Join("testdata", "asthevm", fmt.Sprintf("%s.%d", t.Name(), asked[t.Name()]))
	wantOut, err := os.ReadFile(base + ".out")
	if err != nil {
		t.Fatal(err)
	}
	wantErr, _ := os.ReadFile(base + ".err")

	mod, err := Generate(res.IR, nil)
	if err != nil {
		t.Fatal(err)
	}
	var wasmOut bytes.Buffer
	_, wasmErr := RunMain(context.Background(), mod, Config{Out: &wasmOut, SourceLine: errs.SourceLine})
	if string(wantOut) != wasmOut.String() {
		t.Errorf("the VM printed\n%s\nwasm printed\n%s", wantOut, wasmOut.String())
	}
	got := ""
	if wasmErr != nil {
		got = wasmErr.Error()
	}
	if got != string(wantErr) {
		t.Errorf("the VM failed with\n%s\nwasm with\n%s", wantErr, got)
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

// A native that waits for the world lets the other tasks go on: the
// server answers in a task while main waits for its answer.
func TestWaitingNativesLetTheOtherTasksGoOn(t *testing.T) {
	sameAsVM(t, `import std.http;
import std.task;

fn main() {
    let server = http.listen(0)?;
    let _serving = task.run(fn() {
        server.handle(2, fn(r: http.Request) -> http.Response { return http.text("bonjour " + r.path); });
    });
    for path in ["/a", "/b"] {
        let got = http.get("http://127.0.0.1:${server.port}${path}");
        println(got.map(fn(r: http.Response) -> String { return r.body; }));
    }
    server.close();
}
`)
}

// Long texts are joined as ropes, written out when read: appended to,
// prepended to, read in the middle, compared, used as keys.
func TestRopesAsTheVM(t *testing.T) {
	sameAsVM(t, `import std.dict;

fn main() {
    let s = "";
    for i in 0..3000 {
        s = s + "ab" + toString(i % 10);
        if i % 997 == 0 {
            println(s.len(), s.substring(s.len() - 4, s.len()));
        }
    }
    let p = "";
    for i in 0..2000 {
        p = toString(i % 7) + p;
    }
    println(p.len(), p.substring(0, 12), p == p + "", (s + p).len());
    let d = dict.empty<Int>();
    d.set(s, 1);
    d.set(p, 2);
    println(d.getOr(s, 0), d.getOr(p, 0), s.indexOf("9ab0"), "é" + s.substring(0, 3));
    let parts = (s + "," + p).split(",");
    println(parts.len(), parts[1].len(), s.upper().substring(0, 6));
}
`)
}
