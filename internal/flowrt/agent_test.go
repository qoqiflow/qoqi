package flowrt_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// An agent waiting for a reviewer is kept at its stage with its tools,
// which are named functions: data. A new version deployed meanwhile
// takes it over, and the tool it then calls is the new version's.
func agentFlow(word string) string {
	return `
import std.agent;
import std.flow;
import std.flow.{Flow};
import std.llm;

struct Note { text: String; }

fn save(args: Note) -> String {
    println("WORLD ` + word + ` saved", args.text);
    return "` + word + `:" + args.text;
}

struct Ask {
    approvals: flow.Inbox<agent.Review> = flow.inbox<agent.Review>(1);
}

impl Flow<String> for Ask {
    fn run() -> String {
        let model = llm.script([
            agent.calls("save", Note { text: "hello" }, "save-1"),
            agent.answers("done"),
        ]);

        let a = agent.new(model)
            .tool(save, "Save a note", agent.approvedBy(self.approvals, 1.hours()))
            .trace(agent.Trace.Content);

        let outcome: agent.Outcome<String> = agent.answer(a, "Save hello");
        return outcome.answer.expect("an answer") + " " + outcome.turns[0].calls[0].output;
    }
}

fn main() {}
`
}

func TestAnAgentMovesToANewVersionWithItsTools(t *testing.T) {
	var out bytes.Buffer
	store := flowrt.NewMemory()
	v1 := compiled(t, agentFlow("v1"))
	rt := flowrt.New(v1, store, &out)
	if _, err := rt.Start("ask", "Ask", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RunDue(); err != nil {
		t.Fatal(err)
	}
	inst, _, _ := store.Get("ask")
	if inst.Status != flowrt.Waiting || inst.AtStage == nil || !strings.HasSuffix(inst.AtStage.Name, "turn") {
		t.Fatalf("expected it waiting for approval at its turn, got %s %q %+v", inst.Status, inst.Stopped, inst.AtStage)
	}

	v2 := compiled(t, agentFlow("v2"))
	rt = flowrt.New(v2, store, &out)
	if _, err := rt.Send("ask", "approvals", "review-1", []byte(`{"$type":"std.agent.Review","call":"save-1","approve":true,"note":"","by":"ana"}`)); err != nil {
		t.Fatal(err)
	}
	if err := rt.RunUntilIdle(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	inst, _, _ = store.Get("ask")
	if inst.Status != flowrt.Done || inst.Version != v2.Fingerprint() {
		t.Fatalf("expected done in the new version, got %s %s %q", inst.Status, inst.Version, inst.Stopped)
	}
	if string(inst.Result) != `"done v2:hello"` {
		t.Errorf("result %s", inst.Result)
	}
	if got := worldLines(out.String()); strings.Join(got, "|") != "WORLD v2 saved hello" {
		t.Errorf("the tool runs once, after the approval: %v", got)
	}
}
