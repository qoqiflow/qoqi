package stdlib_test

import "testing"

// A model of std.llm answers a request as its settings say: a script in
// turn, by the replies the conversation has already, and another model
// when the first fails.
func TestModelCompletesARequest(t *testing.T) {
	expect(t, `
import std.llm;
import std.llm.{Model, Request};
`, `
    let script = llm.script([llm.answer("first"), llm.answer("second")]);
    println(script.complete(Request { messages: [llm.user("a")] })!.text);
    println(script.complete(Request { messages: [llm.user("a"), llm.assistant("first"), llm.user("b")] })!.text);
    let over = script.complete(Request { messages: [llm.user("a"), llm.assistant("1"), llm.assistant("2")] });
    println(over.reason()?.message ?? "");
    let fallback = llm.script([]).short(10).orElse(llm.script([llm.answer("the other")]));
    let reply = fallback.complete(Request { messages: [llm.user("a")] })!;
    println(reply.text, reply.model, reply.dollars);
`, "first", "second", "the script has no reply 3: it has 2", "the other script 0")
}

// A provider of the program's own answers as a client and as a model, the
// price it says kept, and its model as data like the others.
func TestAProviderOfTheProgramsOwn(t *testing.T) {
	expect(t, `
import std.llm;
import std.llm.{Model, Provider, Reply, Request, Usage};

struct Echo { prefix: String; }

impl Provider for Echo {
    fn name() -> String {
        return "echo";
    }

    fn complete(request: Request) -> Result<Reply, llm.Error> {
        let last = request.messages[request.messages.len() - 1].text;
        return Ok(Reply {
            text: "${self.prefix}${last} (${request.model})",
            usage: Usage { input: 10, output: 5 },
            dollars: 0.25,
        });
    }
}

const echo = Model.Custom(Echo { prefix: "> " }, "echo-1").short(100);
`, `
    let client = llm.client(Echo { prefix: "< " }, "echo-0");
    println(client.ask("hi")!);
    let reply = echo.complete(Request { messages: [llm.user("hello")] })!;
    println(reply.text, reply.model, reply.dollars);
`, "< hi (echo-0)", "> hello (echo-1) echo-1 0.25")
}
