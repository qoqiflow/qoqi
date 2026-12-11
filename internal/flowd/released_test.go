package flowd_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/compiler"
	lerrors "github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/flowd"
	"github.com/qoqiflow/qoqi/internal/flowrt"
	"github.com/qoqiflow/qoqi/internal/project"
)

// A store written by qoqi v0.2.6, whose bytecode is of format 11, which
// this qoqi does not read: appbot deployed with qoqi deploy appbot/, its
// package wabot in vendor/, its queue in qoqi.json, and three
// conversations waiting at their stage, c1 and c2 after a message each.
// testdata/v0.2.6/appbot is its project.

// releasedDaemon is a daemon started on a copy of a store of v0.2.6.
type releasedDaemon struct {
	d      *flowd.Daemon
	server *httptest.Server
	out    *lines
	log    *lines
}

func startOnReleased(t *testing.T, name string) *releasedDaemon {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "v0.2.6", name+".db"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "flows.db")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := flowrt.OpenStore(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	// The queue of appbot, as its qoqi.json says, from the environment
	t.Setenv("BOT_URL", "http://127.0.0.1:9/bot")
	t.Setenv("BOT_SECRET", "s")

	d, err := flowd.NewOf(nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &releasedDaemon{d: d, out: &lines{}, log: &lines{}}
	d.Open = func(name string) (flowrt.Store, error) { return store.Program(name) }
	d.Deployments, d.Workers, d.Out, d.Log = store, 4, r.out, r.log
	if err := d.Restore(); err != nil {
		t.Fatalf("the daemon does not start: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		d.Run(ctx, 5*time.Millisecond)
		close(done)
	}()
	r.server = httptest.NewServer(d.Handler())
	t.Cleanup(func() {
		r.server.Close()
		cancel()
		<-done
	})
	return r
}

func (r *releasedDaemon) send(t *testing.T, id, text, key string) {
	t.Helper()
	if status, body := call(t, r.d, r.server, "POST", "/api/instances/"+id+"/inboxes/inbox", `{"message": {"text": "`+text+`"}, "key": "`+key+`"}`); status != http.StatusOK {
		t.Fatalf("send %s to %s: %d %s", text, id, status, body)
	}
}

func (r *releasedDaemon) result(t *testing.T, id string) string {
	t.Helper()
	_, result := call(t, r.d, r.server, "GET", "/api/instances/"+id+"/result?wait=10s", "")
	return strings.TrimSpace(result)
}

// goOn checks that the conversations go on where v0.2.6 left them: c1
// took one message, c3 none.
func (r *releasedDaemon) goOn(t *testing.T) {
	t.Helper()
	r.send(t, "c1", "again", "n1")
	r.send(t, "c1", "bye", "n2")
	r.send(t, "c3", "bye", "n3")
	if got := r.result(t, "c1"); got != "2" {
		t.Errorf("expected c1 to have taken two messages, got %s; printed %v", got, r.out.seen)
	}
	if got := r.result(t, "c3"); got != "0" {
		t.Errorf("expected c3 to have taken none, got %s", got)
	}
	if !r.out.has("reply +111 AGAIN") || r.out.has("reply +111 HI") {
		t.Errorf("expected c1 to answer the new message, and not the one before again; printed %v", r.out.seen)
	}
}

func TestADaemonTakesUpAStoreOfV026WhenItIsDeployedTo(t *testing.T) {
	r := startOnReleased(t, "appbot")
	if !r.log.said("qoqi: appbot was deployed with bytecode format 11, which this qoqi does not read: deploy it again (qoqi deploy); its 3 instances alive wait until then, and nothing of theirs is lost") {
		t.Errorf("expected the daemon to say why appbot is not served, said %v", r.log.seen)
	}
	if len(r.d.Flows) != 0 {
		t.Fatalf("expected nothing served, got %v", r.d.Flows)
	}
	if status, body := call(t, r.d, r.server, "GET", "/api/instances", ""); status != http.StatusOK || strings.Count(body, `"aside": "appbot was deployed with bytecode format 11`) != 3 {
		t.Errorf("expected its three conversations set aside: %d %s", status, body)
	}

	// Deployed again, dry first, from its project: the conversations move
	// to it from the stages the lock of v0.2.6 keeps
	for _, dry := range []bool{true, false} {
		status, body := call(t, r.d, r.server, "POST", "/api/deploy", deployBody(t, released(t, "appbot"), dry))
		if status != http.StatusOK || !strings.Contains(body, `"moved": 3`) {
			t.Fatalf("a deploy, dry %v: %d %s", dry, status, body)
		}
	}
	r.goOn(t)
}

// released is the package of a project of testdata/v0.2.6, compiled as
// qoqi deploy does.
func released(t *testing.T, name string) *flowd.Package {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("testdata", "v0.2.6", name))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := project.Find(dir)
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := cfg.EntryFile()
	errs := lerrors.NewHandler()
	result, err := compiler.CompileFileOptions(entry, compiler.Options{Root: cfg.RootDir(), Packages: cfg.PackageDirs(), Queues: cfg.QueueNames()}, errs)
	if err != nil || errs.HasErrors() {
		t.Fatalf("%v %v", err, errs.Diagnostics)
	}
	sources := map[string]string{}
	filepath.Walk(dir, func(file string, info os.FileInfo, err error) error {
		if err == nil && strings.HasSuffix(file, ".qi") {
			data, _ := os.ReadFile(file)
			sources[file] = string(data)
		}
		return nil
	})
	pkg, err := flowd.PackageOf("appbot", entry, result.AST, result.Chunk, sources)
	if err != nil {
		t.Fatal(err)
	}
	pkg.Queues = cfg.Queues
	return pkg
}

// deployBody is the request of qoqi deploy for a package.
func deployBody(t *testing.T, pkg *flowd.Package, dry bool) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{"programs": []*flowd.Package{pkg}, "dry": dry})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
