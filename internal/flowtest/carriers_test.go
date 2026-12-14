package flowtest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// An open step is carried out by what its call names: a carrier of the
// program, a field of the flow; a trial stands in for it by its name.
func TestATrialOfOpenSteps(t *testing.T) {
	out, err := run(t, `
import std.flow;
import std.flow.{Flow, Call, Carrier};
import std.json;
import std.json.{Json};

pub struct Echo { word: String; }

impl Carrier for Echo {
    fn carry(call: Call) -> Result<Json, String> {
        let name = json.textOf(call.args.get("name") ?? Json.Null) ?? "?";
        return Ok(json.text("${self.word} ${name}, from ${call.step}"));
    }
}

const hi = Echo { word: "hi" };

step fn greet(name: String) -> String;

struct Greeter { names: [String]; carrier: Echo; }

impl Flow<String> for Greeter {
    fn run() -> String {
        let first = greet(self.names[0]) by hi;
        let second = greet(self.names[1]) by self.carrier;
        return "${first} / ${second}";
    }
}

fn main() {
    let trial = flow.test(Greeter { names: ["ada", "bo"], carrier: Echo { word: "yo" } });
    trial.go();
    println(trial.status(), trial.result() ?? "", trial.calls("greet"));

    let replaced = flow.test(Greeter { names: ["ada", "bo"], carrier: Echo { word: "yo" } });
    replaced.replace("greet", fn(name: String) -> String { return "stood in for ${name}"; });
    replaced.go();
    println(replaced.status(), replaced.result() ?? "", replaced.calls("greet"));

    replaced.everyCrash(fn(t: flow.Trial<String>) { t.go(); });
    println("every crash");
}
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"done hi ada, from greet / yo bo, from greet 2",
		"done stood in for ada / stood in for bo 2",
		"every crash",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in:\n%s", want, out)
		}
	}
}

// A model of std.llm carries out an open step: told what the step is
// for and what it was given, it answers in the shape of what the step
// returns. Each call is measured; past its budget a model fails, and
// orElse asks the next.
func TestAModelCarriesOutAnOpenStep(t *testing.T) {
	var mu sync.Mutex
	var asked []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(raw, &body)
		mu.Lock()
		asked = append(asked, body)
		mu.Unlock()
		model := body["model"].(string)
		text, _ := json.Marshal(fmt.Sprintf(`{"title": "Hi from %s", "body": "%v tokens"}`, model, body["max_tokens"]))
		w.Header().Set("Content-Type", "application/json")
		// A million tokens read: four dollars on claude-opus-5-5
		fmt.Fprintf(w, `{"model": %q, "stop_reason": "end_turn", "content": [{"type": "text", "text": %s}],
			"usage": {"input_tokens": 1000000, "output_tokens": 0}}`, model, text)
	}))
	defer server.Close()
	t.Setenv("ANTHROPIC_BASE_URL", server.URL)
	t.Setenv("ANTHROPIC_API_KEY", "k")

	out, err := run(t, `
import std.flow;
import std.flow.{Flow, Per};
import std.llm;
import std.llm.{Model};
import std.money;

pub struct Person { firstName: String; unpaid: Int; }
pub struct Push { title: String; body: String; }

const haiku = Model.Anthropic("claude-haiku-5-5").short(800);
const capped = Model.Anthropic("claude-opus-5-5").budget(5.usd(), Per.Day).orElse(haiku);

@llm.Describe { text: "A push that brings this person back to the app" }
step fn personalize(person: Person) -> Push;

struct Coach { people: [Person]; }

impl Flow<[String]> for Coach {
    fn run() -> [String] {
        let titles: [String] = [];
        for person in self.people {
            let push = personalize(person) by capped;
            titles.push("${push.title}, ${push.body}");
        }
        return titles;
    }
}

fn main() {
    let ada = Person { firstName: "Ada", unpaid: 3 };
    let trial = flow.test(Coach { people: [ada, ada, ada] });
    trial.go();
    println(trial.status(), trial.stopped() ?? "");
    for line in trial.result() ?? [] {
        println(line);
    }
}
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"done",
		"Hi from claude-opus-5-5, 16000 tokens",
		"Hi from claude-haiku-5-5, 800 tokens",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in:\n%s", want, out)
		}
	}
	// Two calls cost eight dollars: the third is past five a day
	if n := strings.Count(out, "Hi from claude-opus-5-5"); n != 2 {
		t.Errorf("expected two pushes of claude-opus-5-5 before its budget was spent, got %d:\n%s", n, out)
	}

	mu.Lock()
	defer mu.Unlock()
	first := asked[0]
	prompt, _ := json.Marshal(first["messages"])
	for _, want := range []string{"A push that brings this person back to the app", `\"firstName\":\"Ada\"`} {
		if !strings.Contains(string(prompt), want) {
			t.Errorf("expected %s in what the model was told: %s", want, prompt)
		}
	}
	format, _ := json.Marshal(first["output_config"])
	if !strings.Contains(string(format), `"title":{"type":"string"}`) {
		t.Errorf("expected the shape of a Push to be asked for: %s", format)
	}
}

// A queue carries out an open step as it does a step declared by it: a
// trial has no application, and says so.
func TestAQueueCarriesOutAnOpenStep(t *testing.T) {
	out, err := runQueued(t, `
import std.flow;
import std.flow.{Flow};

const warehouse = flow.queue("warehouse");

step fn reserve(order: String) -> String;

struct Order { id: String; }

impl Flow<String> for Order {
    fn run() -> String {
        return reserve(self.id) by warehouse;
    }
}

fn main() {
    let alone = flow.test(Order { id: "o1" });
    alone.go();
    println(alone.status(), alone.stopped() ?? "");

    let replaced = flow.test(Order { id: "o1" });
    replaced.replace("reserve", fn(order: String) -> String { return "held ${order}"; });
    replaced.go();
    println(replaced.status(), replaced.result() ?? "");
}
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"stopped reserve is carried out by the queue warehouse, which nothing serves here: a trial replaces it, trial.replace(\"reserve\", ...)",
		"done held o1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in:\n%s", want, out)
		}
	}
}

// What the steps of a flow trace is added up by trace.total, each step
// once however many times it runs: what a budget is checked against.
func TestTracedMeasuresAddUp(t *testing.T) {
	out, err := run(t, `
import std.flow;
import std.flow.{Flow, Per};
import std.trace;

struct Count { times: Int; }

impl Flow<Float> for Count {
    fn run() -> Float {
        for i in 0..self.times {
            spend(i);
        }
        return seen();
    }
}

step fn spend(i: Int) {
    trace.withAttributes({"step": "spend"}, fn() {
        trace.measure("spent", 1.5, "USD", "${i}");
    });
}

step fn seen() -> Float {
    return trace.total("spent", Per.Day.length());
}

fn main() {
    let trial = flow.test(Count { times: 3 });
    trial.go();
    println(trial.result() ?? -1.0);
}
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "4.5") {
		t.Errorf("expected the three measures added up, 4.5:\n%s", out)
	}
}
