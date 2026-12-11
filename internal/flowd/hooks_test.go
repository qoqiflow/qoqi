package flowd_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowd"
	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// A video a provider renders and calls back about, its clip written as
// JSON with no types; and events taken as the requests they came as.
const hookedProgram = `
import std.flow;
import std.flow.{Flow, Inbox, Request};

struct Clip { url: String; seconds: Int; }
struct Rendered { job: String; clip: Clip; }

struct Video {
    prompt: String;
    rendered: Inbox<Rendered> = flow.inbox<Rendered>(1);
    published: Inbox<String> = flow.inbox<String>(1);
}

impl Flow<String> for Video {
    fn run() -> String {
        render(self.prompt, self.rendered.url(1));
        let done = wait self.rendered.receive();
        let at = wait self.published.receive();
        return "${done.job}: ${done.clip.url} (${done.clip.seconds}s) at ${at}";
    }
}

step fn render(prompt: String, callback: String) {
    println("render ${prompt} ${callback}");
}

struct Raw {
    events: Inbox<Request> = flow.inbox<Request>(1);
}

impl Flow<String> for Raw {
    fn run() -> String {
        let at = self.events.url();
        let request = wait self.events.receive();
        return "${request.header("X-Provider") ?? "?"} ${request.query.get("job") ?? "?"} ${request.body}";
    }
}

fn main() {}
`

const publicURL = "https://flows.example.com"

// hookedDaemon is a daemon on a file of SQLite, reached from outside at
// publicURL, that serves hookedProgram once deployed; stop stops it, as
// a process that ends.
func hookedDaemon(t *testing.T, path string) (d *flowd.Daemon, server *httptest.Server, stop func()) {
	t.Helper()
	store, err := flowrt.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if d, err = flowd.NewOf(nil); err != nil {
		t.Fatal(err)
	}
	d.Open = func(program string) (flowrt.Store, error) { return store.Program(program) }
	d.Deployments, d.Workers, d.Out = store, 2, io.Discard
	d.PublicURL, d.HookLimit = publicURL, 1024
	if err := d.Restore(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		d.Run(ctx, 5*time.Millisecond)
		close(done)
	}()
	server = httptest.NewServer(d.Handler("127.0.0.1"))
	var once sync.Once
	stop = func() {
		once.Do(func() {
			server.Close()
			cancel()
			<-done
			store.Close()
		})
	}
	t.Cleanup(stop)
	return d, server, stop
}

// addressOf is the address an inbox of an instance gave, as the API shows
// it, once it has.
func addressOf(t *testing.T, d *flowd.Daemon, server *httptest.Server, id, inbox string) string {
	t.Helper()
	var url string
	eventually(t, id+" to give the address of "+inbox, func() bool {
		_, said := call(t, d, server, "GET", "/api/instances/"+id, "")
		var detail flowd.Detail
		json.Unmarshal([]byte(said), &detail)
		url = detail.Hooks[inbox]
		return url != ""
	})
	if !strings.HasPrefix(url, publicURL+flowrt.HookPath) {
		t.Fatalf("expected an address under %s, got %q", publicURL, url)
	}
	return url
}

// knock calls an address as a provider would: without the daemon's
// token, by the name the daemon is reached by from outside.
func knock(t *testing.T, server *httptest.Server, method, url, body string, headers map[string]string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, server.URL+strings.TrimPrefix(url, publicURL), strings.NewReader(body))
	req.Host = "flows.example.com"
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

