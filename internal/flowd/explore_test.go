package flowd

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowrt"
	"github.com/qoqiflow/qoqi/internal/sqldb"
)

func openExplorer(t *testing.T, file string) *Daemon {
	t.Helper()
	db, kind, err := sqldb.OpenShared(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	keep, err := OpenKeep(db, kind)
	if err != nil {
		t.Fatal(err)
	}
	return &Daemon{Keep: keep, Programs: []Program{{Name: "sample"}}, hub: newHub(), Token: NewToken()}
}

func getExplorer(t *testing.T, d *Daemon, path string, expected int, value any) {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Authorization", "Bearer "+d.Token)
	rr := httptest.NewRecorder()
	d.Handler().ServeHTTP(rr, req)
	if rr.Code != expected {
		t.Fatalf("%s: %d %s", path, rr.Code, rr.Body.String())
	}
	if value != nil {
		if err := json.Unmarshal(rr.Body.Bytes(), value); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRunExplorer(t *testing.T) {
	t.Setenv("QOQI_SEARCH_FIELDS", "author,amount")
	d := openExplorer(t, filepath.Join(t.TempDir(), "explore.db"))
	var batch []observation
	for i := 0; i < 55; i++ {
		id := fmt.Sprintf("order:%02d", i)
		v := &View{ID: id, Birth: id, Flow: "Order", Started: 100, Version: "sha256:abcdef", Status: "done", Stage: "charge", Fields: json.RawMessage(`{"author":"Léa","amount":12}`)}
		if i == 4 {
			v.Status = "waiting"
			v.Awaits = []string{"inbox:confirm"}
			v.Fields = json.RawMessage(`{"author":"Tim_100%","amount":4}`)
		}
		batch = append(batch, observation{Event: Event{Instance: v, ID: id, At: time.UnixMilli(200).Format(time.RFC3339Nano), Kind: "instance"}, program: "sample", birth: id, retries: i % 3})
	}
	if err := d.Keep.recordBatch(batch); err != nil {
		t.Fatal(err)
	}
	read := func(q string) page[runRow] {
		var result page[runRow]
		getExplorer(t, d, "/api/runs?"+q, 200, &result)
		return result
	}
	for _, sort := range []string{"instance", "-started", "updated", "-steps", "duration", "-duration", "-retries"} {
		prefix := "limit=25&sort=" + sort
		a := read(prefix)
		b := read(prefix + "&cursor=" + a.Next)
		c := read(prefix + "&cursor=" + b.Next)
		back := read(prefix + "&cursor=" + c.Previous)
		if a.Total != 55 || a.Previous != "" || len(c.Items) != 5 || c.Next != "" || !reflect.DeepEqual(b.Items, back.Items) {
			t.Fatalf("%s: inconsistent pages", sort)
		}
		seen := map[string]bool{}
		for _, p := range []page[runRow]{a, b, c} {
			for _, v := range p.Items {
				if seen[v.ID] || v.Fields != nil || v.Result != nil {
					t.Fatalf("%s: duplicate or raw data: %+v", sort, v)
				}
				seen[v.ID] = true
			}
		}
		if len(seen) != 55 {
			t.Fatalf("only %d records", len(seen))
		}
	}
	for q, n := range map[string]int64{
		"inbox=1": 1, "status=done,stopped": 54, "field=author%3DL%C3%A9a": 54, "field=amount%3D4": 1,
		"stage=charge&flow=Order&version=abc&from=100&to=101": 55, "from=101": 0, "to=100": 0, "q=" + url.QueryEscape("_100%"): 1,
		"q=" + url.QueryEscape("lÉa"): 54, "minRetries=2": 18, "instance=order:04": 1, "parent=missing": 0,
	} {
		if got := read(q).Total; got != n {
			t.Errorf("%s: expected %d got %d", q, n, got)
		}
	}
	for _, invalid := range []string{"cursor=bad", "limit=0", "limit=101", "sort=raw", "status=invalid", "minRetries=-1", "from=x", "field=x"} {
		getExplorer(t, d, "/api/runs?"+invalid, 400, nil)
	}
	var counts struct {
		Inbox int
		Flows map[string]map[string]int
	}
	getExplorer(t, d, "/api/run-counts", 200, &counts)
	if counts.Inbox != 1 || counts.Flows["Order"]["done"] != 54 {
		t.Fatalf("counts: %+v", counts)
	}
	d.Programs = nil
	if read("").Total != 0 {
		t.Fatal("undeployed instances still listed")
	}
}

func TestPersistentJournal(t *testing.T) {
	t.Setenv("QOQI_JOURNAL_OUTPUT", "1")
	file := filepath.Join(t.TempDir(), "journal.db")
	d := openExplorer(t, file)
	d.hub.recording = true
	v := &flowrt.Instance{ID: "x/2", Birth: "one", Flow: "Order", Status: "waiting", WakeAt: flowrt.Never, Started: 100, Fields: []byte(`{"item":"a"}`)}
	observe := func() { d.hub.observe([]*flowrt.Instance{v}, "sample", false); d.flushJournal() }
	observe()
	d.note(v.ID, "step", "charge", "x/2/one/0:0:charge#1")
	fmt.Fprintln(d.hub.writer(v.ID), "logged")
	v.Status = "done"
	observe()
	d.Keep.db.Close()
	d = openExplorer(t, file)
	d.hub.recording = true
	observe()
	var h page[historyRow]
	getExplorer(t, d, "/api/history?instance=x%2F2&birth=one&limit=2", 200, &h)
	if h.Total != 4 || len(h.Items) != 2 || h.Items[0].Label != "done" || h.Items[1].Label != "logged" || h.Next == "" {
		t.Fatalf("after restart: %+v", h)
	}
	var tail page[historyRow]
	getExplorer(t, d, "/api/history?limit=2&cursor="+h.Next, 200, &tail)
	if len(tail.Items) != 2 || tail.Items[0].Key == "" || tail.Items[1].Label != "waiting" {
		t.Fatalf("older history: %+v", tail)
	}
	var output page[historyRow]
	getExplorer(t, d, "/api/history?kind=output&q=LOG", 200, &output)
	if output.Total != 1 || !strings.Contains(output.Items[0].Label, "logged") {
		t.Fatalf("output: %+v", output)
	}
}

func TestTraceJournalSeparateFromOutput(t *testing.T) {
	t.Setenv("QOQI_TRACE", "1")
	t.Setenv("QOQI_JOURNAL_OUTPUT", "0")
	d := openExplorer(t, filepath.Join(t.TempDir(), "traces.db"))
	d.hub.recording = true
	rt := &flowrt.Runtime{}
	d.observe(rt)
	v := &flowrt.Instance{ID: "analysis", Birth: "one", Flow: "Analysis"}
	rt.Trace(v, "run", "Execution picked up", "")
	const label = `{"kind":"event","name":"ModelUsage","data":{"tokens":42}}`
	fmt.Fprintln(d.hub.writer(v.ID), label)
	rt.Trace(v, "trace", label, "charge#1")
	d.flushJournal()
	var h page[historyRow]
	getExplorer(t, d, "/api/history?instance=analysis&birth=one&kind=trace&q=modelusage", 200, &h)
	if h.Total != 1 || len(h.Items) != 1 || h.Items[0].Label != label || h.Items[0].Key != "charge#1" {
		t.Fatalf("trace: %+v", h)
	}
	var output page[historyRow]
	getExplorer(t, d, "/api/history?kind=output", 200, &output)
	if output.Total != 0 {
		t.Fatalf("output was persisted: %+v", output)
	}
}

func TestPrivateTracePolicy(t *testing.T) {
	t.Setenv("QOQI_TRACE", "0")
	d := openExplorer(t, filepath.Join(t.TempDir(), "private.db"))
	d.hub.recording = true
	rt := &flowrt.Runtime{}
	d.observe(rt)
	feed := d.hub.subscribe()
	defer d.hub.unsubscribe(feed)
	v := &flowrt.Instance{ID: "order", Birth: "one", Flow: "Order"}
	rt.Trace(v, "run", "Execution picked up", "")
	rt.Trace(v, "trace", `{"data":"private"}`, "charge#1")
	rt.Trace(v, "trace", `{"kind":"measure","name":"cost","data":{"value":1}}`, "")
	d.flushJournal()
	var h page[historyRow]
	getExplorer(t, d, "/api/history?instance=order", 200, &h)
	if h.Total != 1 || h.Items[0].Kind != "run" {
		t.Fatalf("unexpected history: %+v", h)
	}
	var stats Stats
	getExplorer(t, d, "/api/stats?days=1", 200, &stats)
	if len(stats.Measures) != 0 {
		t.Fatal("private measurements were aggregated")
	}
	for len(feed) > 0 {
		if e := <-feed; e.Kind == "trace" {
			t.Fatal("trace was sent to subscribers")
		}
	}
}
