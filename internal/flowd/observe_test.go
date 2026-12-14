package flowd

import (
	"path/filepath"
	"testing"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// An instance that starts and ends between two looks counts as started.
// A prior run that was already done on the first look has no known start.
func TestAnInstanceThatEndedBeforeItWasSeenRunningStarted(t *testing.T) {
	d := openExplorer(t, filepath.Join(t.TempDir(), "journal.db"))
	d.hub.recording = true
	old := &flowrt.Instance{ID: "old", Birth: "1", Flow: "Greet", Status: flowrt.Done}
	quick := &flowrt.Instance{ID: "g", Birth: "2", Flow: "Greet", Status: flowrt.Done}
	d.hub.observe([]*flowrt.Instance{old}, "greet", false)
	d.hub.observe([]*flowrt.Instance{old, quick}, "greet", false)
	d.flushJournal()
	var stats Stats
	getExplorer(t, d, "/api/stats?days=2", 200, &stats)
	if len(stats.Flows) != 1 || stats.Flows[0].Started != 1 || stats.Flows[0].Done != 2 {
		t.Fatalf("unexpected totals: %+v", stats.Flows)
	}
	rows, err := d.Keep.Since(0)
	if err != nil || len(rows) != 3 {
		t.Fatalf("statuses: %+v, %v", rows, err)
	}
	for _, h := range rows {
		if h.Status == "running" && h.Instance != "g" {
			t.Fatalf("unexpected start: %+v", h)
		}
	}
}
