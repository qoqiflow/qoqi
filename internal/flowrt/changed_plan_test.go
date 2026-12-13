package flowrt

import (
	"path/filepath"
	"strings"
	"testing"
)

// A look at what changed goes by the index on changed, not through every
// row: the stamp is the last column, after the state, and a walk by the key
// reads every instance's state, at each tick of an idle daemon.
func TestChangedSinceGoesByItsIndex(t *testing.T) {
	store, err := OpenSQLite(filepath.Join(t.TempDir(), "flows.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	rows, err := store.db.Query(`EXPLAIN QUERY PLAN `+store.q(changedSince), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if got := strings.Join(plan, "; "); !strings.Contains(got, "instances_changed") || strings.Contains(got, "SCAN") {
		t.Errorf("the look goes by the index on changed: plan %q", got)
	}
}
