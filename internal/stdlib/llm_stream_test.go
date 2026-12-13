package stdlib_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// shownEvents is a function of Qoqi that prints each event of a stream.
const shownEvents = `
	let shown = fn(event: Event) {
		match event {
			case Event.Text(piece): { println("text:", piece); }
			case Event.Thinking(piece): { println("thinking:", piece); }
			case Event.Calling(call): { println("calling:", call.id, call.name, call.input.stringify()); }
			case Event.Called(given): { println("called:", given.id, given.content); }
		}
	};`

// recorded keeps the bodies of the requests a fake provider was sent.
type recorded struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func (r *recorded) read(request *http.Request) map[string]any {
	raw, _ := io.ReadAll(request.Body)
	var body map[string]any
	json.Unmarshal(raw, &body)
	r.mu.Lock()
	r.bodies = append(r.bodies, body)
	r.mu.Unlock()
	return body
}

func (r *recorded) all() []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]map[string]any(nil), r.bodies...)
}

func asJSON(value any) string {
	text, _ := json.Marshal(value)
	return string(text)
}

// A model of Anthropic streams its answer: the pieces of the text and of
// the thinking as they come, each tool once its input is whole, then the
// reply put together as the API gives it without streaming, its thinking
// sent back as it was. A stream that fails before anything came is made
// again; one that fails after is an error.
func TestLlmAnthropicStreams(t *testing.T) {
	var bodies recorded
	var mu sync.Mutex
	asked := map[string]int{}
	origin := http.NewServeMux()
	origin.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		body := bodies.read(r)
		messages := body["messages"].([]any)
		first := messages[0].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
		mu.Lock()
		asked[first]++
		count := asked[first]
		mu.Unlock()
		send := func(name, data string) {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data)
			w.(http.Flusher).Flush()
		}
		start := func(input int) {
			w.Header().Set("Content-Type", "text/event-stream")
			send("message_start", fmt.Sprintf(`{"type": "message_start", "message": {"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5", "content": [], "stop_reason": null, "stop_sequence": null, "usage": {"input_tokens": %d, "output_tokens": 1, "cache_read_input_tokens": 7}}}`, input))
			send("ping", `{"type": "ping"}`)
		}
		text := func(index int, pieces ...string) {
			send("content_block_start", fmt.Sprintf(`{"type": "content_block_start", "index": %d, "content_block": {"type": "text", "text": ""}}`, index))
			for _, piece := range pieces {
				send("content_block_delta", fmt.Sprintf(`{"type": "content_block_delta", "index": %d, "delta": {"type": "text_delta", "text": %q}}`, index, piece))
			}
		}
		stop := func(index int) {
			send("content_block_stop", fmt.Sprintf(`{"type": "content_block_stop", "index": %d}`, index))
		}
		end := func(reason string, output int) {
			send("message_delta", fmt.Sprintf(`{"type": "message_delta", "delta": {"stop_reason": %q, "stop_sequence": null}, "usage": {"output_tokens": %d}}`, reason, output))
			send("message_stop", `{"type": "message_stop"}`)
		}

		switch first {
		case "weather?":
			if len(messages) == 1 {
				start(10)
				send("content_block_start", `{"type": "content_block_start", "index": 0, "content_block": {"type": "thinking", "thinking": "", "signature": ""}}`)
				send("content_block_delta", `{"type": "content_block_delta", "index": 0, "delta": {"type": "thinking_delta", "thinking": "Let me"}}`)
				send("content_block_delta", `{"type": "content_block_delta", "index": 0, "delta": {"type": "thinking_delta", "thinking": " check."}}`)
				send("content_block_delta", `{"type": "content_block_delta", "index": 0, "delta": {"type": "signature_delta", "signature": "sig-1"}}`)
				stop(0)
				send("content_block_start", `{"type": "content_block_start", "index": 1, "content_block": {"type": "tool_use", "id": "tu1", "name": "weather", "input": {}}}`)
				send("content_block_delta", `{"type": "content_block_delta", "index": 1, "delta": {"type": "input_json_delta", "partial_json": ""}}`)
				send("content_block_delta", `{"type": "content_block_delta", "index": 1, "delta": {"type": "input_json_delta", "partial_json": "{\"city\": "}}`)
				send("content_block_delta", `{"type": "content_block_delta", "index": 1, "delta": {"type": "input_json_delta", "partial_json": "\"Douala\"}"}}`)
				stop(1)
				end("tool_use", 5)
				return
			}
			start(20)
			text(0, "It is", " sunny.")
			stop(0)
			end("end_turn", 8)
		case "busy":
			start(1)
			text(0, "Hal")
			send("error", `{"type": "error", "error": {"type": "overloaded_error", "message": "Overloaded"}}`)
		case "later":
			if count < 3 {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("retry-after", "0")
				w.WriteHeader(529)
				fmt.Fprint(w, `{"type": "error", "error": {"type": "overloaded_error", "message": "Overloaded"}}`)
				return
			}
			start(1)
			text(0, fmt.Sprintf("after %d", count))
			stop(0)
			end("end_turn", 2)
		case "cut":
			start(1)
			text(0, "par")
		case "wrong":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			fmt.Fprint(w, `{"type": "error", "error": {"type": "invalid_request_error", "message": "max_tokens: too large"}}`)
		}
	})
	base := newLocalServer(t, origin)

	expect(t, `
		import std.llm;
		import std.llm.{Event};

		struct City { city: String; }`, shownEvents+`
		let opus = llm.anthropic("claude-opus-5-5", "k", `+quote(base)+`);
		let chat = opus.chat().tool(llm.tool("weather", "The weather of a city", fn(asked: City) -> String { return "sunny in " + asked.city; }));
		println(chat.stream("weather?", shown).expect("a text"));
		println(chat.usage.input, chat.usage.output, chat.usage.cacheRead, chat.messages.len());

		let busy = opus.stream("busy", shown).reason()!;
		println(busy.kind, busy.message, busy.retryable());
		println(opus.stream("later", shown).expect("a text"));
		let cut = opus.stream("cut", shown).reason()!;
		println(cut.kind, cut.message);
		let wrong = opus.stream("wrong", shown).reason()!;
		println(wrong.kind, wrong.status, wrong.message);
	`,
		"thinking: Let me",
		"thinking:  check.",
		`calling: tu1 weather {"city":"Douala"}`,
		"called: tu1 sunny in Douala",
		"text: It is",
		"text:  sunny.",
		"It is sunny.",
		"30 13 14 4",
		"text: Hal",
		"Overloaded Overloaded true",
		"text: after 3",
		"after 3",
		"text: par",
		"Network the answer ended before it was whole",
		"BadRequest 400 max_tokens: too large",
	)

	if asked["busy"] != 1 || asked["cut"] != 1 {
		t.Errorf("a stream that failed after giving something is not made again: busy %d times, cut %d times", asked["busy"], asked["cut"])
	}
	var second map[string]any
	for _, body := range bodies.all() {
		if body["stream"] != true {
			t.Errorf("a stream is asked for with stream: true, got %v", body["stream"])
		}
		if messages := body["messages"].([]any); len(messages) == 3 {
			second = body
		}
	}
	if second == nil {
		t.Fatal("the tool's result was never sent")
	}
	messages := second["messages"].([]any)
	if got, want := asJSON(messages[1]), `{"content":[{"signature":"sig-1","thinking":"Let me check.","type":"thinking"},{"id":"tu1","input":{"city":"Douala"},"name":"weather","type":"tool_use"}],"role":"assistant"}`; got != want {
		t.Errorf("the streamed answer goes back as the API gave it:\n  want %s\n   got %s", want, got)
	}
	if got, want := asJSON(messages[2]), `{"content":[{"content":"sunny in Douala","is_error":false,"tool_use_id":"tu1","type":"tool_result"}],"role":"user"}`; got != want {
		t.Errorf("the tool's result:\n  want %s\n   got %s", want, got)
	}
}

