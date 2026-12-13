package flowrt_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// frozenElsewhere makes the state of an instance one another qoqi froze:
// its machine is another module, a runtime or a generator since changed.
func frozenElsewhere(t *testing.T, store flowrt.Store, id string) {
	t.Helper()
	inst, ok, err := store.Get(id)
	if err != nil || !ok || inst.State == nil {
		t.Fatalf("expected %s frozen, got %v %v", id, ok, err)
	}
	var state map[string]any
	if err := json.Unmarshal(inst.State, &state); err != nil {
		t.Fatal(err)
	}
	state["module"] = strings.Repeat("0", 64)
	if inst.State, err = json.Marshal(state); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(inst); err != nil {
		t.Fatal(err)
	}
}

// An instance frozen by a qoqi whose machine was another cannot be
// thawed: it is played again from its last stage, as one that moves to a
// new version is. What its steps did is found by their keys, and nothing
// leaves twice.
func TestAnInstanceFrozenByAnotherQoqiIsPlayedAgain(t *testing.T) {
	var out bytes.Buffer
	store := flowrt.NewMemory()
	clock := handClock(1_000_000)
	before := chatAnswered(t, store, clock, &out)
	if got := worldLines(out.String()); len(got) != 1 {
		t.Fatalf("expected one answer before, got %v", got)
	}
	frozenElsewhere(t, store, "c1")

	// The hour passes: it goes on from its stage, its answer found
	rt := noticeRuntime(t, chatV1, store, clock, &out)
	clock.Add(60 * 60 * 1000)
	settle(t, rt)
	inst, _, _ := store.Get("c1")
	if inst.Status != flowrt.Waiting || inst.Stopped != "" || inst.Version != before.Version {
		t.Fatalf("expected it waiting again on its version, got %s %q %s", inst.Status, inst.Stopped, inst.Version)
	}
	if got := worldLines(out.String()); len(got) != 1 {
		t.Errorf("expected the answer not to leave twice, got %v", got)
	}

	// Frozen by this machine now: two days of silence, a nudge, once
	clock.Add(2 * day)
	settle(t, rt)
	if got := worldLines(out.String()); len(got) != 2 || !strings.Contains(got[1], "nudge ann 1") {
		t.Errorf("expected one nudge after the answer, got %v", got)
	}
	inst, _, _ = store.Get("c1")
	if inst.Status != flowrt.Waiting || inst.Stopped != "" {
		t.Fatalf("expected it waiting for the next nudge, got %s %q", inst.Status, inst.Stopped)
	}
}
