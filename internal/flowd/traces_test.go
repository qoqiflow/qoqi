package flowd

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestProgramTraceIngress(t *testing.T) {
	t.Setenv("QOQI_TRACE", "1")
	d := openExplorer(t, filepath.Join(t.TempDir(), "console.db"))
	d.hub.recording = true
	feed := d.hub.subscribe()
	defer d.hub.unsubscribe(feed)
	const session = "00112233-4455-6677-8899-aabbccddeeff"
	const cost = `{"kind":"measure","name":"session.cost","data":{"value":0.0042,"unit":"USD"}}`
	post := func(id, token, body string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/traces/"+id, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		d.Handler().ServeHTTP(rr, req)
		if rr.Code != want {
			t.Fatalf("wanted %d, got %d %s", want, rr.Code, rr.Body.String())
		}
	}
	post(session, "wrong", cost, 401)
	d.Keep.disableTrace = true
	post(session, d.Token, cost, 403)
	d.Keep.disableTrace = false
	post("invalid", d.Token, cost, 400)
	post(session, d.Token, strings.Repeat("a", 16385), 413)
	for _, body := range []string{
		cost + cost,
		`{"kind":"step","name":"run"}`,
		`{"kind":"event","name":"ok","flow":{"id":"order"}}`,
		`{"kind":"event","name":"ok","step":{"key":"order"}}`,
		`{"kind":"measure","name":"cost","data":{"value":"text"}}`,
		`{"kind":"span","name":"call","durationMs":-1}`,
	} {
		post(session, d.Token, body, 400)
	}
	if len(feed) != 0 {
		t.Fatal("rejected traces reached subscribers")
	}
	post(session, d.Token, cost, 204)
	select {
	case e := <-feed:
		if e.Session != session || e.Kind != "trace" || e.ID != "" || e.Text != cost {
			t.Fatalf("wrong live record: %+v", e)
		}
	default:
		t.Fatal("missing live trace")
	}
	d.flushJournal()
	var history page[historyRow]
	getExplorer(t, d, "/api/history?source=program&session="+session, 200, &history)
	if history.Total != 1 || len(history.Items) != 1 || history.Items[0].Session != session || history.Items[0].ID != "" || history.Items[0].Birth != "" {
		t.Fatalf("wrong history: %+v", history)
	}
	getExplorer(t, d, "/api/history?source=flow", 200, &history)
	if history.Total != 0 {
		t.Fatalf("program appeared in flow history: %+v", history)
	}
	getExplorer(t, d, "/api/history?source=bad", 400, nil)
	getExplorer(t, d, "/api/history?session=bad", 400, nil)
	var stats Stats
	getExplorer(t, d, "/api/stats?days=2", 200, &stats)
	if len(stats.Flows) != 0 || len(stats.Steps) != 0 || len(stats.Measures) != 1 || stats.Measures[0].Total != 0.0042 {
		t.Fatalf("wrong stats: %+v", stats)
	}
	getExplorer(t, d, "/api/stats?days=2&flow=Order", 200, &stats)
	if len(stats.Measures) != 0 {
		t.Fatal("program appeared in a flow's measurements")
	}
}
