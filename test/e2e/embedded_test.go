package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const embeddedApp = `import std.flow;
import std.flow.{Flow, Inbox};
import std.runtime;
import std.os;
import std.task;
import std.time;

struct Parcel {
    total: Int;
    reply: Inbox<Int> = flow.inbox<Int>(3);
}

impl Flow<String> for Parcel {
    fn run() -> String {
        stage collecting;
        let first = wait self.reply.receive();
        let second = wait self.reply.receive();
        let ctx = runtime.context();
        return "${ctx.program.name}/${ctx.flow?.id}/${ctx.flow?.stage}/${self.total + first + second}";
    }
}

struct Empty {}
impl Flow<Void> for Empty { fn run() {} }

fn main() {
    let mode = os.args()[0];
    let id = os.args()[1];
    let e = (if mode == "remote" { flow.connect() } else { flow.open() }).expect("open");
    defer e.close();
    if mode == "serve" {
        println("ready");
        e.serve().expect("serve");
        println("finished");
        return;
    }
    if mode == "finish" {
        println(e.send(id, "reply", 3, "second").expect("second"));
        println(e.result(id, 8.seconds()).expect("done"));
        println(e.status(id).expect("status"));
        return;
    }
    println(e.start(id, Parcel { total: 20 }).expect("start"));
    println(e.start(id, Parcel { total: 200 }).expect("duplicate start"));
    println(e.start(id, Empty {}).isErr());
    println(e.send(id, "reply", "wrong").isErr());
    println(e.send(id, "reply", 2, "first").expect("first"));
    println(e.send(id, "reply", 42, "first").expect("duplicate message"));
    println(e.result(id, 100.milliseconds()).isErr());
    if mode == "begin" {
        return;
    }
    task.run(fn() {
        wait time.after(60.milliseconds());
        e.send(id, "reply", 3, "second").expect("second");
    });
    println(e.result(id, 8.seconds()).expect("done"));
    println(e.status(id).expect("status"));
    let other = e.start(id + "-cancel", Parcel { total: 0 }).expect("start cancellation");
    e.cancel(other, "withdrawn").expect("cancel");
    println(e.result(other, 8.seconds()).isErr());
    println(e.status(other).expect("failed"));
    let empty = e.start(id + "-empty", Empty {}).expect("empty");
    println(e.result(empty, 8.seconds()).isOk());
    e.close().expect("close");
    println(e.status(id).isErr());
}
`

func embeddedFile(t *testing.T, dir, src string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "parcelapp.qi"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
}

// The server tests require dedicated databases. The daemon may restore
// all deployed programs in them. Use unique IDs across repeated runs.
func TestEmbeddedFlow(t *testing.T) {
	for _, kind := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			store := filepath.Join(dir, "app.db")
			if kind != "sqlite" {
				store = os.Getenv("QOQI_TEST_EMBEDDED_" + strings.ToUpper(kind))
				if store == "" {
					t.Skip("no dedicated " + kind + " database")
				}
			}
			embeddedFile(t, dir, embeddedApp)
			run := func(mode, id, want string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, qoqi, "run", "parcelapp.qi", mode, id)
				cmd.Dir = dir
				cmd.Env = flowEnv(dir, "QOQI_STORE="+store)
				out, err := cmd.Output()
				if e, ok := err.(*exec.ExitError); ok {
					t.Fatalf("%s: %v\n%s\n%s", mode, err, out, e.Stderr)
				}
				if err != nil || strings.TrimSpace(string(out)) != want {
					t.Fatalf("%s: %v\ngot %s\nwant %s", mode, err, out, want)
				}
			}
			prefix := fmt.Sprintf("p:%d", time.Now().UnixNano())
			first := func(id string) string { return id + "\n" + id + "\ntrue\ntrue\ntrue\nfalse\ntrue" }
			result := func(id string) string { return "parcelapp/" + id + "/collecting/25\ndone" }
			full := func(id string) string { return first(id) + "\n" + result(id) + "\ntrue\nfailed\ntrue\ntrue" }
			run("begin", prefix, first(prefix))
			if _, err := os.Stat(filepath.Join(dir, "daemon.json")); !os.IsNotExist(err) {
				t.Fatal("unexpected daemon address")
			}
			run("finish", prefix, "true\n"+result(prefix))
			run("local", prefix+"-local", full(prefix+"-local"))
			// The standalone daemon can take over this same store and answer the
			// same Qoqi API via flow.connect(). Closing the client leaves it alive.
			out := &lockedWriter{}
			daemon := serveIn(t, dir, out, "QOQI_STORE="+store)
			defer func() { terminate(daemon); daemon.Wait() }()
			run("remote", prefix+"-remote", full(prefix+"-remote"))
			if got, code := flowCommand(t, dir, "result", prefix); code != 0 || !strings.Contains(got, "/collecting/25") {
				t.Fatalf("daemon after disconnect: %d %s", code, got)
			}
		})
	}
}

func TestEmbeddedServe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGTERM")
	}
	dir := t.TempDir()
	embeddedFile(t, dir, embeddedApp)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, qoqi, "run", "parcelapp.qi", "serve", "idle")
	cmd.Dir = dir
	cmd.Env = flowEnv(dir)
	out := &lockedWriter{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for !strings.Contains(out.String(), "ready") && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	terminate(cmd)
	if err := cmd.Wait(); err != nil || !strings.Contains(out.String(), "finished") {
		t.Fatalf("shutdown: %v %s", err, out.String())
	}
}

