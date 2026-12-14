package flowd

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestAgentSessions(t *testing.T) {
	d := openExplorer(t, filepath.Join(t.TempDir(), "agent.db"))
	turn := func(id, birth, s string, n int, state string) observation {
		text := fmt.Sprintf(`{"kind":"event","name":"std.agent.Activity","data":{"sessionId":"%s","index":%d,"status":"%s","turn":{"model":"Demo","calls":[{"name":"lookup","input":"private"}]},"prompt":"private","costMicros":42}}`, s, n, state)
		return observation{Event: Event{Kind: "trace", At: stamp(), ID: id, Text: text}, birth: birth}
	}
	first := turn("run", "one", "x", 1, "running")
	last := turn("run", "one", "x", 2, "done")
	if err := d.Keep.recordBatch([]observation{first, last, first, turn("run", "one", "y", 1, "Deadline"), turn("", "program:test", "x", 1, "done")}); err != nil {
		t.Fatal(err)
	}
	var all, more, back, done, detail, second page[agentRow]
	getExplorer(t, d, "/api/agents?limit=2", 200, &all)
	if all.Total != 3 || len(all.Items) != 2 || all.Next == "" || all.Items[0].ID != "" || all.Items[0].Prompt != "" || len(all.Items[0].Turn.Calls) > 0 {
		t.Fatalf("sessions: %+v", all)
	}
	getExplorer(t, d, "/api/agents?limit=2&cursor="+all.Next, 200, &more)
	if len(more.Items) != 1 || more.Previous == "" {
		t.Fatal(more)
	}
	getExplorer(t, d, "/api/agents?limit=2&cursor="+more.Previous, 200, &back)
	if back.Items[0].Key != all.Items[0].Key {
		t.Fatal(back)
	}
	getExplorer(t, d, "/api/agents?source=flow&q=demo&status=done", 200, &done)
	if done.Total != 1 || done.Items[0].Index != 2 || *done.Items[0].Cost != 42 {
		t.Fatal(done)
	}
	path := "/api/agents?limit=1&key=" + done.Items[0].Key
	getExplorer(t, d, path, 200, &detail)
	if detail.Total != 2 || detail.Items[0].Index != 1 || detail.Items[0].Prompt != "private" || detail.Items[0].Turn.Calls[0].Input != "private" {
		t.Fatal(detail)
	}
	getExplorer(t, d, path+"&cursor="+detail.Next, 200, &second)
	if second.Items[0].Index != 2 || second.Previous == "" {
		t.Fatal(second)
	}
	getExplorer(t, d, "/api/agents?status=bad", 400, nil)
	getExplorer(t, d, "/api/agents?source=bad", 400, nil)
	if err := d.Keep.pruneJournal(time.Now().Add(31 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := d.Keep.db.QueryRow("SELECT COUNT(*) FROM console_agent_turns").Scan(&count); err != nil || count != 0 {
		t.Fatal(err, count)
	}
}
