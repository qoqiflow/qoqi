package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

const videoProgram = `import std.flow;
import std.flow.{Flow, Inbox};

struct Rendered { job: String; video: String; }

struct Video {
    prompt: String;
    rendered: Inbox<Rendered> = flow.inbox<Rendered>(1);
}

impl Flow<String> for Video {
    fn run() -> String {
        let job = render(self.prompt, self.rendered.url(1));
        let done = wait self.rendered.receive();
        return "${job}: ${done.video}";
    }
}

step fn render(prompt: String, callback: String) -> String {
    println("WORLD render", prompt, callback);
    return "job-1";
}

fn main() {}
`

// A flow gives a provider the address of its inbox, under the daemon's
// address from outside; the daemon is killed before the provider calls
// back, and another started on the same home takes the call, without
// the token, and the instance ends with it.
func TestAProviderCallsBackAfterARestart(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "video.qi"), []byte(videoProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	first := &lockedWriter{}
	daemon := serveIn(t, dir, first, "QOQI_PUBLIC_URL=https://flows.example.com")
	deployIn(t, dir, "video.qi", first)
	if out, code := flowCommand(t, dir, "start", "Video", "v", `{"prompt": "a cat"}`); code != 0 {
		t.Fatalf("start: %d %s", code, out)
	}

	address := regexp.MustCompile(`WORLD render a cat https://flows\.example\.com(/hooks/[A-Za-z0-9_-]{43})`)
	deadline := time.Now().Add(10 * time.Second)
	for address.FindStringSubmatch(first.String()) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	found := address.FindStringSubmatch(first.String())
	if found == nil {
		t.Fatalf("expected the step given an address under the public URL:\n%s", first.String())
	}
	if err := daemon.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	daemon.Wait()

	second := &lockedWriter{}
	again := serveIn(t, dir, second)
	defer func() {
		again.Process.Signal(syscall.SIGTERM)
		again.Wait()
	}()
	data, err := os.ReadFile(filepath.Join(dir, "daemon.json"))
	if err != nil {
		t.Fatal(err)
	}
	var where struct {
		URL string `json:"url"`
	}
	json.Unmarshal(data, &where)
	resp, err := http.Post(where.URL+found[1], "application/json", strings.NewReader(`{"job": "job-1", "video": "cat.mp4"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("the call: expected 202, got %d\n%s", resp.StatusCode, second.String())
	}
	out, code := flowCommand(t, dir, "result", "v", "--wait", "20s")
	if code != 0 || strings.TrimSpace(out) != `"job-1: cat.mp4"` {
		t.Fatalf("result: %d %s\nfirst daemon:\n%s\nsecond daemon:\n%s", code, out, first.String(), second.String())
	}
	if strings.Count(first.String()+second.String(), "WORLD render") != 1 {
		t.Errorf("the render once:\nfirst:\n%s\nsecond:\n%s", first.String(), second.String())
	}
}
