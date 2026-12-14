package wasmrt

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/compiler"
	qerrors "github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

func TestFreezeAcrossInitialHeapEnd(t *testing.T) {
	p := pool{top: blockSize + 2, offsets: []int32{-1, 0}, pristine: []byte{1, 2}}
	block := make([]byte, blockSize)
	copy(block, p.pristine)
	if !p.same(blockSize, block) || !p.same(blockSize, block[:1]) {
		t.Fatal("the last partial block should match with a zero tail")
	}
	block[2] = 3
	if p.same(blockSize, block) {
		t.Fatal("a write past the initial heap must be frozen")
	}
}

// Tasks that wait for the clock, a heap with what they made, a closure
// that counts: the program frozen every time no task can go on, and taken
// up each time in a new machine from the bytes alone, says what it says
// when it runs straight through.
const sleepers = `
import std.task;
import std.time;

struct Note {
    who: String;
    lines: [String] = [];
}

fn main() {
    let notes: [Note] = [];
    let counter = 0;
    let count = fn() -> Int {
        counter += 1;
        return counter;
    };

    let workers = [1, 2, 3].map(n -> task.start(fn() -> Int {
        let note = Note { who: "worker ${n}" };
        notes.push(note);
        for round in 0..3 {
            note.lines.push("round ${round} of ${n}, count ${count()}");
            wait time.after(([0, 70, 110, 130][n]).milliseconds());
        }
        return n * 10;
    }));

    let total = 0;
    for w in workers {
        total += (wait w).expect("a worker");
    }
    for note in notes {
        println(note.who, note.lines);
    }
    println("total", total, "counted", counter);
}
`

func compileModule(t *testing.T, src string) (*wasmgen.Result, *qerrors.Handler) {
	t.Helper()
	errs := qerrors.NewHandler()
	mod, err := Compile(src, "test.qi", compiler.Options{}, errs)
	if errs.HasErrors() {
		t.Fatalf("compiling: %v", errs.Diagnostics)
	}
	if err != nil {
		t.Fatal(err)
	}
	return mod, errs
}

func TestFrozenAtEveryIdleAndThawedInANewMachine(t *testing.T) {
	mod, errs := compileModule(t, sleepers)
	ctx := context.Background()

	var straight bytes.Buffer
	if _, err := RunMain(ctx, mod, Config{Out: &straight, SourceLine: errs.SourceLine}); err != nil {
		t.Fatal(err)
	}

	// Frozen every time no task can go on; taken up, in a new machine,
	// once the clock has come to the first task that waits for it
	var out bytes.Buffer
	var wake int64
	freezeAtIdle := func(m *Machine) error {
		wake = m.NextWake()
		state, err := m.Freeze()
		if err != nil {
			return err
		}
		return &FrozenError{State: state}
	}
	cfg := Config{Out: &out, SourceLine: errs.SourceLine, OnIdle: freezeAtIdle}
	m, err := New(ctx, mod, cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Run("main")
	m.Close()
	freezes := 0
	for {
		var frozen *FrozenError
		if !errors.As(err, &frozen) {
			break
		}
		freezes++
		if freezes > 100 {
			t.Fatal("frozen too many times")
		}
		state := append([]byte(nil), frozen.State...)
		if d := wake - time.Now().UnixMilli(); wake >= 0 && d > 0 {
			time.Sleep(time.Duration(d) * time.Millisecond)
		}
		if m, err = Thaw(ctx, mod, cfg, state); err != nil {
			t.Fatal(err)
		}
		_, err = m.Resume()
		m.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	if freezes == 0 {
		t.Fatal("never frozen")
	}
	if out.String() != straight.String() {
		t.Fatalf("thawed %d times, it said\n%s\nstraight through\n%s", freezes, out.String(), straight.String())
	}
	if !strings.Contains(out.String(), "total 60 counted 9") {
		t.Fatalf("unexpected output:\n%s", out.String())
	}
	t.Logf("frozen %d times", freezes)
}
