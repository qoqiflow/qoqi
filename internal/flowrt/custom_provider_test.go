package flowrt_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// A model of a provider of the program's own is data, as the others: an
// agent waiting for a reviewer with it is taken up by a new version.
func customProviderFlow(word string) string {
	return `
import std.agent;
import std.flow;
import std.flow.{Flow};
import std.llm;
import std.llm.{Provider, Reply, Request};

struct Note { text: String; }

fn save(args: Note) -> String {
    return "` + word + `:" + args.text;
}

// Asks for the tool, then answers: by what the conversation holds.
struct Desk { answer: String; }

impl Provider for Desk {
    fn name() -> String {
        return "desk";
    }

    fn complete(request: Request) -> Result<Reply, llm.Error> {
        if request.messages.len() == 1 {
            return Ok(agent.calls("save", Note { text: "hello" }, "save-1"));
        }

        return Ok(llm.answer(self.answer));
    }
}

struct Ask {
    approvals: flow.Inbox<agent.Review> = flow.inbox<agent.Review>(1);
}

impl Flow<String> for Ask {
    fn run() -> String {
        let a = agent.new(llm.Model.Custom(Desk { answer: "done" }, "desk-1"))
            .tool(save, "Save a note", agent.approvedBy(self.approvals, 1.hours()))
            .trace(agent.Trace.Content);

        let outcome: agent.Outcome<String> = agent.answer(a, "Save hello");
        return outcome.answer.expect("an answer") + " " + outcome.turns[0].calls[0].output + " " + outcome.turns[1].model;
    }
}

fn main() {}
`
}

func TestAnAgentOfACustomProviderMovesToANewVersion(t *testing.T) {
	var out bytes.Buffer
	store := flowrt.NewMemory()
	rt := flowrt.New(compiled(t, customProviderFlow("v1")), store, &out)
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

	rt = flowrt.New(compiled(t, customProviderFlow("v2")), store, &out)
	if _, err := rt.Send("ask", "approvals", "review-1", []byte(`{"$type":"std.agent.Review","call":"save-1","approve":true,"note":"","by":"ana"}`)); err != nil {
		t.Fatal(err)
	}
	if err := rt.RunUntilIdle(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	inst, _, _ = store.Get("ask")
	if inst.Status != flowrt.Done || string(inst.Result) != `"done v2:hello desk-1"` {
		t.Fatalf("expected done in the new version, got %s %s %q", inst.Status, inst.Result, inst.Stopped)
	}
}
