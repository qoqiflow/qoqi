package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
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
	// Output precedes the durable step receipt. Only a committed result
	// guarantees that the provider will not be called again on recovery.
	for {
		out, code := flowCommand(t, dir, "show", "v", "--json")
		var detail struct {
			Kept   []json.RawMessage
			Status string
		}
		if code == 0 && json.Unmarshal([]byte(out), &detail) == nil && len(detail.Kept) > 0 && detail.Status == "waiting" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no committed render before restart: %s", out)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := daemon.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	daemon.Wait()

	second := &lockedWriter{}
	again := serveIn(t, dir, second)
	defer func() {
		terminate(again)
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

// The provider commits before it replies. Losing that reply must retry
// with exactly the same key, so a provider can return its existing result.
func TestProviderDeduplicatesAfterLostReceipt(t *testing.T) {
	dir := t.TempDir()
	requests := make(chan string, 4)
	var mu sync.Mutex
	applied := map[string]bool{}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		key := string(body)
		mu.Lock()
		first := !applied[key]
		applied[key] = true
		mu.Unlock()
		select {
		case requests <- key:
		case <-r.Context().Done():
			return
		}
		if first {
			<-r.Context().Done()
			return
		}
		io.WriteString(w, "recorded")
	}))
	defer provider.Close()
	source := `import std.http;
 import std.flow;
 import std.flow.{Flow};
 struct Order { provider: String; }
 impl Flow<String> for Order {
    fn run() -> String { return submit(self.provider); }
 }
 step fn submit(provider: String) -> String {
    let receipt = http.post(provider, flow.key(), "text/plain").expect("receipt");
    return receipt.body;
 }
 fn main() {}`
	if err := os.WriteFile(filepath.Join(dir, "order.qi"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	log := &lockedWriter{}
	cmd := serveIn(t, dir, log)
	defer func() {
		if cmd.ProcessState == nil {
			terminate(cmd)
			cmd.Wait()
		}
	}()
	deployIn(t, dir, "order.qi", log)
	if out, code := flowCommand(t, dir, "start", "Order", "o", `{"provider":"`+provider.URL+`"}`); code != 0 {
		t.Fatal(out)
	}
	receive := func() string {
		select {
		case key := <-requests:
			return key
		case <-time.After(15 * time.Second):
			t.Fatalf("provider timeout: %s", log.String())
			return ""
		}
	}
	key := receive()
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	cmd = serveIn(t, dir, log)
	if next := receive(); next != key || key == "" {
		t.Fatalf("retry keys %q and %q", key, next)
	}
	if out, code := flowCommand(t, dir, "result", "o", "--wait", "10s"); code != 0 || strings.TrimSpace(out) != `"recorded"` {
		t.Fatal(out)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(applied) != 1 {
		t.Fatalf("%d effects", len(applied))
	}
}
