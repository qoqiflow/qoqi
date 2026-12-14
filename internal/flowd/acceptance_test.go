package flowd_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowd"
	"github.com/qoqiflow/qoqi/internal/flowrt"
	"github.com/qoqiflow/qoqi/internal/project"
)

func reviewStore(t *testing.T) (*flowd.Daemon, *flowrt.SQL) {
	t.Helper()
	db, err := flowrt.OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return reviewDaemon(t, db), db
}

func reviewDaemon(t *testing.T, db *flowrt.SQL) *flowd.Daemon {
	d, err := flowd.NewOf(nil)
	if err != nil {
		t.Fatal(err)
	}
	d.Deployments = db
	d.Open = func(name string) (flowrt.Store, error) { return db.DaemonProgram(name) }
	return d
}

func TestIndependentStorage(t *testing.T) {
	t.Setenv("QOQI_SQLITE_SYNC", "")
	_, s := reviewStore(t)
	db, _ := s.Database()
	for _, q := range []string{"SELECT sqlite_version()", "PRAGMA journal_mode", "PRAGMA synchronous"} {
		var x string
		if err := db.QueryRow(q).Scan(&x); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s = %s", q, x)
		switch q {
		case "SELECT sqlite_version()":
			var a, b, c int
			if _, err := fmt.Sscanf(x, "%d.%d.%d", &a, &b, &c); err != nil || a*1000000+b*1000+c < 3051003 {
				t.Fatalf("unexpected SQLite %s", x)
			}
		case "PRAGMA journal_mode":
			if x != "wal" {
				t.Fatal(x)
			}
		case "PRAGMA synchronous":
			if x != "2" {
				t.Fatal(x)
			}
		}
	}
	t.Log("connections", db.Stats().MaxOpenConnections)
}

func TestIndependentQueueRevision(t *testing.T) {
	d, db := reviewStore(t)
	config := func(endpoint string) *flowd.Package {
		pkg := packageOf(t, "tally", tally(1))
		pkg.Queues = map[string]project.QueueConfig{"notes": {URL: endpoint, Secret: "dummy-for-local-test"}}
		return pkg
	}
	endpoint := func(d *flowd.Daemon) string {
		return d.Programs[0].Runtime.Queues.(*flowrt.HTTPQueues).Queues["notes"].URL
	}
	for i, target := range []string{"https://before.invalid", "https://after.invalid"} {
		r, err := d.Deploy(config(target), false)
		if err != nil {
			t.Fatal(err)
		}
		if r.Same || int(r.Seq) != i+1 || endpoint(d) != target {
			t.Fatal("missing configuration revision")
		}
		t.Logf("seq=%d same=%v runtime=%s", r.Seq, r.Same, endpoint(d))
	}
	next := reviewDaemon(t, db)
	if err := next.Restore(); err != nil {
		t.Fatal(err)
	}
	if endpoint(d) != endpoint(next) {
		t.Errorf("live=%s restored=%s", endpoint(d), endpoint(next))
	}
}

func TestIndependentBatch(t *testing.T) {
	d, db := reviewStore(t)
	a := packageOf(t, "group-a", tally(1))
	b := packageOf(t, "group_a", strings.ReplaceAll(tally(1), "Tally", "TallyB"))
	pkgs := []*flowd.Package{a, b}
	if _, err := d.DeployAll(pkgs, true); err == nil {
		t.Error("accepted conflicting table names during preflight")
	}
	_, err := d.DeployAll(pkgs, false)
	if err == nil {
		t.Fatal("published conflicting names")
	}
	history, e := db.Deployments()
	if e != nil {
		t.Fatal(e)
	}
	if err != nil && (len(d.Programs) > 0 || len(history) > 0) {
		t.Errorf("batch refused with %d live, %d persisted", len(d.Programs), len(history))
	}
}

// Widen the overlap if two requests reach storage together. The daemon
// may also serialize admission before reaching this point.
type joiningStore struct {
	flowrt.Store
	ready chan struct{}
}

func (s joiningStore) Create(inst *flowrt.Instance) (bool, *flowrt.Instance, error) {
	s.ready <- struct{}{}
	for i := 0; i < 50 && len(s.ready) < 2; i++ {
		time.Sleep(time.Millisecond)
	}
	return s.Store.Create(inst)
}