// A provider calls the address an inbox gave, without the daemon's token
// and by a name of its own: its body is the message, typed from the
// program. A call sent twice under one key is one, even once the
// instance has ended; one past the calls the address takes, to a token
// no inbox has, or to an instance that has ended, is refused, as are a
// body too large, one that is not the message, and another method. An
// Inbox<Request> takes the request as it came.
func TestACallToTheAddressOfAnInbox(t *testing.T) {
	d, server, _ := hookedDaemon(t, filepath.Join(t.TempDir(), "flows.db"))
	body, _ := json.Marshal(map[string]any{"programs": []*flowd.Package{packageOf(t, "studio", hookedProgram)}})
	if status, said := call(t, d, server, "POST", "/api/deploy", string(body)); status != http.StatusOK {
		t.Fatalf("deploy: %d %s", status, said)
	}
	if status, said := call(t, d, server, "POST", "/api/instances", `{"flow": "Video", "id": "v", "fields": {"prompt": "a cat"}}`); status != http.StatusCreated {
		t.Fatalf("start: %d %s", status, said)
	}
	url := addressOf(t, d, server, "v", "rendered")

	rendered := `{"job": "j1", "clip": {"url": "cat.mp4", "seconds": 7}}`
	key := map[string]string{"Idempotency-Key": "evt-1"}
	for _, c := range []struct {
		what, method, url, body string
		headers                 map[string]string
		status                  int
		said                    string
	}{
		{"another method", "GET", url, "", nil, http.StatusMethodNotAllowed, "POST"},
		{"a body too large", "POST", url, strings.Repeat(" ", 2048) + rendered, nil, http.StatusRequestEntityTooLarge, "1 KB"},
		{"a body that is not the message", "POST", url, `{"job": 3}`, nil, http.StatusBadRequest, "job"},
		{"the call", "POST", url, rendered, key, http.StatusAccepted, `"delivered"`},
		{"the call again", "POST", url, rendered, key, http.StatusAccepted, `"already"`},
		{"another call", "POST", url, rendered, map[string]string{"Webhook-Id": "evt-2"}, http.StatusGone, "no more calls"},
		{"a token no inbox has", "POST", url + "x", rendered, nil, http.StatusNotFound, "no inbox"},
	} {
		if status, said := knock(t, server, c.method, c.url, c.body, c.headers); status != c.status || !strings.Contains(said, c.said) {
			t.Errorf("%s: expected %d with %q, got %d %s", c.what, c.status, c.said, status, said)
		}
	}
	if status, said := call(t, d, server, "POST", "/api/instances/v/inboxes/published", `{"message": "noon"}`); status != http.StatusOK {
		t.Fatalf("send: %d %s", status, said)
	}
	eventually(t, "v to end with the clip", func() bool {
		_, said := call(t, d, server, "GET", "/api/instances/v", "")
		return strings.Contains(said, `"done"`) && strings.Contains(said, `j1: cat.mp4 (7s) at noon`)
	})
	if status, said := knock(t, server, "POST", url, rendered, map[string]string{"Idempotency-Key": "evt-3"}); status != http.StatusNotFound {
		t.Errorf("a call to an instance that has ended: expected 404, got %d %s", status, said)
	}
	if status, said := knock(t, server, "POST", url, rendered, key); status != http.StatusAccepted || !strings.Contains(said, `"already"`) {
		t.Errorf("the call again, once the instance has ended: expected 202 already, got %d %s", status, said)
	}

	if status, said := call(t, d, server, "POST", "/api/instances", `{"flow": "Raw", "id": "r", "fields": {}}`); status != http.StatusCreated {
		t.Fatalf("start: %d %s", status, said)
	}
	raw := addressOf(t, d, server, "r", "events")
	if status, said := knock(t, server, "POST", raw+"?job=9", "not JSON", map[string]string{"X-Provider": "acme"}); status != http.StatusAccepted {
		t.Fatalf("a request as it came: expected 202, got %d %s", status, said)
	}
	eventually(t, "r to end with the request", func() bool {
		_, said := call(t, d, server, "GET", "/api/instances/r", "")
		return strings.Contains(said, `"done"`) && strings.Contains(said, `acme 9 not JSON`)
	})
}

// The address an inbox gave is kept in the store: a daemon started again
// takes the call, and the instance goes on.
func TestAnAddressIsCalledAfterARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flows.db")
	d, server, stop := hookedDaemon(t, path)
	body, _ := json.Marshal(map[string]any{"programs": []*flowd.Package{packageOf(t, "studio", hookedProgram)}})
	if status, said := call(t, d, server, "POST", "/api/deploy", string(body)); status != http.StatusOK {
		t.Fatalf("deploy: %d %s", status, said)
	}
	if status, said := call(t, d, server, "POST", "/api/instances", `{"flow": "Video", "id": "v", "fields": {"prompt": "a dog"}}`); status != http.StatusCreated {
		t.Fatalf("start: %d %s", status, said)
	}
	url := addressOf(t, d, server, "v", "rendered")
	stop()

	d, server, _ = hookedDaemon(t, path)
	if status, said := knock(t, server, "POST", url, `{"job": "j2", "clip": {"url": "dog.mp4", "seconds": 3}}`, nil); status != http.StatusAccepted {
		t.Fatalf("a call after the restart: expected 202, got %d %s", status, said)
	}
	call(t, d, server, "POST", "/api/instances/v/inboxes/published", `{"message": "dawn"}`)
	eventually(t, "v to end with the clip", func() bool {
		_, said := call(t, d, server, "GET", "/api/instances/v", "")
		return strings.Contains(said, `"done"`) && strings.Contains(said, `j2: dog.mp4 (3s) at dawn`)
	})
}
