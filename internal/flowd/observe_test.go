package flowd

import (
	"testing"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// An instance started and ended between two looks was started all the
// same: the activity counts it, as it counts one seen running. One that
// had ended before the daemon first looked is not counted again.
func TestAnInstanceThatEndedBeforeItWasSeenRunningStarted(t *testing.T) {
	h := newHub()
	old := &flowrt.Instance{ID: "old", Birth: "1", Flow: "Greet", Status: flowrt.Done}
	if got := h.observe([]*flowrt.Instance{old}, "greet"); len(got) != 1 || got[0].Status != "done" {
		t.Fatalf("expected the old instance seen as done only, got %v", got)
	}
	quick := &flowrt.Instance{ID: "g", Birth: "2", Flow: "Greet", Status: flowrt.Done}
	got := h.observe([]*flowrt.Instance{old, quick}, "greet")
	if len(got) != 2 || got[0].Status != "running" || got[1].Status != "done" || got[0].Instance != "g" {
		t.Fatalf("expected g to have run, then be done, got %v", got)
	}
}
