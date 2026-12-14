package flowd_test

import (
	"encoding/json"
	"testing"

	"github.com/qoqiflow/qoqi/internal/flowd"
)

const measured = `import std.flow;
import std.flow.{Flow};

struct Paid { cents: Int; }

impl Flow<String> for Paid {
    fn run() -> String {
        charge(self.cents, "eu");
        charge(self.cents * 2, "us");
        return "paid";
    }
}

step fn charge(cents: Int, region: String) {
    flow.measure("shop.revenue", cents.toFloat() / 100.0, "USD", {"region": region});
    flow.measure("shop.charges", 1.0);
}

fn main() {}
`

// What steps measure is in the console, by day and by attributes.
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
}
