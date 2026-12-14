package flowrt_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// A value of a generic struct kept at a stage keeps its type arguments:
// a new version that takes the instance up from there still knows its T.
func genericAtStage(word string) string {
	return `
import std.flow;
import std.flow.{Flow};
import std.reflect;

struct Box<T> {
    items: [String];
}

impl<T> Box<T> {
    fn add(item: String) {
        self.items.push(item);
    }

    fn kind() -> String {
        return reflect.typeOf<T>().code();
    }
}

fn collect<T>(inbox: flow.Inbox<String>) -> String {
    let box: Box<T> = Box { items: [] };

    while box.items.len() < 2 {
        stage wait;
        box.add(wait inbox.receive());
    }

    return "` + word + ` ${box.items} ${box.kind()}";
}

struct Keep {
    given: flow.Inbox<String> = flow.inbox<String>(1);
}

impl Flow<String> for Keep {
    fn run() -> String {
        return collect<Int>(self.given);
    }
}

fn main() {}
`
}

func TestAGenericValueKeepsItsTypeInANewVersion(t *testing.T) {
	var out bytes.Buffer
	store := flowrt.NewMemory()
	rt := flowrt.New(compiled(t, genericAtStage("v1")), store, &out)
	if _, err := rt.Start("keep", "Keep", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Send("keep", "given", "m1", []byte(`"a"`)); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RunDue(); err != nil {
		t.Fatal(err)
	}
	if inst, _, _ := store.Get("keep"); inst.Status != flowrt.Waiting {
		t.Fatalf("expected it waiting for a second message, got %s %q", inst.Status, inst.Stopped)
	}

	rt = flowrt.New(compiled(t, genericAtStage("v2")), store, &out)
	if _, err := rt.Send("keep", "given", "m2", []byte(`"b"`)); err != nil {
		t.Fatal(err)
	}
	if err := rt.RunUntilIdle(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	inst, _, _ := store.Get("keep")
	if inst.Status != flowrt.Done || string(inst.Result) != `"v2 [\"a\", \"b\"] Int"` {
		t.Fatalf("expected done in the new version, its T kept: %s %s %q", inst.Status, inst.Result, inst.Stopped)
	}
}
