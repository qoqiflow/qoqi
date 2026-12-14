package flowd_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/flowd"
)

const measured = `import std.flow;
import std.flow.{Flow};
import std.trace;

struct Paid { cents: Int; }

impl Flow<String> for Paid {
    fn run() -> String {
        charge(self.cents, "eu");
        charge(self.cents * 2, "us");
        return "paid";
    }
}

step fn charge(cents: Int, region: String) {
    trace.withAttributes({"region": region}, fn() {
        trace.measure("shop.revenue", cents.toFloat() / 100.0, "USD", region);
    });
    trace.measure("shop.charges", 1.0, "", region);
}

fn main() {}
`

// Another program, that notes a measure of the same name: its own
const tilled = `import std.flow;
import std.flow.{Flow, Per};
import std.trace;

struct Rung { times: Int; }

impl Flow<Float> for Rung {
    fn run() -> Float {
        return ring(self.times);
    }
}

step fn ring(times: Int) -> Float {
    trace.measure("shop.charges", times.toFloat());
    return trace.total("shop.charges", Per.Day.length());
}

fn main() {}
`

// What steps trace with trace.measure is in the console, by program, by
// day and by attributes; trace.total adds up those of its own program.
func TestMeasuresInTheConsole(t *testing.T) {
	d, server := kept(t)
	body, _ := json.Marshal(map[string]string{"text": measured})
	if status, said := call(t, d, server, "PUT", "/api/workspace/shop/files/shop.qi", string(body)); status != 200 {
		t.Fatalf("save: %d %s", status, said)
	}
	if status, said := call(t, d, server, "POST", "/api/workspace/shop/deploy", ""); status != 200 {
		t.Fatalf("deploy: %d %s", status, said)
	}
	for _, id := range []string{"p:1", "p:2"} {
		if status, said := call(t, d, server, "POST", "/api/instances", `{"flow": "Paid", "id": "`+id+`", "fields": {"cents": 1000}}`); status >= 300 {
			t.Fatalf("start: %d %s", status, said)
		}
	}

	var got flowd.Measures
	eventually(t, "the measures of both instances", func() bool {
		_, said := call(t, d, server, "GET", "/api/measures?days=3", "")
		got = flowd.Measures{}
		json.Unmarshal([]byte(said), &got)
		return len(got.Measures) == 2 && got.Measures[1].Count == 4
	})
	charges, revenue := got.Measures[0], got.Measures[1]
	if charges.Name != "shop.charges" || charges.Total != 4 || charges.Unit != "" {
		t.Errorf("shop.charges: %+v", charges)
	}
	if revenue.Name != "shop.revenue" || revenue.Unit != "USD" || revenue.Total != 60 || len(revenue.Days) != 3 || revenue.Days[2].Amount != 60 {
		t.Errorf("shop.revenue: %+v", revenue)
	}
	if len(revenue.By) != 2 || revenue.By[0].Attributes["region"] != "us" || revenue.By[0].Total != 40 || revenue.By[1].Total != 20 {
		t.Errorf("shop.revenue by region: %+v", revenue.By)
	}

	// A program of its own counts its own
	body, _ = json.Marshal(map[string]string{"text": tilled})
	if status, said := call(t, d, server, "PUT", "/api/workspace/till/files/till.qi", string(body)); status != 200 {
		t.Fatalf("save: %d %s", status, said)
	}
	if status, said := call(t, d, server, "POST", "/api/workspace/till/deploy", ""); status != 200 {
		t.Fatalf("deploy: %d %s", status, said)
	}
	if status, said := call(t, d, server, "POST", "/api/instances", `{"flow": "Rung", "id": "r", "fields": {"times": 10}}`); status >= 300 {
		t.Fatalf("start: %d %s", status, said)
	}
	if _, result := call(t, d, server, "GET", "/api/instances/r/result?wait=10s", ""); !strings.Contains(result, "10") || strings.Contains(result, "14") {
		t.Errorf("expected trace.total to add up the measures of till alone, 10: %s", result)
	}
	_, said := call(t, d, server, "GET", "/api/measures?days=3", "")
	got = flowd.Measures{}
	json.Unmarshal([]byte(said), &got)
	if strings.Join(got.Programs, ",") != "shop,till" || got.Measures[0].Total != 14 {
		t.Errorf("expected the measures of both programs, together: %s", said)
	}
	for program, want := range map[string]float64{"shop": 4, "till": 10} {
		_, said := call(t, d, server, "GET", "/api/measures?days=3&program="+program, "")
		got = flowd.Measures{}
		json.Unmarshal([]byte(said), &got)
		if got.Program != program || len(got.Measures) == 0 || got.Measures[0].Name != "shop.charges" || got.Measures[0].Total != want {
			t.Errorf("expected shop.charges of %s alone, %v: %s", program, want, said)
		}
	}
}