func TestIndependentNaming(t *testing.T) {
	d, db := reviewStore(t)
	ready := make(chan struct{}, 2)
	d.Open = func(name string) (flowrt.Store, error) {
		store, err := db.DaemonProgram(name)
		return joiningStore{store, ready}, err
	}
	for _, name := range []string{"East", "West"} {
		if _, err := d.Deploy(packageOf(t, name, strings.ReplaceAll(tally(1), "Tally", name)), false); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(d.Handler())
	defer server.Close()
	ch := make(chan string, 2)
	for _, name := range []string{"East", "West"} {
		go func() {
			req, _ := http.NewRequest("POST", server.URL+"/api/instances", strings.NewReader(fmt.Sprintf(`{"id":"review1","flow":"%s","fields":{"owner":"sample"}}`, name)))
			req.Header.Set("Authorization", "Bearer "+d.Token)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				ch <- err.Error()
				return
			}
			defer res.Body.Close()
			io.Copy(io.Discard, res.Body)
			ch <- fmt.Sprintf("%s %d", name, res.StatusCode)
		}()
	}
	a, b := <-ch, <-ch
	if !(strings.HasSuffix(a, " 201") && strings.HasSuffix(b, " 409") || strings.HasSuffix(b, " 201") && strings.HasSuffix(a, " 409")) {
		t.Fatal(a, b)
	}
	n := 0
	for _, p := range d.Programs {
		if _, ok, _ := p.Runtime.Store.Get("review1"); ok {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d owners of review1", n)
	}
}

// A temporarily unavailable read path produces nil, the same value
// SQL.List returns when its query fails. Writes still succeed.
type missedRead struct {
	flowrt.Store
	miss bool
}

func (s *missedRead) List(flow string, status flowrt.Status) []*flowrt.Instance {
	if s.miss {
		return nil
	}
	return s.Store.List(flow, status)
}

func TestIndependentIncompleteInventory(t *testing.T) {
	d, db := reviewStore(t)
	base, err := db.Program("tally")
	if err != nil {
		t.Fatal(err)
	}
	store := &missedRead{Store: base}
	d.Open = func(string) (flowrt.Store, error) { return store, nil }
	if _, err := d.Deploy(packageOf(t, "tally", tally(1)), false); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Programs[0].Runtime.Start("wait", "Tally", []byte(`{"$type":"Tally","owner":"sample"}`)); err != nil {
		t.Fatal(err)
	}
	if err := d.Undeploy("tally"); err == nil {
		t.Fatal("control should be refused")
	}
	store.miss = true
	err = d.Undeploy("tally")
	store.miss = false
	if err == nil {
		t.Errorf("undeploy accepted while %d records remained, %d programs served", len(store.List("", "")), len(d.Programs))
	}
}

func TestFailedBatchCommit(t *testing.T) {
	d, db := reviewStore(t)
	conn, _ := db.Database()
	if _, err := conn.Exec("CREATE TRIGGER fail_second BEFORE INSERT ON deploys WHEN NEW.name='second' BEGIN SELECT RAISE(ABORT,'second unavailable'); END"); err != nil {
		t.Fatal(err)
	}
	pkgs := []*flowd.Package{packageOf(t, "first", tally(1)), packageOf(t, "second", strings.ReplaceAll(tally(1), "Tally", "TallyB"))}
	if _, err := d.DeployAll(pkgs, true); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DeployAll(pkgs, false); err == nil || !strings.Contains(err.Error(), "second unavailable") {
		t.Fatalf("expected second insert to fail: %v", err)
	}
	history, err := db.Deployments()
	if err != nil || len(history) != 0 || len(d.Programs) != 0 {
		t.Fatalf("partial batch: %v, %d entries, %d active", err, len(history), len(d.Programs))
	}
}

func TestDuplicateLegacyInstancesBlockStartup(t *testing.T) {
	_, db := reviewStore(t)
	for _, name := range []string{"east", "west"} {
		legacy, err := db.Program(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := legacy.Create(&flowrt.Instance{ID: "duplicate", Flow: name, Status: flowrt.Done}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.DaemonProgram("east"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DaemonProgram("west"); !errors.Is(err, flowrt.ErrNameOwned) {
		t.Fatalf("duplicate legacy ownership: %v", err)
	}
}
