package flowrt_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// A video rendered by a provider that calls back when it is done, at the
// address its inbox gave; and events whose signature the flow checks,
// taken as the requests they came as.
const hooked = `
import std.flow;
import std.flow.{Flow, Inbox, Request};
import std.hash;
import std.time;

struct Rendered { job: String; video: String; }

struct Video {
    prompt: String;
    rendered: Inbox<Rendered> = flow.inbox<Rendered>(1);
}

impl Flow<String> for Video {
    fn run() -> String {
        let callback = self.rendered.url(1);
        let job = render(self.prompt, callback);
        if self.rendered.url() != callback {
            return "two addresses";
        }
        let done = wait self.rendered.receive();
        return "${job}: ${done.video}";
    }
}

step fn render(prompt: String, callback: String) -> String {
    println("WORLD render", prompt, callback);
    return "job-1";
}

struct Signed {
    events: Inbox<Request> = flow.inbox<Request>(4);
}

impl Flow<String> for Signed {
    fn run() -> String {
        announce(self.events.url(0, 1.hours()));
        while true {
            let request = wait self.events.receive();
            if request.header("X-Signature") == hash.hmacSha256("secret", request.body) {
                return "${request.query.get("id") ?? "?"} ${request.body}";
            }
            println("refused", request.body);
        }
        return "";
    }
}

step fn announce(at: String) {
    println("WORLD announce", at);
}

fn main() {}
`

// tokenOf is the token of an address.
func tokenOf(t *testing.T, url string) string {
	t.Helper()
	_, token, ok := strings.Cut(url, flowrt.HookPath)
	if !ok || len(token) < 40 {
		t.Fatalf("expected an address with a token drawn at random, got %q", url)
	}
	return token
}

// A provider given the address of an inbox calls back there: its call is
// the message the instance waits for. A call sent twice is one; one past
// the calls the address takes, to a token no inbox has, or to an
// instance that has ended, is refused. On every store.
func TestAProviderCallsBack(t *testing.T) {
	for name, store := range stores(t) {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			rt := flowrt.New(compiled(t, hooked), store, &out)
			rt.HookBase = "https://flows.example.com/"
			if _, err := rt.Start("v", "Video", []byte(`{"prompt": "a cat"}`)); err != nil {
				t.Fatal(err)
			}
			if _, err := rt.RunDue(); err != nil {
				t.Fatal(err)
			}
			url := rt.Hooks("v")["rendered"]
			if !strings.HasPrefix(url, "https://flows.example.com/hooks/") || !strings.Contains(out.String(), "WORLD render a cat "+url) {
				t.Fatalf("expected the step given the address %q, got:\n%s", url, out.String())
			}
			token := tokenOf(t, url)

			done := []byte(`{"job": "job-1", "video": "cat.mp4"}`)
			if already, err := rt.Call(token, "evt-1", done); already || err != nil {
				t.Fatalf("a first call: %v %v", already, err)
			}
			if already, err := rt.Call(token, "evt-1", done); !already || err != nil {
				t.Errorf("the same call again: expected already, got %v %v", already, err)
			}
			if _, err := rt.Call(token, "evt-2", done); !errors.Is(err, flowrt.ErrClosed) || flowrt.CallStatus(err) != 410 {
				t.Errorf("a call past the one it takes: expected ErrClosed, got %v", err)
			}
			if _, err := rt.Call("not-a-token", "", done); !errors.Is(err, flowrt.ErrNoHook) || flowrt.CallStatus(err) != 404 {
				t.Errorf("a token no inbox has: expected ErrNoHook, got %v", err)
			}

			if err := rt.RunUntilIdle(5 * time.Second); err != nil {
				t.Fatal(err)
			}
			inst, _, _ := store.Get("v")
			if inst.Status != flowrt.Done || string(inst.Result) != `"job-1: cat.mp4"` {
				t.Fatalf("expected the video, got %s %s %q", inst.Status, inst.Result, inst.Stopped)
			}
			if _, err := rt.Call(token, "evt-3", done); !errors.Is(err, flowrt.ErrEnded) || flowrt.CallStatus(err) != 404 {
				t.Errorf("a call to an instance that has ended: expected ErrEnded, got %v", err)
			}
			if already, err := rt.Call(token, "evt-1", done); !already || err != nil {
				t.Errorf("the first call again, once the instance has ended: expected already, got %v %v", already, err)
			}
		})
	}
}

