package flowrt_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

func TestRuntimeContextInNewerStep(t *testing.T) {
	var out bytes.Buffer
	store := flowrt.NewMemory()
	old := started(t, store, &out)
	code := subscription(`
        let ctx = runtime.context();
        println("context", ctx.program.name, ctx.program.version, ctx.flow?.version, ctx.flow?.id,
            ctx.flow?.stage, ctx.flow?.pass, ctx.step?.name);
        return 300;`, "let count = 0;", " + count")
	newer := compiled(t, "import std.runtime;\n"+code)
	rt := flowrt.New(newer, store, &out)
	rt.Name = "subscriptions"
	if err := rt.RunUntilIdle(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	want := "context subscriptions " + newer.Fingerprint() + " " + old.Version + " sub month "
	if !strings.Contains(out.String(), want+"2 bill\n"+want+"3 bill\n") {
		t.Fatalf("expected the new step in the old flow, got:\n%s", out.String())
	}
}

// An undo starts with a fresh machine, after the old one has gone away.
// The latest stage may be newer than the last safe replay checkpoint.
func TestContextStageAcrossSQLiteRestartAndUndo(t *testing.T) {
	chunk := compiled(t, `import std.flow;
import std.flow.{Flow};
import std.runtime;
import std.time;
import std.task;
struct Hold {}
impl Flow<String> for Hold {
 fn run() -> String {
    flow.undo(release, "item");
    stage ready;
    let t = task.start(fn() -> String { wait time.after(1.days()); return "ok"; });
    stage active;
    let result = wait t;
    return result.expect("task");
 }
}
step fn release(item: String) -> Result<Void, String> {
 let ctx = runtime.context();
 println(item, ctx.flow?.id, ctx.flow?.stage, ctx.flow?.pass, ctx.step?.name, ctx.cancellation);
 return Ok(null);
}
fn main() {}`)
	path := filepath.Join(t.TempDir(), "state.db")
	var out bytes.Buffer
	start := func() (*flowrt.Runtime, *flowrt.SQL) {
		db, err := flowrt.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		rt := flowrt.New(chunk, db, &out)
		rt.Name = "holds"
		return rt, db
	}
	rt, db := start()
	if _, err := rt.Start("hold1", "Hold", []byte(`{"$type":"Hold"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RunDue(); err != nil {
		t.Fatal(err)
	}
	db.Close()
	rt, db = start()
	defer db.Close()
	inst, ok, err := db.Get("hold1")
	if err != nil || !ok || inst.CurrentStage() != "active" || inst.AtStage == nil || inst.AtStage.Name != "ready" {
		t.Fatalf("stage mismatch: %#v %v", inst, err)
	}
	if err := rt.Cancel("hold1", "withdrawn"); err != nil {
		t.Fatal(err)
	}
	if err := rt.RunUntilIdle(3 * time.Second); err != nil {
		t.Fatal(err)
	}
	if out.String() != "item hold1 active 2 release withdrawn\n" {
		t.Fatal(out.String())
	}
}

func TestPreviewPreservesProgramName(t *testing.T) {
	store := flowrt.NewMemory()
	var out bytes.Buffer
	stoppedIn(t, buggy, store, &out)
	src := "import std.runtime;\n" + shopVersion("", "paying", "charge(hold, self.amount)", `if runtime.context().program.name != "orders" { panic("wrong deployment"); }`)
	rt := flowrt.New(compiled(t, src), store, &out)
	rt.Name = "orders"
	plan, err := rt.DryResume("o")
	if err != nil || plan.Stopped != "" || len(plan.Next) == 0 || !strings.Contains(plan.Next[0], "ship") {
		t.Fatalf("wrong preview: %+v %v", plan, err)
	}
}
