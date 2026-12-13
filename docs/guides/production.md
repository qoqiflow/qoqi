# Running in production

```console
$ export QOQI_PATH=/var/lib/qoqi
$ qoqi serve --store postgres://flows:secret@db/flows --listen 127.0.0.1:7070 --hosts flows.example.com --public-url https://flows.example.com --workers 8
```

and from a laptop, or a CI job:

```console
$ export QOQI_URL=https://flows.example.com QOQI_TOKEN=...   # the daemon's $QOQI_PATH/token
$ qoqi deploy shop/
```

## Its home

The daemon keeps its files in `QOQI_PATH`, `~/.qoqi` by default: the store when it is SQLite (`flows.db`), `daemon.json` and `token` for the commands, readable by its user alone, and `logs/` (`daemon.log`, what it says; `flows.log`, what the flows print). See [the home](../reference/cli.md#the-home-qoqi_path).

## The store

| `--store`, `QOQI_STORE` | |
|-----------|--|
| `$QOQI_PATH/flows.db`, `sqlite:path` | A SQLite file: one machine, no server to run. The default |
| `postgres://user:pass@host/db` | PostgreSQL |
| `mysql://user:pass@host/db` | MySQL |

Each program has its own tables, named after it. The bytecode of every version deployed is kept in the store, for as long as an instance runs it.

## Several daemons

On PostgreSQL or MySQL, daemons on several machines share one store. An instance is held by one daemon at a time, under a **lease** of 30 seconds, renewed while it runs; when a daemon dies, its instances are taken up by another once their leases run out. Each daemon follows what the others deploy.

On one machine, one daemon runs from a home: a second one is refused. Each daemon of a shared store has a home of its own.

## Workers

`--workers N` is how many instances run side by side, one per goroutine; the number of processors by default. Each instance still runs its own tasks one at a time.

## Deploying

```console
$ qoqi deploy shop/              # every program of the folder that has flows, with its modules
$ qoqi deploy shop/ --dry        # what it would do
$ qoqi versions
$ qoqi diff shop
```

A deploy is served at once, with no restart: what runs ends its turn, instances that wait move to it at once when it would have done what they did, and the others at their next stage; the deploy says which stay, and why ([versions](../concepts/versioning.md)). `--dry` says it before. Commit the `flow.lock` it writes. `qoqi deploy shop/ --watch` deploys again on every save, for development.

## Upgrading qoqi when the format of programs changes

The store keeps each version deployed as the qoqi that compiled it wrote it: its IR, in format `qoqi.ir/1`, since v0.4.0, and bytecode before. A qoqi reads one format: when a release changes it, as v0.4.0 did, the programs deployed before are deployed again with the new qoqi. Nothing of their instances is lost on the way.

1.  Stop the daemon.
2.  Install the new `qoqi`, on the machine of the daemon and on those that deploy.
3.  Start the daemon. It serves the programs it reads, and holds each of the others, saying so in its journal, `logs/daemon.log`:

    ```text
    qoqi: main was deployed as bytecode, which this qoqi does not read: deploy it again (qoqi deploy); its 96 instances alive wait until then, and nothing of theirs is lost
    ```

    The instances of a program held are **set aside**: neither run nor failed, they keep what they did and wait. `qoqi ls`, `qoqi show` and the console show each as `aside`, with why. Meanwhile, a message sent to one of them is refused, with why, and a provider that calls the address of one of its inboxes is answered `503`, to call again later.

4.  For each program held, from its source, with the new qoqi:

    ```console
    $ qoqi deploy main.qi --dry
    main would be deployed, version 30134db7: 95 instances would move to it, 1 would stay aside
      conversation:2f1c would move to it
      ...
      sweeper:daily (Sweeper, version 37a0b044): played again from stage sweeping, the newest version asks a step for something else (F0102)
    $ qoqi deploy main.qi
    ```

    Each instance set aside is played again from its last stage in the version deployed, as at any deploy ([versions](../concepts/versioning.md)), against the stages the `flow.lock` of the version before keeps, since the program it ran cannot be read; one that has passed no stage, from its start. Each that the new version does as it did moves to it and goes on. One that it would not, a step asked for something else (`F0102`) or a message not taken again, stays aside and says why; a later deploy that does as it did takes it up. An instance that stays never makes a deploy fail; a version that changes a stage with no migrate fn is refused while instances are there, as at any deploy.

5.  Check with `qoqi ls`: no instance is `aside` any more.

## Instances that need a person

```console
$ qoqi ls --status stopped
$ qoqi show order:4412
$ qoqi resume order:4412           # what it would do
$ qoqi resume order:4412 --go
```

See [stopped instances](../concepts/failures.md#stopped-instances).

## The console

The console is at the daemon's address; `qoqi ui` opens it in a browser. It shows each instance as code, at the line it is at, with its variables and what its steps returned; starts instances from a form made from the flow's types; sends messages, cancels, resumes. Its editor writes programs, checks them as they are typed, runs their tests, tries their flows in memory with a clock moved by hand, and deploys them; its activity pages show a year of what the flows did, day by day. It is served by the daemon at its own address, built into `qoqi`.

It starts with one user, `admin`, password `admin`, changed at the first sign in before anything else can be done: sign in at once on a daemon reachable by others. People sign in with a name and a password; each can do everything. See [`qoqi users`](../reference/cli.md#qoqi-users).

## Measures and OpenTelemetry

What the steps note with `flow.measure(name, amount, unit, attributes)`, the tokens and dollars of the models of `std.llm` among them, is kept in the store, in the transaction of the step: a step run again counts once. The console's **Measures** page shows each one day by day and by its attributes; `flow.total(name, Per.Day)` adds one up, for a budget.

The daemon sends them to an OpenTelemetry collector when OpenTelemetry's own variables say where, as OTLP over HTTP, in JSON:

```text
$ export OTEL_EXPORTER_OTLP_ENDPOINT=http://collector:4318     # or OTEL_EXPORTER_OTLP_METRICS_ENDPOINT, whole
$ export OTEL_EXPORTER_OTLP_HEADERS=api-key=...                 # optional
$ export OTEL_SERVICE_NAME=shop                                 # qoqi unless said
$ export OTEL_METRIC_EXPORT_INTERVAL=60000                      # in milliseconds
$ qoqi serve
```

Each measure is a sum, its unit the one given (`USD`, `{token}`, `ms`), a data point for each set of attributes, of what was noted since the last send (delta temporality). What was noted before the daemon started is not sent; a send that fails is tried again with the next.

## Security

*   The daemon listens on `127.0.0.1` by default, and answers only to its own host names and those of `--hosts`: put it behind your own proxy, with TLS, to reach it from elsewhere.
*   Every request of the API carries the token, or a person's session: a cookie `HttpOnly` and `SameSite=Strict`, `Secure` behind TLS (the daemon reads `X-Forwarded-Proto` of a proxy). Passwords are kept as PBKDF2-SHA512; guessing is slowed down.
*   The token is for the commands and the programs: the console never asks for it, nor is it given one.
*   The addresses inboxes give with `url()`, `/hooks/<token>`, are called without the token and by any host name: their token, drawn at random, is their secret. They start with `--public-url`, the address the proxy gives the daemon. A proxy that serves only `/hooks/` to the internet, and the API to your own network, keeps the API out of reach.
*   Requests to applications are signed with each queue's secret, and checked by the SDKs; keep the secrets in the environment (`"secret": "env:SHOP_SECRET"`).
*   What a flow is given and what its steps return is written in the store as JSON. Do not give a flow what must not be stored.

## Limits

Each instance runs under the limits of any Qoqi program: `--heap-mb` and `--max-depth`, or `heap_mb` and `max_depth` in `qoqi.json`. A step that asks to be run again more than 100 times, or a step by a queue that is uncertain 20 times in a row, stops its instance.