// A model that answers as OpenAI does streams its chunks: the pieces of
// the text, and those of each tool's arguments put together by the
// index of the tool.
func TestLlmOpenAIStreams(t *testing.T) {
	var bodies recorded
	origin := http.NewServeMux()
	origin.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		body := bodies.read(r)
		messages := body["messages"].([]any)
		first := messages[0].(map[string]any)["content"].(string)
		last := messages[len(messages)-1].(map[string]any)
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(data string) {
			fmt.Fprintf(w, "data: %s\n\n", data)
			w.(http.Flusher).Flush()
		}
		delta := func(delta string, finish string) {
			reason := "null"
			if finish != "" {
				reason = fmt.Sprintf("%q", finish)
			}
			send(fmt.Sprintf(`{"id": "c-1", "model": "gpt-test", "choices": [{"index": 0, "delta": %s, "finish_reason": %s}]}`, delta, reason))
		}
		switch {
		case first == "weather?" && last["role"] == "tool":
			roles := []string{}
			for _, m := range messages {
				roles = append(roles, m.(map[string]any)["role"].(string))
			}
			delta(fmt.Sprintf(`{"content": %q}`, strings.Join(roles, ",")), "")
			delta(`{"content": " rain"}`, "")
			delta(`{}`, "stop")
			send(`{"id": "c-1", "choices": [], "usage": {"prompt_tokens": 6, "completion_tokens": 2}}`)
			send("[DONE]")
		case first == "weather?":
			delta(`{"role": "assistant", "content": null, "tool_calls": [{"index": 0, "id": "call_a", "type": "function", "function": {"name": "weather", "arguments": ""}}]}`, "")
			delta(`{"tool_calls": [{"index": 1, "id": "call_b", "type": "function", "function": {"name": "weather", "arguments": ""}}]}`, "")
			delta(`{"tool_calls": [{"index": 0, "function": {"arguments": "{\"city\": "}}]}`, "")
			delta(`{"tool_calls": [{"index": 1, "function": {"arguments": "{\"city\": \"Accra\"}"}}]}`, "")
			delta(`{"tool_calls": [{"index": 0, "function": {"arguments": "\"Lomé\"}"}}]}`, "")
			delta(`{}`, "tool_calls")
			send(`{"id": "c-1", "choices": [], "usage": {"prompt_tokens": 4, "completion_tokens": 3}}`)
			send("[DONE]")
		case first == "fail":
			delta(`{"content": "Hm"}`, "")
			send(`{"error": {"message": "The server had an error", "type": "server_error"}}`)
		case first == "no done":
			delta(`{"content": "ok"}`, "stop")
		}
	})
	base := newLocalServer(t, origin)

	expect(t, `
		import std.llm;
		import std.llm.{Event};

		struct City { city: String; }`, shownEvents+`
		let model = llm.openai("gpt-test", "sk-1", `+quote(base+"/v1")+`);
		let chat = model.chat().tool(llm.tool("weather", "The weather", fn(asked: City) -> String { return "rain in " + asked.city; }));
		println(chat.stream("weather?", shown).expect("a text"));
		println(chat.usage.input, chat.usage.output);

		let failed = model.stream("fail", shown).reason()!;
		println(failed.kind, failed.message, failed.retryable());
		println(model.stream("no done", shown).expect("a text"));
	`,
		`calling: call_a weather {"city":"Lomé"}`,
		`calling: call_b weather {"city":"Accra"}`,
		"called: call_a rain in Lomé",
		"called: call_b rain in Accra",
		"text: user,assistant,tool,tool",
		"text:  rain",
		"user,assistant,tool,tool rain",
		"10 5",
		"text: Hm",
		"Server The server had an error true",
		"text: ok",
		"ok",
	)

	all := bodies.all()
	if len(all) < 2 {
		t.Fatalf("expected the tools' results to be sent, got %d requests", len(all))
	}
	if all[0]["stream"] != true || asJSON(all[0]["stream_options"]) != `{"include_usage":true}` {
		t.Errorf("a stream is asked for with its usage: stream %v, stream_options %v", all[0]["stream"], all[0]["stream_options"])
	}
	assistant := all[1]["messages"].([]any)[1]
	want := `{"content":"","role":"assistant","tool_calls":[{"function":{"arguments":"{\"city\":\"Lomé\"}","name":"weather"},"id":"call_a","type":"function"},{"function":{"arguments":"{\"city\":\"Accra\"}","name":"weather"},"id":"call_b","type":"function"}]}`
	if got := asJSON(assistant); got != want {
		t.Errorf("the tools asked for go back whole:\n  want %s\n   got %s", want, got)
	}
}

