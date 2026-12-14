package flowd

import (
	"fmt"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

func TestMeasureIdentityAndRetention(t *testing.T) {
	t.Setenv("QOQI_TRACE", "1")
	file := filepath.Join(t.TempDir(), "measures.db")
	d := openExplorer(t, file)
	d.hub.recording = true
	rt := &flowrt.Runtime{}
	d.observe(rt)
	inst := &flowrt.Instance{ID: "a", Birth: "one", Flow: "Support"}
	const cost = `{"kind":"measure","name":"session.cost","data":{"unit":"USD","value":0.125,"key":""}}`
	rt.Trace(inst, "run", "normal", "")
	rt.Trace(inst, "trace", cost, "")
	rt.Trace(inst, "trace", `{"kind":"event","name":"session.cost","data":{"unit":"USD","value":100}}`, "")
	rt.Trace(inst, "trace", `{"kind":"measure","name":"session.cost","data":{"unit":"USD","value":null}}`, "")
	rt.Trace(inst, "trace", `{"kind":"measure","name":"session.cost","data":{"unit":"EUR","value":4}}`, "")
	d.flushJournal()
	d.Keep.db.Close()

	// A replay after restart has the same identity, even at a new attempt.
	d = openExplorer(t, file)
	d.hub.recording = true
	rt = &flowrt.Runtime{}
	d.observe(rt)
	rt.Trace(inst, "run", "replay", "")
	rt.Trace(inst, "trace", cost, "new attempt")
	rt.Trace(inst, "trace", `{"kind":"measure","name":"session.cost","data":{"unit":"USD","value":99}}`, "")
	rt.Trace(inst, "trace", `{"kind":"measure","name":"session.cost","data":{"unit":"USD","value":0.25,"key":"extra"}}`, "")
	inst.Birth = "two"
	rt.Trace(inst, "run", "normal", "")
	rt.Trace(inst, "trace", cost, "")
	other := &flowrt.Instance{ID: "b", Birth: "three", Flow: "Report"}
	rt.Trace(other, "run", "normal", "")
	rt.Trace(other, "trace", cost, "")
	d.flushJournal()

	check := func(flow string, count int64, total float64) {
		t.Helper()
		var s Stats
		getExplorer(t, d, "/api/stats?days=2&flow="+flow, 200, &s)
		if len(s.Measures) != 2 || s.Measures[0] != (TraceMeasureStats{"session.cost", "EUR", 1, 4}) || s.Measures[1] != (TraceMeasureStats{"session.cost", "USD", count, total}) {
			t.Fatalf("%s: %+v", flow, s.Measures)
		}
	}
	check("Support", 3, 0.5)
	check("", 4, 0.625)
	if err := d.Keep.pruneJournal(time.Now().AddDate(0, 0, 31)); err != nil {
		t.Fatal(err)
	}
	check("Support", 3, 0.5)
	if err := d.Keep.pruneJournal(time.Now().AddDate(0, 0, 733)); err != nil {
		t.Fatal(err)
	}
	var stats Stats
	getExplorer(t, d, "/api/stats?days=2", 200, &stats)
	if len(stats.Measures) != 0 {
		t.Fatal(stats.Measures)
	}
}

func TestJournalAndStatsCommitTogether(t *testing.T) {
	t.Setenv("QOQI_TRACE", "1")
	d := openExplorer(t, filepath.Join(t.TempDir(), "atomic.db"))
	d.Log = io.Discard
	d.hub.recording = true
	rt := &flowrt.Runtime{}
	d.observe(rt)
	inst := &flowrt.Instance{ID: "a", Birth: "one", Flow: "Support", Status: flowrt.Waiting}
	d.hub.observe([]*flowrt.Instance{inst}, "shop", false)
	rt.Trace(inst, "trace", `{"kind":"measure","name":"tokens","data":{"value":42}}`, "")
	for i := 0; i < 2; i++ {
		rt.Ran("ask", "a/one/1:0:ask#1", false)
	}
	// Reject the last write in the batch, then allow the daemon to retry.
	if _, err := d.Keep.db.Exec("CREATE TRIGGER refuse BEFORE INSERT ON console_steps BEGIN SELECT RAISE(ABORT, 'offline'); END"); err != nil {
		t.Fatal(err)
	}
	d.flushJournal()
	for _, table := range []string{"console_journal", "console_runs", "console_happened", "console_measures", "console_steps"} {
		var count int
		if err := d.Keep.db.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %s", table)).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s: %d, %v", table, count, err)
		}
	}
	if _, err := d.Keep.db.Exec("DROP TRIGGER refuse"); err != nil {
		t.Fatal(err)
	}
	d.flushJournal()
	var s Stats
	getExplorer(t, d, "/api/stats?days=2&flow=Support", 200, &s)
	if len(s.Flows) != 1 || s.Flows[0].Started != 1 || len(s.Steps) != 1 || s.Steps[0].Runs != 2 || len(s.Measures) != 1 || s.Measures[0].Total != 42 {
		t.Fatalf("stats after retry: %+v", s)
	}
	var history page[historyRow]
	getExplorer(t, d, "/api/history?instance=a", 200, &history)
	if history.Total != 4 {
		t.Fatalf("history after retry: %+v", history)
	}
}
