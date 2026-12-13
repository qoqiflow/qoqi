package flowrt_test

import (
	"bytes"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/program"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// A version whose bytecode this qoqi cannot read, kept by a qoqi of
// another bytecode format: its instances never run there again, and move
// to the newest from the stages the lock of its deploy says, played again
// from their last stage. One that cannot move is set aside, neither run
// nor failed, and says why, until a version it moves to is deployed.

// older is the version a qoqi of another bytecode format gave chatV1.
const older = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// refusedFormat is a program in a format this qoqi refuses: its IR says
// a format no qoqi wrote.
func refusedFormat(t *testing.T, prog *program.Program) []byte {
	t.Helper()
	code, err := prog.Encode()
	if err != nil {
		t.Fatal(err)
	}
	code = bytes.Replace(code, []byte(`"format":"`+ir.Format+`"`), []byte(`"format":"qoqi.ir/999"`), 1)
	if _, err := program.Decode(code); err == nil {
		t.Fatal("the program is read still")
	}
	return code
}

// chatKeptByAnotherQoqi is a chat that answered a message and lets the
// hour pass, on the version a qoqi of another bytecode format gave the
// first version: the store keeps it in that format.
func chatKeptByAnotherQoqi(t *testing.T, store flowrt.Store, clock *atomic.Int64, out *bytes.Buffer) *flowrt.Instance {
	t.Helper()
	inst := chatAnswered(t, store, clock, out)
	if err := store.PutVersion(older, refusedFormat(t, compiled(t, chatV1))); err != nil {
		t.Fatal(err)
	}
	inst.Version = older
	if err := store.Save(inst); err != nil {
		t.Fatal(err)
	}
	return inst
}

// lockOfChatV1 gives the stages of the older version, as its lock keeps them.
func lockOfChatV1(t *testing.T) func(string) (flowrt.Shapes, bool) {
	shapes := flowrt.ShapesOf(compiled(t, chatV1), []string{"Chat"})
	return func(version string) (flowrt.Shapes, bool) {
		return shapes, version == older
	}
}

func TestAnInstanceOnABytecodeThisQoqiCannotReadMovesFromTheLockOfItsVersion(t *testing.T) {
	var out bytes.Buffer
	store := flowrt.NewMemory()
	clock := handClock(1_000_000)
	before := chatKeptByAnotherQoqi(t, store, clock, &out)

	// The same program, compiled again by this qoqi
	rt := noticeRuntime(t, chatV1, store, clock, &out)
	rt.Shapes = lockOfChatV1(t)
	moves := rt.MoveAll(false)
	if len(moves) != 1 || !moves[0].Moved || moves[0].From != older {
		t.Fatalf("expected c1 moved from the older version, got %+v", moves)
	}
	settle(t, rt)
	inst, _, _ := store.Get("c1")
	if inst.Status != flowrt.Waiting || inst.Version != rt.Program.Fingerprint() || inst.WakeAt != before.WakeAt {
		t.Fatalf("expected it waiting in the newest version until %d, got %s %s %d %q", before.WakeAt, inst.Status, inst.Version, inst.WakeAt, inst.Stopped)
	}

	// It goes on: the hour passes, and it answers the next message
	clock.Add(60 * 60 * 1000)
	settle(t, rt)
	if _, err := rt.Send("c1", "messages", "m2", []byte(`"again"`)); err != nil {
		t.Fatal(err)
	}
	settle(t, rt)
	if got := worldLines(out.String()); strings.Join(got, "|") != "WORLD answer hello|WORLD answer again" {
		t.Errorf("expected each message answered once, got %v", got)
	}
}

func TestAnInstanceOnABytecodeThisQoqiCannotReadThatCannotMoveIsSetAside(t *testing.T) {
	for _, c := range []struct {
		name   string
		newest string
		lock   bool
		why    string
	}{
		// The newest version answers otherwise than the instance did
		{"played again otherwise", chatLoud, true, flowrt.ErrAskedOtherwise},
		// Nothing says what the stages of its version were
		{"no lock", chatV1, false, "no deploy kept in the store says what the stages of its version were"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			store := flowrt.NewMemory()
			clock := handClock(1_000_000)
			before := chatKeptByAnotherQoqi(t, store, clock, &out)

			rt := noticeRuntime(t, c.newest, store, clock, &out)
			if c.lock {
				rt.Shapes = lockOfChatV1(t)
			}
			moves := rt.MoveAll(false)
			if len(moves) != 1 || moves[0].Moved || !strings.Contains(moves[0].Why, c.why) {
				t.Fatalf("expected c1 to stay, saying %q, got %+v", c.why, moves)
			}

			// Set aside: when the hour has passed it is not run, nor
			// stopped, and why is said
			clock.Add(60 * 60 * 1000)
			settle(t, rt)
			inst, _, _ := store.Get("c1")
			if inst.Status != flowrt.Waiting || inst.Version != older || inst.Pass != before.Pass {
				t.Fatalf("expected it as it was, got %s %s pass %d %q", inst.Status, inst.Version, inst.Pass, inst.Stopped)
			}
			for _, said := range []string{"version 01234567 was deployed as qoqi.ir/999, which this qoqi does not read", "it did not move to the newest version", c.why} {
				if !strings.Contains(rt.Aside("c1"), said) {
					t.Errorf("expected why it is aside to say %q, got %q", said, rt.Aside("c1"))
				}
			}
			if got := worldLines(out.String()); strings.Join(got, "|") != "WORLD answer hello" {
				t.Errorf("expected nothing more done, got %v", got)
			}

			// A version that does as it did takes it up
			again := noticeRuntime(t, chatV1, store, clock, &out)
			again.Shapes = lockOfChatV1(t)
			if moves := again.MoveAll(false); len(moves) != 1 || !moves[0].Moved || again.Aside("c1") != "" {
				t.Fatalf("expected c1 moved, and aside no more, got %+v %q", moves, again.Aside("c1"))
			}
			settle(t, again)
			if inst, _, _ := store.Get("c1"); inst.Status != flowrt.Waiting || inst.Version != again.Program.Fingerprint() {
				t.Fatalf("expected it waiting in the version that took it up, got %s %s %q", inst.Status, inst.Version, inst.Stopped)
			}
		})
	}
}
