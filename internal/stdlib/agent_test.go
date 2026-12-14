package stdlib_test

import "testing"

const agentTools = `
import std.agent;
import std.json.{Json};
import std.llm;
import std.trace;
struct Shop { name: String; }
struct Lookup { city: String; }
struct Answer { text: String; }
fn weather(args: Lookup) -> String { return "sunny in ${args.city}"; }
fn hour() -> Int { return 12; }
fn shopName(shop: Shop) -> String { return shop.name; }
fn stock(shop: Shop, args: Lookup) -> Result<Int, String> {
    if args.city == "" { return Err("no city"); }
    return Ok(if shop.name == "north" { 3 } else { 0 });
}
fn broken(_args: Lookup) -> String { panic("out of order"); }
`

func TestAgentBuilderAndTools(t *testing.T) {
	expect(t, agentTools, `
    let model = llm.script([
        llm.asking([
            llm.ToolCall { id: "a", name: "weather", input: json.encode(Lookup { city: "Douala" }) },
            llm.ToolCall { id: "b", name: "hour", input: json.object().done() },
            llm.ToolCall { id: "c", name: "shop_name", input: json.object().done() },
            llm.ToolCall { id: "d", name: "stock", input: json.encode(Lookup { city: "" }) },
            llm.ToolCall { id: "e", name: "broken", input: json.encode(Lookup { city: "x" }) },
        ]),
        agent.answers(Answer { text: "ok" }),
    ]);
    let a = agent.withContext(model, Shop { name: "north" })
        .instructions("Help.")
        .tool(weather, "The weather")
        .action(hour)
        .actionWith(shopName)
        .toolWith(stock)
        .tool(broken)
        .trace(agent.Trace.Off);
    println(a.tools.map(t -> t.name));
    let outcome: agent.Outcome<Answer> = agent.ask(a, "Go");
    println(outcome.answer.expect("answer").text, outcome.turns[0].errors, outcome.toolCalls(), outcome.tokens());
`, `["weather", "hour", "shop_name", "stock", "broken"]`, "ok 2 5 0")
}

func TestAgentToolResultsAsTheModelSeesThem(t *testing.T) {
	expect(t, agentTools, `
    let seen: [String] = [];
    let model = llm.script([
        llm.asking([
            llm.ToolCall { id: "a", name: "stock", input: json.encode(Lookup { city: "Douala" }) },
            llm.ToolCall { id: "b", name: "stock", input: json.encode(Lookup { city: "" }) },
            llm.ToolCall { id: "c", name: "broken", input: json.encode(Lookup { city: "x" }) },
            llm.ToolCall { id: "d", name: "weather", input: json.object().int("city", 3).done() },
            llm.ToolCall { id: "e", name: "nothing", input: json.object().done() },
        ]),
        agent.answers("fine"),
    ]);
    let a = agent.withContext(model, Shop { name: "north" }).toolWith(stock).tool(broken).tool(weather).trace(agent.Trace.Content);
    let outcome: agent.Outcome<String> = trace.withSink(fn(_r: Json) {}, fn() -> agent.Outcome<String> {
        return agent.ask(a, "Go");
    });
    for call in outcome.turns[0].calls { println(call.name, call.failed, call.output); }
    println(outcome.answer.expect("text"));
`, "stock false 3", "stock true no city", "broken true the tool failed: out of order",
		`weather true the input does not fit: city: expected String, found Number`, "nothing true there is no tool called nothing", "fine")
}

func TestAgentToolsAreNamedFunctions(t *testing.T) {
	expectFailure(t, agentTools, `
    let n = 1;
    agent.new(llm.script([])).tool(fn(args: Lookup) -> Int { return n; });
`, "a tool is a named function")
	expectFailure(t, agentTools, `
    agent.new(llm.script([])).tool(weather).tool(weather);
`, "the agent has a tool called weather already")
}

func TestAgentPricesAndBudget(t *testing.T) {
	expect(t, agentTools, `
    let priced = llm.Reply { text: "a", usage: llm.Usage { input: 1000, output: 100 }, dollars: 0.0006 };
    let outcome: agent.Outcome<String> = agent.ask(agent.new(llm.script([priced])), "Go");
    println(outcome.answer.expect("text"), outcome.dollars, outcome.cost().amount());
    let unpriced = llm.Reply { text: "a", usage: llm.Usage { input: 1000, output: 100 } };
    let none: agent.Outcome<String> = agent.ask(agent.new(llm.script([unpriced])).budget(agent.Budget { cost: 1.usd() }), "Go");
    println(none.answer.reason(), none.turns.len());
`, "a 0.0006 1", "MissingPrice 1")
}

func TestAgentTraceKeepsContentPrivateByDefault(t *testing.T) {
	expect(t, agentTools, `
    for mode in [agent.Trace.Summary, agent.Trace.Content] {
        let model = llm.script([agent.answers(Answer { text: "private response" })]);
        let a = agent.new(model).instructions("private system").trace(mode);
        let events: [Json] = [];
        let outcome: agent.Outcome<Answer> = trace.withSink(fn(r: Json) {
            if r.get("name")?.text() == "std.agent.Activity" { events.push(r); }
        }, fn() -> agent.Outcome<Answer> { return agent.ask(a, "private prompt"); });
        let text = events[0].stringify();
        println(outcome.answer.expect("answer").text, events.len());
        println(text.contains("private system"), text.contains("private prompt"), text.contains("private response"));
    }
`, "private response 1", "false false false", "private response 1", "false true true")
}
