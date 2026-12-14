package stdlib_test

import "testing"

func TestTraceScopes(t *testing.T) {
	expect(t, `
import std.trace;
import std.json.{Json};
struct Usage { tokens: Int; priv secret: String = "hidden"; }
`, `
    let records: [Json] = [];
    let value = trace.withSink(fn(r: Json) { records.push(r); }, fn() -> Int {
        return trace.withSpan("outer", fn(s: trace.Span) -> Int {
            s.set("model", "local");
            trace.withSpan("inner", fn(child: trace.Span) {
                child.set("index", 1);
                trace.emit(Usage { tokens: 12 });
            });
            trace.emit("done");
            return 7;
        });
    });
    println(value, records.len(), trace.current() == null);
    for r in records {
        println(r.get("kind")?.text(), r.get("name")?.text(), r.get("data")?.stringify());
    }
    println(records[0].get("spanId")?.text() == records[1].get("spanId")?.text(),
        records[1].get("parentSpanId")?.text() == records[3].get("spanId")?.text(),
        records[2].get("spanId")?.text() == records[3].get("spanId")?.text(),
        records[3].get("spanId") != null);
`, "7 4 true", `event Usage {"tokens":12}`, `span inner {"index":1}`, `event String "done"`, `span outer {"model":"local"}`, "true true true true")
}

func TestTraceDeferredClose(t *testing.T) {
	expect(t, `
import std.trace;
import std.result;
import std.json.{Json};
`, `
    trace.withSink(fn(r: Json) {
        println(r.get("name")?.text(), r.get("data")?.stringify(), r.get("durationMs") != null);
    }, fn() {
        let failure = result.guard(fn() {
            trace.withSpan("outer", fn(s: trace.Span) {
                s.set("x", 1);
                let manual = trace.span("inner");
                defer manual.end();
                manual.end();
                panic("oops");
            });
        });
        println(failure?.message, trace.current() == null);
    });
`, "inner {} true", `outer {"x":1} true`, "oops true")
}

func TestMeasureOutsideFlow(t *testing.T) {
	expect(t, `
import std.trace;
import std.json.{Json};
`, `
    let records: [Json] = [];
    trace.withSink(fn(r: Json) { records.push(r); }, fn() {
        trace.withSpan("session", fn(s: trace.Span) {
            s.set("provider", "demo");
            trace.measure("session.cost", 0.0042, "USD");
            trace.measure("requests", 1, "calls", "first");
        });
    });
    for r in records {
        println(r.get("kind")?.text(), r.get("name")?.text(), r.get("data")?.stringify(),
            r.get("spanId")?.text() == records[2].get("spanId")?.text(), r.get("flow") == null);
    }
`, `measure session.cost {"value":0.0042,"unit":"USD","key":""} true true`,
		`measure requests {"value":1,"unit":"calls","key":"first"} true true`,
		`span session {"provider":"demo"} true true`)
}

// The attributes of a measure come from the context: an inner call adds
// its own to those of the outer one, and wins on a name they share.
// Outside a flow, nothing was traced to add up.
func TestMeasureAttributesFromTheContext(t *testing.T) {
	expect(t, `
import std.trace;
import std.json.{Json};
`, `
    let records: [Json] = [];
    trace.withSink(fn(r: Json) { records.push(r); }, fn() {
        trace.withAttributes({"model": "a", "region": "eu"}, fn() {
            trace.withAttributes({"model": "b"}, fn() {
                trace.measure("llm.tokens", 10.0, "{token}");
            });
            trace.measure("llm.tokens", 5.0, "{token}", "second");
        });
        trace.measure("bare", 1.0);
    });
    for r in records {
        println(r.get("data")?.get("attributes")?.stringify() ?? "none");
    }
    println(trace.total("llm.tokens", 1.days()));
`, `{"model":"b","region":"eu"}`, `{"model":"a","region":"eu"}`, "none", "0")
}
