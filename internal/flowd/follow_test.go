package flowd_test

import (
	"testing"

	"github.com/qoqiflow/qoqi/internal/flowd"
	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// histories is a store that counts how often its deploys are read.
type histories struct {
	*flowrt.Memory
	read int
}

func (h *histories) History(name string, packages bool) ([]flowrt.Deployed, error) {
	h.read++
	return h.Memory.History(name, packages)
}

// A daemon asks every second whether another deployed: it reads the
// deploys only when one is new, not each time, every package with them.
func TestFollowReadsTheDeploysOnlyWhenOneIsNew(t *testing.T) {
	store := &histories{Memory: flowrt.NewMemory()}
	d, err := flowd.NewOf(nil)
	if err != nil {
		t.Fatal(err)
	}
	d.Deployments = store
	d.Open = func(string) (flowrt.Store, error) { return flowrt.NewMemory(), nil }

	if _, err := store.PutDeployment(flowrt.Deployed{Name: "gone"}); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		if err := d.Follow(); err != nil {
			t.Fatal(err)
		}
	}
	if store.read != 1 {
		t.Fatalf("the deploys read once, for the one that was new: %d", store.read)
	}

	if _, err := store.PutDeployment(flowrt.Deployed{Name: "gone again"}); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		d.Follow()
	}
	if store.read != 2 {
		t.Errorf("and once more for the next: %d", store.read)
	}
}
