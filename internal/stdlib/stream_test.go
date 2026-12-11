package stdlib_test

import (
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"
)

// An answer is read as it comes: its lines and its events are given
// before the server has finished, a body that stops half way is an
// error, and an answer that did not go well is read whole.
func TestHttpStreams(t *testing.T) {
	released := make(chan struct{})
	origin := http.NewServeMux()
	origin.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		io.WriteString(w, ": a comment\n\nevent: hello\ndata: first\ndata:  two lines\nid: 7\n\n")
		flusher.Flush()
		// The rest comes once the program has said it has the first event
		select {
		case <-released:
		case <-time.After(5 * time.Second):
			return
		}
		io.WriteString(w, "data: crlf\r\n\r\ndata: cr\r\rdata: {\"n\": 3}\n\nevent: cut\ndata: never given")
	})
	origin.HandleFunc("/release", func(w http.ResponseWriter, r *http.Request) {
		close(released)
	})
	origin.HandleFunc("/lines", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %s\nsecond\n\nlast", r.Method, body)
	})
	origin.HandleFunc("/missing", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		io.WriteString(w, `{"error": "no such thing"}`)
	})
	origin.HandleFunc("/broken", func(w http.ResponseWriter, r *http.Request) {
		// A chunked body whose connection goes before its last chunk
		conn, buffered, _ := w.(http.Hijacker).Hijack()
		buffered.WriteString("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n")
		buffered.WriteString("c\r\ndata: one\n\n\r\n")
		buffered.Flush()
		conn.Close()
	})
	origin.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "data: soon\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	base := newLocalServer(t, origin)

	expect(t, `
		import std.http;
		import std.http.{Method, Event};`, `
		let base = `+quote(base)+`;
		let answer = http.to(Method.Get, base + "/events").stream().expect("an answer");
		println(answer.status, answer.ok(), answer.header("Content-Type"));
		let first = answer.nextEvent().expect("an event")!;
		println(first.name, first.data, first.id);
		http.get(base + "/release").expect("an answer");
		let event = answer.nextEvent().expect("an event");
		while event != null {
			println(event.name, event.data, event.id);
			event = answer.nextEvent().expect("an event");
		}
		println(answer.nextEvent().expect("nothing more"), answer.failure());

		let lines = http.to(Method.Post, base + "/lines").body("hi").stream().expect("an answer");
		let line = lines.nextLine().expect("a line");
		while line != null {
			println("[" + line + "]");
			line = lines.nextLine().expect("a line");
		}

		let missing = http.to(Method.Get, base + "/missing").stream().expect("an answer");
		let whole = missing.response().expect("the body");
		println(whole.status, whole.ok(), whole.body);

		let broken = http.to(Method.Get, base + "/broken").stream().expect("an answer");
		let events = broken.events(4);
		events.each(fn(given: Event) { println("from the channel:", given.data); });
		println(broken.failure() != null, events.isClosed());

		let slow = http.to(Method.Get, base + "/slow").timeout(200).stream().expect("an answer");
		println(slow.nextEvent().expect("an event")!.data);
		let late = slow.nextEvent().reason()!;
		println(late.kind, late.message);
		slow.close();
		slow.close();

		let half = http.to(Method.Get, base + "/lines").stream().expect("an answer");
		println(half.nextLine().expect("a line"));
		half.close();
		println(half.nextLine().expect("nothing"));
		println(http.to(Method.Get, "http://127.0.0.1:1/").stream().reason()!.kind);
	`,
		"200 true text/event-stream",
		"hello first",
		" two lines 7",
		"message crlf 7",
		"message cr 7",
		`message {"n": 3} 7`,
		"null null",
		"[POST hi]",
		"[second]",
		"[]",
		"[last]",
		`404 false {"error": "no such thing"}`,
		"from the channel: one",
		"true true",
		"soon",
		"Timeout nothing came for 200 ms",
		"GET ",
		"null",
		"Refused",
	)
}
