package stdlib_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// The shape a model is asked for is the type's: its fields, their keys
// and descriptions, the names of an enum, null for an optional.
func TestLlmShapes(t *testing.T) {
	expect(t, `
		import std.llm;
		import std.llm.{Describe};
		import std.json;

		enum Tone { Warm, Formal }
		enum Size { Small, Custom(Int, Int) }

		@Describe { text: "A notice for a customer" }
		struct Notice {
			@Describe { text: "At most 40 characters" }
			title: String;
			@json.Key { name: "body_text" }
			body: String;
			tone: Tone;
			score: Float;
			count: Int;
			tags: [String];
			note: String?;
			@json.Skip
			sent: Bool = false;
			priv secret: String = "";
		}

		struct Node { name: String; children: [Node]; }`, `
		println(llm.schemaOf<Notice>().stringify());
		println(llm.schemaOf<Size>().stringify());
		println(llm.schemaOf<Node>().stringify());
		println(llm.schemaOf<Dict<Int>>().stringify());
	`,
		`{"type":"object","properties":{"title":{"type":"string","description":"At most 40 characters"},"body_text":{"type":"string"},"tone":{"type":"string","enum":["Warm","Formal"]},"score":{"type":"number"},"count":{"type":"integer"},"tags":{"type":"array","items":{"type":"string"}},"note":{"anyOf":[{"type":"string"},{"type":"null"}]}},"required":["title","body_text","tone","score","count","tags","note"],"additionalProperties":false,"description":"A notice for a customer"}`,
		`{"anyOf":[{"const":"Small"},{"type":"object","properties":{"Custom":{"type":"array","prefixItems":[{"type":"integer"},{"type":"integer"}],"minItems":2,"maxItems":2}},"required":["Custom"],"additionalProperties":false}]}`,
		`{"type":"object","properties":{"name":{"type":"string"},"children":{"type":"array","items":{}}},"required":["name","children"],"additionalProperties":false}`,
		`{"type":"object","additionalProperties":{"type":"integer"}}`,
	)
}

// A fake model answers without the network: a chat runs the tools it
// asks for, says what failed, and extract asks again when an answer
// does not fit.
func TestLlmChatsWithAFakeModel(t *testing.T) {
	expect(t, `
		import std.llm;
		import std.llm.{Request, Reply, ToolCall, Role};
		import std.json;

		struct Lookup { orderId: String; }
		struct Notice { title: String; urgent: Bool; }`, `
		let answers = [
			"{\"title\": 3}",
			"not json",
			"{\"title\": \"Late\", \"urgent\": true}",
		];
		let asked = 0;
		let model = llm.fake(fn(request: Request) -> Reply {
			let last = request.messages[request.messages.len() - 1];

			if request.shape != null {
				asked++;
				return llm.answer(answers[asked - 1]);
			}
			if last.results.len() > 0 {
				return llm.answer(last.results.map(r -> "${r.isError}:${r.content}").join(" / "));
			}
			if last.text == "where?" {
				let input = json.parse("{\"orderId\": \"42\"}").value()!;
				return llm.asking([
					ToolCall { id: "1", name: "status", input: input },
					ToolCall { id: "2", name: "status", input: json.parse("{\"order\": 1}").value()! },
					ToolCall { id: "3", name: "nope", input: input },
					ToolCall { id: "4", name: "crash", input: input },
				]);
			}
			return llm.answer("${request.model} ${request.system} ${request.effort}: ${last.text}");
		});

		println(model.withSystem("Be brief.").withEffort("low").ask("hi").expect("a text"));

		let chat = model.chat()
			.tool(llm.tool("status", "The status of an order", fn(asked: Lookup) -> String { return "shipped " + asked.orderId; }))
			.tool(llm.tool("crash", "Fails", fn(asked: Lookup) -> Int { return asked.orderId.parseInt()! / 0; }));
		println(chat.send("where?").expect("a text"));
		println(chat.messages.len(), chat.messages[1].role, chat.messages[2].results.len());

		let notice = model.extract<Notice>("a notice").expect("a notice");
		println(notice.title, notice.urgent, asked);

		asked = 0;
		answers = ["{}", "{}"];
		let wrong = model.extract<Notice>("a notice", 2).reason()!;
		println(wrong.kind, wrong.message, wrong.retryable());

		// Anything but a struct is asked inside an object
		answers = ["{\"value\": [\"a\", \"b\"]}"];
		asked = 0;
		println(model.extract<[String]>("two letters").expect("letters"));
	`,
		"fake Be brief. low: hi",
		"false:shipped 42 / true:the input does not fit: orderId: missing / true:there is no tool called nope / true:the tool failed: division by zero",
		"4 Assistant 4",
		"Late true 3",
		"Shape after 2 answers: title: missing false",
		`["a", "b"]`,
	)
}

