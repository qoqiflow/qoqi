# Waiting

`wait` is how a flow waits: for a time, for a message from outside, for a task or a child flow, or for the first of several. While an instance waits, nothing runs and it costs nothing: it is in the store.

```qoqi
wait time.after(3.days());
let answer = wait self.answers.receive();
let outcome = wait payment;
```

`wait` marks a place in the code; it does not colour a function. A function with a `wait` in it is called like any other.

## What can be waited for

| Waitable | `wait` gives |
|----------|--------------|
| `time.after(length)`, `time.until(moment)` | Nothing: the time has passed |
| `inbox.receive()` | The next message on an [inbox](#messages-from-outside) |
| `flow.cancelled()` | The reason, when the instance is [cancelled](failures.md#cancellation) |
| An `Instance<F>` | `Result<T, Cancelled>`: what the child's `run` returned, or how it was cancelled |
| A `Task<T>` | `Result<T, Failure>`: what the task's function returned, or how it failed |
| `channel.receive()`, `channel.send(value)` | The next value (`null` once closed and empty); room on the channel |
| `task.all(tasks)`, `task.map(items, work)` | Every value, in order, or the first failure |
| `task.settle(tasks)` | Every outcome, in order: it never fails itself |

## Timers

```qoqi
wait time.after(2.days());
```

A timer is written down as the moment it ends. An instance woken late, because no daemon ran for an hour, finds its timer long past and goes on at once; its next `time.now()` is the time it is. What was due is kept in the store, not in the memory of a process.

The clock is the store's: several daemons on several machines read one time, and an instance taken up by another daemon does not see time go back.

## Messages from outside

An **inbox** is a field of the flow that the world sends messages to: a person's decision, a provider's webhook, a command.

```qoqi
struct Expense {
    id: String;
    answers: Inbox<Answer> = flow.inbox<Answer>(1);
}

let answer = wait self.answers.receive();
```

`flow.inbox<T>(capacity)` holds that many messages not yet taken. The message is sent through the daemon:

```console
$ qoqi send expense:1 answers '{"approved": true, "why": ""}' --key mail-1
```

or `POST /api/instances/{id}/inboxes/{inbox}` ([HTTP API](../reference/http-api.md)). The **key** makes a message sent twice one message. The message's type is checked against the inbox's.

A message is kept until the flow needs it no more. Once taken, it is deleted from the store when the instance reaches its next `stage`, or ends: until then a replay may take it again. Of a message sent with a key, the key alone stays, so that the same one sent later is still not taken twice. A flow that takes messages in a loop without a `stage` keeps them all until it ends.

### An address for a provider

A provider that answers later, a video rendered or a payment settled, calls back an address rather than the daemon's API. `url()` gives an inbox an address of its own, which the world calls without the daemon's token: the address is the secret.

```qoqi
struct Rendered { job: String; video: String; }

struct Clip {
    prompt: String;
    rendered: Inbox<Rendered> = flow.inbox<Rendered>(1);
}

impl Flow<String> for Clip {
    fn run() -> String {
        let callback = self.rendered.url(1, 2.days());
        let job = render(self.prompt, callback);   // a step: the provider is given the address

        let done = wait match {
            case let r = self.rendered.receive(): r;
            case time.after(2.days()): null;
        };
        ...
    }
}
```

The provider sends `POST https://flows.example.com/hooks/<token>` with the message as its JSON body, read against the inbox's type as a message sent with `qoqi send` is. The daemon keeps it in the store and answers `202` at once; the instance wakes and takes it, after a restart of the daemon too. The token is 32 bytes drawn at random, kept in the store with the instance and the inbox it leads to.

*   `url(calls, lasts)`: how many calls the address takes in all, `0` (the default) for any number, and how long it takes them, `null` for as long as the instance lives. An address past either answers `410`; one whose instance has ended, `404`. A call sent twice with the same `Idempotency-Key` or `Webhook-Id` header is one message.
*   An inbox has one address: `url()` asked again gives the same, with what it was given the first time. The inbox still takes messages sent through the API.
*   The address starts with the daemon's address from outside, `qoqi serve --public-url https://flows.example.com` (or `QOQI_PUBLIC_URL`) behind a proxy; its own address otherwise. `GET /api/instances/{id}` shows the addresses an instance gave, under `hooks`.

A provider that signs its calls is checked by the flow, from the request as it came: an `Inbox<Request>` takes it whole, its headers (names in lower case), its query and its body as text.

```qoqi
struct Payment {
    events: Inbox<Request> = flow.inbox<Request>(4);
}

let request = wait self.events.receive();
if request.header("X-Signature") != hash.hmacSha256(secret, request.body) {
    // not the provider's: wait for the next one
}
let event = json.parse(request.body);
```

See [`POST /hooks/{token}`](../reference/http-api.md#post-hookstoken) for every answer, and [testing flows](../guides/testing-flows.md#driving-a-trial) for a trial calling an address.

## The first of several

`wait match` waits for whichever of its cases comes first:

```qoqi
let answer = wait match {
    case let a = self.answers.receive(): a;
    case time.after(2.days()): null;
    case let reason = flow.cancelled(): { return Decision.Withdrawn(reason); }
};
```

*   `case let x = w:` takes what `w` gives and names it.
*   `case w is P:` takes what fits the pattern `P`, as a `match` case does.
*   `case w:` takes what `w` gives, unnamed.

The first that happens is the only one taken; the others are given up. A `wait match` gives a value, as any `match` does, or each case has a block, which may `return`. The cases on one inbox, together, must take every value it can carry, as the cases of a `match` must.

`match wait x { ... }` is different: it waits for `x` alone, then matches what came.

## Several things at once

A flow may run tasks, as any program does: `task.start`, `wait task.all(...)`, `wait task.map(items, work)`. Tasks take turns: one runs at a time, and they change hands only where they `wait` or call a step. So the instance can always be written at a moment when nothing is half changed.

```qoqi
let receipts = (wait task.map(invoices, invoice -> charge(invoice)))?;
```

Twenty tasks that each reach a step cost one write of the instance, not twenty: the daemon runs every task that can go on, writes once, then lets the steps' requests leave.

When every task of an instance waits for another task of it, and nothing from outside can wake any of them, nothing ever will: the instance stops (`R0009`) instead of sleeping for good.

See also [tasks](../reference/language/tasks.md), in the language reference.
