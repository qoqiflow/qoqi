package flowd_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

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

// What steps measure is in the console, by day and by attributes, and
// sent to OpenTelemetry as OTLP.
func TestMeasuresInTheConsoleAndToOpenTelemetry(t *testing.T) {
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

	// To a collector: what was noted since the last send, once
	var mu sync.Mutex
	var sent []map[string]any
	var headers []string
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var request map[string]any
		json.Unmarshal(data, &request)
		mu.Lock()
		sent = append(sent, request)
		headers = append(headers, r.URL.Path+" "+r.Header.Get("Api-Key")+" "+r.Header.Get("Content-Type"))
		mu.Unlock()
	}))
	defer collector.Close()
	env := map[string]string{
		"OTEL_EXPORTER_OTLP_ENDPOINT": collector.URL + "/",
		"OTEL_EXPORTER_OTLP_HEADERS":  "api-key=k1",
		"OTEL_SERVICE_NAME":           "shop",
	}
	d.Export = flowd.ExportFromEnv(func(name string) string { return env[name] })
	if d.Export == nil || d.Export.Endpoint != collector.URL+"/v1/metrics" || d.Export.Interval != time.Minute {
		t.Fatalf("the export of the environment: %+v", d.Export)
	}
	d.Export.Since(time.Now().Add(-time.Hour))
	ctx := context.Background()
	if err := d.ExportNow(ctx, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := d.ExportNow(ctx, time.Now().Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || headers[0] != "/v1/metrics k1 application/json" {
		t.Fatalf("expected one send, of OTLP JSON, with its header, got %d: %v", len(sent), headers)
	}
	text, _ := json.Marshal(sent[0])
	for _, want := range []string{
		`"key":"service.name","value":{"stringValue":"shop"}`,
		`"name":"shop.revenue"`, `"unit":"USD"`, `"aggregationTemporality":1`, `"isMonotonic":true`,
		`"asDouble":40`, `"key":"region","value":{"stringValue":"us"}`,
		`"name":"shop.charges"`, `"asDouble":4`,
	} {
		if !strings.Contains(string(text), want) {
			t.Errorf("expected %s in\n%s", want, text)
		}
	}
	var page struct{ Exported string }
	_, said := call(t, d, server, "GET", "/api/measures", "")
	json.Unmarshal([]byte(said), &page)
	if page.Exported != collector.URL+"/v1/metrics" {
		t.Errorf("the console says where the measures go: %s", said)
	}
}