// A model that does not stream, as a fake one, gives its answer to a
// stream all at once, the tools run between.
func TestLlmStreamsWithAFakeModel(t *testing.T) {
	expect(t, `
		import std.llm;
		import std.llm.{Request, Reply, ToolCall, Event};
		import std.json;

		struct Lookup { orderId: String; }`, shownEvents+`
		let model = llm.fake(fn(request: Request) -> Reply {
			let last = request.messages[request.messages.len() - 1];
			if last.results.len() > 0 {
				return llm.answer("it is " + last.results[0].content);
			}
			return llm.asking([ToolCall { id: "1", name: "status", input: json.parse("{\"orderId\": \"42\"}").value()! }]);
		});
		let chat = model.chat().tool(llm.tool("status", "The status of an order", fn(asked: Lookup) -> String { return "shipped " + asked.orderId; }));
		println(chat.stream("where?", shown).expect("a text"));
	`,
		`calling: 1 status {"orderId":"42"}`,
		"called: 1 shipped 42",
		"text: it is shipped 42",
		"it is shipped 42",
	)
}

// A message shows images and documents of the disk, whatever bytes they
// hold, as each provider takes them: blocks of base64 for Anthropic,
// parts with data: addresses for OpenAI.
func TestLlmAttachments(t *testing.T) {
	dir := t.TempDir()
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0xff, 0xfe, 0xc3}
	pdf := append([]byte("%PDF-1.7\n"), 0, 0xe2, 0xe3, 0xcf, 0xd3, '\n')
	for name, content := range map[string][]byte{"scan.PNG": png, "invoice.pdf": pdf, "notes.txt": []byte("hi")} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pngData := base64.StdEncoding.EncodeToString(png)
	pdfData := base64.StdEncoding.EncodeToString(pdf)

	var anthropic, openai recorded
	origin := http.NewServeMux()
	origin.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		anthropic.read(r)
		fmt.Fprint(w, `{"stop_reason": "end_turn", "content": [{"type": "text", "text": "seen"}], "usage": {}}`)
	})
	origin.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		openai.read(r)
		fmt.Fprint(w, `{"choices": [{"finish_reason": "stop", "message": {"content": "seen too"}}]}`)
	})
	base := newLocalServer(t, origin)

	expect(t, `
		import std.llm;
		import std.llm.{Request, Reply, Media};
		import std.path;

		struct Pages { pages: Int; }`, `
		let dir = `+quote(dir)+`;
		let scan = llm.image(path.inside(dir, "scan.PNG")).expect("an image");
		let invoice = llm.document(path.inside(dir, "invoice.pdf")).expect("a document");
		let cat = llm.imageAt("https://example.com/cat.jpg");
		println(scan.media, scan.type, scan.name, invoice.media, invoice.type, invoice.name);

		println(llm.anthropic("claude-haiku-5-5", "k", `+quote(base)+`).ask("What is this?", [scan, invoice, cat]).expect("a text"));
		let gpt = llm.openai("gpt-test", "sk-1", `+quote(base+"/v1")+`);
		println(gpt.ask("And this?", [scan, invoice, cat]).expect("a text"));
		let far = gpt.ask("And there?", [llm.documentAt("https://example.com/a.pdf")]).reason()!;
		println(far.kind, far.message);

		let model = llm.fake(fn(request: Request) -> Reply {
			let shown = request.messages[0].attachments;
			return llm.answer("{\"pages\": ${shown.len()}}");
		});
		println(model.extract<Pages>("How many?", 3, [invoice, scan]).expect("pages").pages);

		let notes = llm.image(path.inside(dir, "notes.txt")).reason()!;
		println(notes.kind, notes.message.endsWith("notes.txt is not an image a model reads: PNG, JPEG, GIF or WebP"));
		println(llm.document(path.inside(dir, "scan.PNG")).reason()!.kind);
		let missing = llm.image(path.inside(dir, "none.png")).reason()!;
		println(missing.kind, missing.message.startsWith("cannot read "));
	`,
		"Image image/png scan.PNG Document application/pdf invoice.pdf",
		"seen",
		"seen too",
		"BadRequest the chat completions take a document whole, not at its address: give the file, with llm.document",
		"2",
		"BadRequest true",
		"BadRequest",
		"Other true",
	)

	sent := anthropic.all()
	if len(sent) != 1 {
		t.Fatalf("expected one request to Anthropic, got %d", len(sent))
	}
	content := asJSON(sent[0]["messages"].([]any)[0].(map[string]any)["content"])
	want := `[{"source":{"data":"` + pngData + `","media_type":"image/png","type":"base64"},"type":"image"},` +
		`{"source":{"data":"` + pdfData + `","media_type":"application/pdf","type":"base64"},"type":"document"},` +
		`{"source":{"type":"url","url":"https://example.com/cat.jpg"},"type":"image"},` +
		`{"text":"What is this?","type":"text"}]`
	if content != want {
		t.Errorf("the content sent to Anthropic:\n  want %s\n   got %s", want, content)
	}

	sent = openai.all()
	if len(sent) != 1 {
		t.Fatalf("expected one request to OpenAI, got %d", len(sent))
	}
	content = asJSON(sent[0]["messages"].([]any)[0].(map[string]any)["content"])
	want = `[{"text":"And this?","type":"text"},` +
		`{"image_url":{"url":"data:image/png;base64,` + pngData + `"},"type":"image_url"},` +
		`{"file":{"file_data":"data:application/pdf;base64,` + pdfData + `","filename":"invoice.pdf"},"type":"file"},` +
		`{"image_url":{"url":"https://example.com/cat.jpg"},"type":"image_url"}]`
	if content != want {
		t.Errorf("the content sent to OpenAI:\n  want %s\n   got %s", want, content)
	}
}