// A model of Anthropic is asked as the Messages API says: its headers,
// the shape asked for, the tools; its thinking goes back with the
// conversation; a call refused for a while is made again, and what fails
// says why.
func TestLlmAnthropic(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var limited int
	origin := http.NewServeMux()
	origin.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("x-api-key") != "k" || r.Header.Get("anthropic-version") != "2026-10-21" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"type": "error", "error": {"type": "authentication_error", "message": "invalid x-api-key"}}`)
			return
		}
		messages := body["messages"].([]any)
		first := messages[0].(map[string]any)["content"].([]any)[0].(map[string]any)["text"]
		beta := r.Header.Get("anthropic-beta")
		switch first {
		case "weather?":
			if len(messages) == 1 {
				fmt.Fprintf(w, `{"model": "claude-opus-5-5", "stop_reason": "tool_use", "content": [
					{"type": "thinking", "thinking": "", "signature": "sig-1"},
					{"type": "tool_use", "id": "tu1", "name": "weather", "input": {"city": "Douala"}}],
					"usage": {"input_tokens": 10, "output_tokens": 5, "cache_read_input_tokens": 7}}`)
				return
			}
			// The thinking comes back as it was, then the result of the tool
			echoed, _ := json.Marshal(messages[1])
			result, _ := json.Marshal(messages[2])
			fmt.Fprintf(w, `{"model": "claude-opus-5-5", "stop_reason": "end_turn", "content": [{"type": "text", "text": %q}],
				"usage": {"input_tokens": 20, "output_tokens": 8}}`, string(echoed)+" "+string(result)+" "+beta)
		case "notice":
			format, _ := json.Marshal(body["output_config"])
			fmt.Fprintf(w, `{"stop_reason": "end_turn", "content": [{"type": "text", "text": "{\"title\": \"ok\"}"}], "usage": {}}`)
			mu.Lock()
			bodies[len(bodies)-1]["format"] = string(format)
			mu.Unlock()
		case "busy":
			limited++
			if limited < 3 {
				w.Header().Set("retry-after", "0")
				w.WriteHeader(529)
				fmt.Fprint(w, `{"type": "error", "error": {"type": "overloaded_error", "message": "Overloaded"}}`)
				return
			}
			fmt.Fprintf(w, `{"stop_reason": "end_turn", "content": [{"type": "text", "text": "after %d"}], "usage": {}}`, limited)
		case "wrong":
			w.WriteHeader(400)
			fmt.Fprint(w, `{"type": "error", "error": {"type": "invalid_request_error", "message": "max_tokens: too large"}}`)
		case "refuse":
			fmt.Fprint(w, `{"stop_reason": "refusal", "content": [], "usage": {}}`)
		default:
			fmt.Fprintf(w, `{"stop_reason": "end_turn", "content": [{"type": "text", "text": "[%s] %v %v"}], "usage": {}}`,
				beta, body["system"] != nil, body["max_tokens"])
		}
	})
	base := newLocalServer(t, origin)

	expect(t, `
		import std.llm;
		import std.llm.{ErrorKind};

		struct City { city: String; }
		struct Notice { title: String; }`, `
		let base = `+quote(base)+`;
		let opus = llm.anthropic("claude-opus-5-5", "k", base);
		let haiku = llm.anthropic("claude-haiku-5-5", "k", base).withMaxTokens(256);

		println(opus.ask("hello").expect("a text"));
		println(haiku.withSystem("Short.").ask("hello").expect("a text"));

		let chat = opus.chat().tool(llm.tool("weather", "The weather of a city", fn(asked: City) -> String { return "sunny in " + asked.city; }));
		println(chat.send("weather?").expect("a text"));
		println(chat.usage.input, chat.usage.output, chat.usage.cacheRead);

		println(opus.extract<Notice>("notice").expect("a notice").title);
		println(opus.ask("busy").expect("a text"));

		let wrong = opus.ask("wrong").reason()!;
		println(wrong.kind, wrong.status, wrong.message, wrong.retryable());
		println(opus.ask("refuse").reason()!.kind);
		println(llm.anthropic("claude-opus-5-5", "bad", base).ask("hello").reason()!.kind);
	`,
		"[server-side-fallback-2026-07-01] false 16000",
		"[] true 256",
		`{"content":[{"signature":"sig-1","thinking":"","type":"thinking"},{"id":"tu1","input":{"city":"Douala"},"name":"weather","type":"tool_use"}],"role":"assistant"} {"content":[{"content":"sunny in Douala","is_error":false,"tool_use_id":"tu1","type":"tool_result"}],"role":"user"} server-side-fallback-2026-07-01`,
		"30 13 7",
		"ok",
		"after 3",
		"BadRequest 400 max_tokens: too large false",
		"Refused",
		"Auth",
	)

	mu.Lock()
	defer mu.Unlock()
	var format string
	for _, body := range bodies {
		if f, ok := body["format"].(string); ok {
			format = f
		}
		if body["model"] == "claude-opus-5-5" && body["fallbacks"] != "default" {
			t.Errorf("a request to claude-opus-5-5 takes the fallbacks: %v", body["fallbacks"])
		}
		if body["model"] == "claude-haiku-5-5" && body["fallbacks"] != nil {
			t.Errorf("a request to claude-haiku-5-5 has no fallbacks: %v", body["fallbacks"])
		}
	}
	want := `{"format":{"schema":{"additionalProperties":false,"properties":{"title":{"type":"string"}},"required":["title"],"type":"object"},"type":"json_schema"}}`
	if format != want {
		t.Errorf("the shape asked for:\n  want %s\n   got %s", want, format)
	}
}

// A model that answers as OpenAI does is asked as its chat completions
// say, the tools and their results with it.
func TestLlmOpenAI(t *testing.T) {
	origin := http.NewServeMux()
	origin.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Messages []map[string]any `json:"messages"`
			Tools    []any            `json:"tools"`
			Format   map[string]any   `json:"response_format"`
		}
		json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		last := body.Messages[len(body.Messages)-1]
		switch {
		case body.Format != nil:
			fmt.Fprint(w, `{"choices": [{"finish_reason": "stop", "message": {"content": "{\"title\": \"typed\"}"}}]}`)
		case last["role"] == "tool":
			roles := []string{}
			for _, m := range body.Messages {
				roles = append(roles, m["role"].(string))
			}
			fmt.Fprintf(w, `{"choices": [{"finish_reason": "stop", "message": {"content": %q}}], "usage": {"prompt_tokens": 3, "completion_tokens": 2}}`,
				strings.Join(roles, ",")+" "+last["content"].(string)+" "+r.Header.Get("Authorization"))
		case len(body.Tools) > 0:
			fmt.Fprint(w, `{"choices": [{"finish_reason": "tool_calls", "message": {"content": null, "tool_calls": [
				{"id": "c1", "type": "function", "function": {"name": "weather", "arguments": "{\"city\": \"Lomé\"}"}}]}}]}`)
		default:
			w.WriteHeader(429)
			fmt.Fprint(w, `{"error": {"message": "Rate limit reached", "type": "requests"}}`)
		}
	})
	base := newLocalServer(t, origin)

	expect(t, `
		import std.llm;

		struct City { city: String; }
		struct Notice { title: String; }`, `
		let model = llm.openai("gpt-test", "sk-1", `+quote(base+"/v1")+`).withSystem("Be brief.");
		let chat = model.chat().tool(llm.tool("weather", "The weather", fn(asked: City) -> String { return "rain in " + asked.city; }));
		println(chat.send("weather?").expect("a text"));
		println(model.extract<Notice>("notice").expect("a notice").title);

		model.retries = 0;
		let limited = model.ask("hi").reason()!;
		println(limited.kind, limited.status, limited.message, limited.retryable());
	`,
		"system,user,assistant,tool rain in Lomé Bearer sk-1",
		"typed",
		"RateLimited 429 Rate limit reached true",
	)
}
