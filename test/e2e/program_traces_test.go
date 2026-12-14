package e2e

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProgramTraces(t *testing.T) {
	dir := t.TempDir()
	var log lockedWriter
	process := serveIn(t, dir, &log, "QOQI_TRACE=1")
	defer func() { terminate(process); process.Wait() }()
	const code = `
import std.trace;
import std.task;
struct Usage { tokens: Int; }
fn main() {
    let value = trace.withConsole(fn() -> Int {
        trace.withSpan("analysis", fn(s: trace.Span) {
            s.set("model","demo");
            let child = task.run(fn() { trace.emit(Usage { tokens: 12 }); });
            (wait child).expect("child");
            trace.measure("session.cost",0.0042,"USD");
        });
        return 42;
    });
    println(value);
    trace.emit("outside");
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.qi"), []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "daemon.json"))
	var addr struct{ URL, Token string }
	if err != nil || json.Unmarshal(data, &addr) != nil {
		t.Fatal("missing daemon address")
	}
	run := func(extra ...string) string {
		t.Helper()
		cmd := exec.Command(qoqi, "run", "main.qi")
		cmd.Dir = dir
		cmd.Env = flowEnv(dir, append([]string{"QOQI_TRACE=1"}, extra...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if strings.Contains(stderr.String(), addr.Token) {
			t.Fatal("daemon token in diagnostics")
		}
		if err != nil || string(out) != "42\n" {
			t.Fatalf("%v, %q, %s", err, out, stderr.String())
		}
		return stderr.String()
	}
	for _, errOut := range []string{
		run(),
		run("QOQI_PATH="+t.TempDir(), "QOQI_URL="+addr.URL+"/", "QOQI_TOKEN="+addr.Token),
	} {
		if strings.Count(errOut, "\n") != 1 || !strings.Contains(errOut, `"data":"outside"`) {
			t.Fatalf("scope leaked: %s", errOut)
		}
	}
	for _, errOut := range []string{
		run("QOQI_URL="+addr.URL, "QOQI_TOKEN=wrong"),
		run("QOQI_URL="+addr.URL, "QOQI_TOKEN="),
		run("QOQI_PATH=" + t.TempDir()),
		run("QOQI_TRACE=0"),
	} {
		if !strings.Contains(errOut, `"name":"session.cost"`) {
			t.Fatalf("expected local trace: %s", errOut)
		}
	}
	req, _ := http.NewRequest("GET", addr.URL+"/api/history?source=program", nil)
	req.Header.Set("Authorization", "Bearer "+addr.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var history struct {
		Items []struct{ Session, Label string }
	}
	if err := json.NewDecoder(res.Body).Decode(&history); err != nil || len(history.Items) != 6 {
		t.Fatalf("expected two sets of three records: %v, %d", err, len(history.Items))
	}
	sessions := map[string]string{}
	for _, row := range history.Items {
		var r struct {
			SpanID  string
			Program struct{ Name string }
		}
		if json.Unmarshal([]byte(row.Label), &r) != nil || r.Program.Name != "main" || row.Session == "" || r.SpanID == "" {
			t.Fatal("missing execution metadata")
		}
		if id := sessions[row.Session]; id != "" && id != r.SpanID {
			t.Fatal("span changed in child task")
		}
		sessions[row.Session] = r.SpanID
	}
	if len(sessions) != 2 {
		t.Fatal("independent scopes shared a session")
	}
}