// The address of an inbox and what it takes are in the store: a daemon
// started again takes the call, and the instance it wakes goes on.
func TestAnAddressOutlivesTheDaemon(t *testing.T) {
	for _, p := range places(t) {
		t.Run(p.name, func(t *testing.T) {
			chunk := compiled(t, hooked)
			at := p.fresh(t)

			first := p.open(t, at)
			rt := flowrt.New(chunk, first, &bytes.Buffer{})
			if _, err := rt.Start("v", "Video", []byte(`{"prompt": "a dog"}`)); err != nil {
				t.Fatal(err)
			}
			if _, err := rt.RunDue(); err != nil {
				t.Fatal(err)
			}
			token := tokenOf(t, rt.Hooks("v")["rendered"])
			first.Close()

			again := p.open(t, at)
			defer again.Close()
			rt = flowrt.New(chunk, again, &bytes.Buffer{})
			if _, err := rt.Call(token, "", []byte(`{"job": "job-1", "video": "dog.mp4"}`)); err != nil {
				t.Fatal(err)
			}
			if err := rt.RunUntilIdle(5 * time.Second); err != nil {
				t.Fatal(err)
			}
			if inst, _, _ := again.Get("v"); inst.Status != flowrt.Done || string(inst.Result) != `"job-1: dog.mp4"` {
				t.Fatalf("expected the video, got %s %s %q", inst.Status, inst.Result, inst.Stopped)
			}
		})
	}
}

// An Inbox<Request> takes the request as it came, for the flow to check
// its signature; its address takes calls for the hour it was given, and
// no more after.
func TestARequestAsItCame(t *testing.T) {
	for name, store := range stores(t) {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			rt := flowrt.New(compiled(t, hooked), store, &out)
			now := time.Now().UnixMilli()
			rt.Now = func() int64 { return now }
			if _, err := rt.Start("s", "Signed", []byte(`{}`)); err != nil {
				t.Fatal(err)
			}
			if _, err := rt.RunDue(); err != nil {
				t.Fatal(err)
			}
			token := tokenOf(t, rt.Hooks("s")["events"])
			hook, flow, raw, err := rt.HookOf(token)
			if err != nil || flow != "Signed" || !raw || hook.Inbox != "events" || hook.Ends != now+time.Hour.Milliseconds() {
				t.Fatalf("expected the hook of events, raw, ending in an hour: %+v %s %v %v", hook, flow, raw, err)
			}

			forged := flowrt.RequestMessage(map[string]string{"x-signature": "0000"}, nil, `{"paid": true}`)
			if _, err := rt.Call(token, "", forged); err != nil {
				t.Fatal(err)
			}
			body := `{"paid": true}`
			signed := flowrt.RequestMessage(map[string]string{"x-signature": hmacHex("secret", body), "content-type": "application/json"}, map[string]string{"id": "pay-7"}, body)
			if _, err := rt.Call(token, "", signed); err != nil {
				t.Fatal(err)
			}
			if err := rt.RunUntilIdle(5 * time.Second); err != nil {
				t.Fatal(err)
			}
			inst, _, _ := store.Get("s")
			if inst.Status != flowrt.Done || string(inst.Result) != `"pay-7 {\"paid\": true}"` || !strings.Contains(out.String(), "refused") {
				t.Fatalf("expected the signed request taken, the forged one refused, got %s %s %q\n%s", inst.Status, inst.Result, inst.Stopped, out.String())
			}

			// Another instance, an hour and more later
			if _, err := rt.Start("s2", "Signed", []byte(`{}`)); err != nil {
				t.Fatal(err)
			}
			if _, err := rt.RunDue(); err != nil {
				t.Fatal(err)
			}
			now += time.Hour.Milliseconds()
			if _, err := rt.Call(tokenOf(t, rt.Hooks("s2")["events"]), "", signed); !errors.Is(err, flowrt.ErrClosed) {
				t.Errorf("a call after the hour: expected ErrClosed, got %v", err)
			}
		})
	}
}

// hmacHex is the HMAC-SHA256 of a text, in hex, as std.hash gives it.
func hmacHex(key, text string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(text))
	return hex.EncodeToString(mac.Sum(nil))
}
