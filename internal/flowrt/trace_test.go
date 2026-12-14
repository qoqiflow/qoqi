package flowrt_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

func TestTraceAcrossWaitAndRetry(t *testing.T) {
	chunk := compiled(t, `
import std.flow;
import std.flow.{Flow};
import std.time;
import std.trace;

struct Usage { tokens: Int; }
struct Analysis {}

impl Flow<Int> for Analysis {
    fn run() -> Int {
        stage review;
        let result = trace.withSpan("analysis", fn(s: trace.Span) -> Int {
            s.set("model", "local");
            wait time.after(5.milliseconds());
            trace.emit(Usage { tokens: 12 });
            return 12;
        });
        return charge(result);
    }
}

step fn charge(tokens: Int) -> Int {
    trace.emit(Usage { tokens: tokens });
    if flow.attempt() == 1 {
        flow.retry("busy", 5.milliseconds());
    }
    return tokens;
}
fn main() {}
`)
	var out bytes.Buffer
	rt := flowrt.New(chunk, flowrt.NewMemory(), &out)
	type entry struct {
		Kind, Name, SpanID string
		Flow               struct{ ID, Stage string }
		Caller             struct {
			Function string
			Line     int
		}
		Step *struct {
			Name, Key string
			Attempt   int
		}
		DurationMs *int
	}
	var records []entry
	rt.Trace = func(inst *flowrt.Instance, kind, label, key string) {
		if kind != "trace" {
			return
		}
		var e entry
		if err := json.Unmarshal([]byte(label), &e); err != nil {
			t.Fatal(err)
		}
		if e.Flow.ID != inst.ID || e.Flow.Stage != "review" || e.Caller.Line == 0 ||
			(e.Step == nil && key != "") || (e.Step != nil && (key == "" || e.Step.Key != key)) {
			t.Errorf("unexpected trace for %q: %s", key, label)
		}
		records = append(records, e)
	}
	if _, err := rt.Start("analysis:1", "Analysis", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := rt.RunUntilIdle(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 || len(records) != 4 {
		t.Fatalf("output %q, traces %+v", out.String(), records)
	}
	event, span := records[0], records[1]
	if event.Name != "Usage" || event.Step != nil || event.SpanID == "" || event.SpanID != span.SpanID ||
		span.Kind != "span" || span.Name != "analysis" || span.DurationMs == nil || *span.DurationMs < 0 {
		t.Fatalf("unexpected scope: %+v %+v", event, span)
	}
	for i, e := range records[2:] {
		if e.SpanID != "" || e.Step == nil || e.Step.Name != "charge" || e.Step.Attempt != i+1 || e.Caller.Function != "charge" {
			t.Fatalf("unexpected attempt: %+v %+v", e, e.Step)
		}
	}
}
