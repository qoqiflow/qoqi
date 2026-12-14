# A durable support agent

A customer asks about a late delivery. The agent reads the shipment status, asks for a support case and waits up to 24 hours for a reviewer. Only an approval of that very call lets the case open, and the support desk's own application opens it, through a queue.

From the repository root, run the offline demonstration and the tests.

```sh
qoqi run examples/agent
qoqi test examples/agent
```

The demo model is a script, `llm.script`, so nothing goes to a provider. [main.qi](main.qi) runs the flow in a trial, sends the approval, and stands in for the support desk's application with `trial.replace("openCase", ...)`.

## The agent

[Support.run](support.qi) builds the agent and asks it the question.

```qoqi
let support = agent.withContext(self.model, Ticket { order: self.order })
    .named("support")
    .instructions("Check delivery before answering. Open at most one support case, and only claim success after the tool confirms it.")
    .actionWith(delivery, "Read the current shipment status")
    .toolWith(escalate, "Open a support case", agent.approvedBy(self.approvals, 24.hours()))
    .budget(self.budget)
    .trace(self.trace);

let run = agent.start<Resolution, Ticket>(support, self.question);

while run.going() {
    stage turn;
    run.next();

    if run.toolErrors() > self.maxToolErrors {
        run.end();
    }
}

return run.outcome();
```

- The model is an `llm.Model`. Here it is data of the flow so that a test gives a script; in production it is a constant, like any carrier: `Model.Anthropic("claude-sonnet-5-5").orElse(Model.Anthropic("claude-haiku-5-5")).budget(20.usd(), Per.Day)`. Past 20 dollars over the day, the agent stops with `Stop.Provider(ErrorKind.OverBudget)`.
- The `Ticket` is the context: each tool is given it, and the model never chooses it. The model only suggests a summary.
- A tool is a named function. `delivery` is a step with a body, kept and keyed. `escalate` checks the summary, then calls the open step `openCase(ticket.order, args.summary) by desk`: the queue `desk` of [qoqi.json](qoqi.json) carries it out, so the support desk's application, in any language, opens the case and answers its ticket.
- `agent.approvedBy(self.approvals, 24.hours())` makes each call of `escalate` wait for an `agent.Review` of that call in the inbox. A refusal, a review of another call or the time running out is a tool error the model is told of.
- The loop is written out: `agent.answer(support, self.question)` is the same loop without the check on tool errors. `stage turn;` runs at each turn: if a new version is deployed while the reviewer thinks, the instance moves to it between two turns, its conversation and its tools with it, since both are data.
- Each model call is the step `agent.complete`: its reply is kept, and a failure for a while is tried again later with `flow.retry`. What it used is traced as `llm.tokens` and `llm.dollars`, with the attributes `model` and `agent`, for the console's **Measures** page.
- `agent.Budget` limits the turns, tool calls, tokens, time and cost of one answer. The `Outcome` gives the answer, or why there is none, with the usage, the cost and the reviews.

## See a conversation in the console

With `qoqi serve` running, use the opt-in preview.

```sh
qoqi run examples/agent console
```

Open **Agents**, then select the latest program session. This sends a synthetic question, a delivery lookup and a typed answer through `trace.withConsole`, with content capture on, so you can expand the tool's arguments and result. It needs no provider key.

## Try it on a daemon

The desk's application is served by the queue `desk`: set `SUPPORT_DESK_URL` and `SUPPORT_DESK_SECRET` for the daemon, as the [shop](../shop/README.md) does for its warehouse. Then start `qoqi serve` and, in another terminal:

```sh
qoqi deploy examples/agent
qoqi start Support parcel:1042 '{"order":"1042","question":"Check my order"}'
qoqi send parcel:1042 approvals '{"call":"case","approve":true,"note":"","by":"ana"}' --key review-1042
qoqi result parcel:1042 --wait 10s
```

The demo script names the call `case`. A real model names its own calls: the reviewer reads the id in the `ApprovalRequest` event, with `trace` set to `Summary` or `Content`.