func TestEmbeddedStartup(t *testing.T) {
	for _, kind := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			store := filepath.Join(dir, "shared.db")
			if kind != "sqlite" {
				store = os.Getenv("QOQI_TEST_EMBEDDED_" + strings.ToUpper(kind))
				if store == "" {
					t.Skip("no dedicated database")
				}
			}
			// Fresh program tables on every run, including in an existing database.
			name := fmt.Sprintf("startup%d", time.Now().UnixNano())
			src := strings.ReplaceAll(`import std.flow;
import std.flow.{Flow};
struct Probe {}
impl Flow<Int> for Probe {
    fn run() -> Int { return record(); }
}
step fn record() -> Int {
    println("turn");
    return 42;
}
fn main() {
    let e = flow.open().expect("open");
    defer e.close();
    e.start("shared-id", Probe {}).expect("start");
    println(e.result("shared-id", 10.seconds()).expect("result"));
}`, "Probe", "Probe"+name)
			src = strings.ReplaceAll(src, "shared-id", name)
			if err := os.WriteFile(filepath.Join(dir, name+".qi"), []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			out := &lockedWriter{}
			var cmds []*exec.Cmd
			for range 4 {
				c := exec.CommandContext(ctx, qoqi, "run", name+".qi")
				c.Dir = dir
				c.Env = flowEnv(dir, "QOQI_STORE="+store, "QOQI_LOG_OUTPUT=1")
				c.Stdout, c.Stderr = out, out
				if err := c.Start(); err != nil {
					t.Fatal(err)
				}
				cmds = append(cmds, c)
			}
			for _, c := range cmds {
				if err := c.Wait(); err != nil {
					t.Errorf("%v: %s", err, out.String())
				}
			}
			turns, answers := 0, 0
			for _, line := range strings.Split(out.String(), "\n") {
				switch line {
				case "turn":
					turns++
				case "42":
					answers++
				}
			}
			if turns != 1 || answers != 4 {
				t.Fatalf("expected one turn and four answers, got %s", out.String())
			}
		})
	}
}

func TestEmbeddedVersions(t *testing.T) {
	dir := t.TempDir()
	src := `import std.flow;
import std.flow.{Flow};
import std.os;
struct Price {}
impl Flow<Int> for Price { fn run() -> Int { return 24; } }
fn main() {
    let e = flow.open("sqlite:prices.db", 1, os.args()[0] == "upgrade").expect("open");
    let id = e.start(os.args()[1], Price {}).expect("start");
    println(e.result(id, 5.seconds()).expect("price"));
}`
	run := func(mode, id, want string, success bool) {
		t.Helper()
		got, code := flowCommand(t, dir, "run", "parcelapp.qi", mode, id)
		if (code == 0) != success || !strings.Contains(got, want) {
			t.Fatalf("%s: %d %s", mode, code, got)
		}
	}
	embeddedFile(t, dir, src)
	run("normal", "old", "\n24\n", true)
	embeddedFile(t, dir, strings.Replace(src, "return 24", "return 48", 1))
	run("normal", "new", "different deployed version", false)
	run("upgrade", "new", "\n48\n", true)
	run("normal", "old", "\n24\n", true)
	embeddedFile(t, dir, src)
	run("normal", "old", "different deployed version", false)
}

func TestEmbeddedValidation(t *testing.T) {
	dir := t.TempDir()
	embeddedFile(t, dir, `import std.flow;
import std.flow.{Flow};
struct Job {}
impl Flow<Int> for Job { fn run() -> Int { return 1; } }
fn main() {
    println(flow.open("missing.db", 0).isErr());
    println(flow.open("garbage://foo").isErr());
    println(flow.connect("http://127.0.0.1:1", "dummy").isErr());
    let engine = flow.open().expect("open");
    println(engine.start("", Job {}).isErr());
    println(engine.status("missing").isErr());
    println(engine.cancel("missing").isErr());
    println(engine.close().isOk());
    println(engine.close().isOk());
}`)
	if got, code := flowCommand(t, dir, "run", "parcelapp.qi"); code != 0 || strings.Count(got, "true\n") != 8 {
		t.Fatalf("%d %s", code, got)
	}
	if _, err := os.Stat(filepath.Join(dir, "missing.db")); !os.IsNotExist(err) {
		t.Fatal("invalid open created a store")
	}
	if _, err := os.Stat(filepath.Join(dir, "flows.db")); err != nil {
		t.Fatal(err)
	}
	embeddedFile(t, dir, `import std.flow;
import std.flow.{Flow};
struct Job {}
impl Flow<Bool> for Job { fn run() -> Bool { return flow.open().isOk(); } }
fn main() {}`)
	if got, code := flowCommand(t, dir, "check", "parcelapp.qi"); code == 0 || !strings.Contains(got, "F0001") {
		t.Fatalf("expected flow isolation: %d %s", code, got)
	}
}

func TestEmbeddedCloseWakesWaiter(t *testing.T) {
	dir := t.TempDir()
	embeddedFile(t, dir, `import std.flow;
import std.flow.{Flow, Inbox};
import std.task;
import std.time;
struct Job { reply: Inbox<Int> = flow.inbox<Int>(1); }
impl Flow<Int> for Job { fn run() -> Int { return wait self.reply.receive(); } }
fn main() {
    let e = flow.open().expect("open");
    e.start("job", Job {}).expect("start");
    task.run(fn() {
        wait time.after(100.milliseconds());
        e.close().expect("close");
    });
    println(e.result("job", 1.hours()).reason());
}`)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, qoqi, "run", "parcelapp.qi")
	cmd.Dir = dir
	cmd.Env = flowEnv(dir)
	got, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(got), "engine is closed") {
		t.Fatalf("waiter: %v %s", err, got)
	}
}
