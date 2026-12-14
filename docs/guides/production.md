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

## One private server with SQLite

The example in `deploy/private/qoqi.service` runs one daemon with two workers on Linux under systemd. It uses local storage in `/var/lib/qoqi` and listens on `127.0.0.1:7070`. Keep that port off the public network. This setup assumes trusted local users, SSH access and no public webhooks. An administrator can deploy steps that run with the service account's permissions.

### Install and sign in

From a source checkout, run `make build` on the server first. If using a prebuilt archive for your OS and architecture, extract it, enter its directory and run `sha256sum -c SHA256SUMS` instead. Run the following commands from that directory. Create the service account once. Choose a unique initial password of at least ten characters and store it in your password manager.

```bash
sudo useradd --system --user-group --home-dir /var/lib/qoqi --shell /usr/sbin/nologin qoqi
sudo install -m 0755 qoqi /usr/local/bin/qoqi
sudo install -m 0755 deploy/private/backup.py /usr/local/bin/qoqi-backup.py
sudo install -m 0644 deploy/private/qoqi.service /etc/systemd/system/qoqi.service
sudo install -d -o root -g qoqi -m 0750 /etc/qoqi
sudo install -o root -g qoqi -m 0640 /dev/null /etc/qoqi/initial-password
sudo -v
read -rs -p 'Initial admin password: ' password
printf '%s\n' "$password" | sudo tee /etc/qoqi/initial-password >/dev/null
unset password
sudo systemctl daemon-reload
sudo systemctl enable --now qoqi
sudo systemctl status qoqi
sudo -u qoqi env QOQI_PATH=/var/lib/qoqi /usr/local/bin/qoqi users ls
```

From your workstation, open a tunnel with `ssh -N -L 127.0.0.1:7070:127.0.0.1:7070 user@server`. Visit `http://127.0.0.1:7070`, sign in as `admin`, change the password, then remove the temporary file with `sudo rm /etc/qoqi/initial-password`. Create separate operator accounts for daily use. The server token grants administrative access.

The unit sets `QOQI_ADMIN_PASSWORD_FILE`. An empty console requires a readable, single-line password in this file. Existing accounts survive restarts without it. If a new, empty database appears unexpectedly after setup, startup fails until the file is provided. Check the storage path before creating any new credentials. Outside this profile, leaving the variable unset preserves the development default.

### Operations and data handling

Use one daemon on a local volume. The shared SQLite connections use WAL and `QOQI_SQLITE_SYNC=FULL`. Keep this setting for production. `NORMAL` trades durability during power loss for faster commits. Measure commit latency on the actual volume. Alert on disk space, failed backups, database errors, dropped observations, and instances stuck in the same stage. Test an upgrade against a private copy first. Duplicate instance names across programs must be reconciled before the daemon starts.

Use `flow.key()` to identify each effect at the receiving service. Save that key and the effect atomically, and return the saved result on a retry. A process may stop after the provider commits and before the daemon records the reply. If the provider cannot deduplicate, keep the operation under manual reconciliation. Test each integration before allowing irreversible effects.

Console sessions end after 30 minutes of inactivity or 14 days in total. Background event streams do not count as activity. Revoking a password or deleting a user closes affected streams. Keep drafts saved before leaving the browser. Recovery of an unconfirmed editor write only lasts for the current page and login.

The console indexes identifiers and status information. To include public scalar inputs explicitly, set `QOQI_SEARCH_FIELDS=city,category` and restart. The setting applies to **every** program. Approved inputs also appear in plain text in the search index. Changing the list invalidates prior copies, and the daemon rebuilds the index from its instances. The original fields, results and program sources remain in the protected store. Keep private values out of names, identifiers, step keys and program output.

The private unit sets `QOQI_TRACE=0` to suppress new `std.trace` events, spans and measurements in both the live feed and the journal. With this setting, new samples from `trace.measure` do not enter console analytics. It still records execution milestones. Existing journal entries expire under the retention policy. An explicit application sink controls its own destination. Set `QOQI_TRACE=1` only after reviewing the payloads and source paths visible to console users.

The unit disables persistent step output with `QOQI_LOG_OUTPUT=0` and `QOQI_JOURNAL_OUTPUT=0`. The latter defaults to off and removes old output entries when the console opens. Setting it to `1` saves output in the console history. Authenticated users can still read live output and the recent in-memory buffer. Earlier log files, database free pages and old backups may still contain data. Protect them and expire them under the same retention policy.

The service prunes console history older than 30 days at startup and hourly. This leaves the business records and the current instance index intact. Monitor the daemon log for `cannot update console history` and `dropped`. History is buffered and can have gaps. Mutation logs identify the account or service token, route, administrative target and response status. Restrict access, collect them separately, and configure rotation for the system journal and daemon log. Retain them only for the approved audit period.

### Back up and restore

Run the following regularly and before upgrades. Pick a frequency based on how many hours of work you can afford to lose. Keep several encrypted copies off the host, monitor backup failures and test recovery with a non-production flow. The script uses Python's [SQLite backup API](https://docs.python.org/3/library/sqlite3.html#sqlite3.Connection.backup) while the service runs. It removes sessions from the copy, checks integrity and refuses to overwrite an existing destination. The backup still contains account hashes and application data. Perform and record a recovery drill after upgrades and at least quarterly.

```bash
sudo install -d -m 0700 /var/backups/qoqi
sudo python3 /usr/local/bin/qoqi-backup.py /var/lib/qoqi/flows.db "/var/backups/qoqi/flows-$(date -u +%Y%m%dT%H%M%SZ).db"
```

The database contains user accounts, sessions, programs, drafts and flow state. Save the binary, unit, environment secrets and any files written by steps separately. A new home generates a new CLI token. Update clients after recovery.

For recovery, stop incoming work and isolate external queues and applications first. Restoring an older snapshot may replay effects that already happened. Reconcile the application records and idempotency keys before reconnecting them. Use the matching binary. Set `snapshot` to a verified backup path and keep the entire old directory with its SQLite side files.

```bash
set -eu
: "${snapshot:?set snapshot to a verified backup first}"
sudo systemctl stop qoqi
old="/var/lib/qoqi.before-$(date -u +%Y%m%dT%H%M%SZ)"
sudo mv -T /var/lib/qoqi "$old"
sudo install -d -o qoqi -g qoqi -m 0700 /var/lib/qoqi
sudo python3 /usr/local/bin/qoqi-backup.py "$snapshot" /var/lib/qoqi/flows.db --restore --accounts-from "$old/flows.db"
sudo chown qoqi:qoqi /var/lib/qoqi/flows.db
```

**Keep the daemon stopped.** The offline restore has discarded old sessions and replaced all snapshot accounts with the current credentials and roles from the trusted database. Check the printed names and roles against the approved list. If the current database is unavailable or untrusted, use `--reset-accounts` in place of `--accounts-from "$old/flows.db"` on a fresh destination. Provision a new initial password file as above. This mode refuses the development default. Recreate approved users individually after the first private sign-in.

Rotate affected secrets, including provider credentials, and check any still-valid callbacks. A clean state directory generates a new CLI token. Do not copy the previous token or daemon address. Verify the deployment and pending work against the recovery point before starting the process, which can run work immediately. Once reviewed, start in isolation, check the accounts, then reconnect applications only after reconciliation.

```bash
sudo systemctl start qoqi
sudo -u qoqi env QOQI_PATH=/var/lib/qoqi /usr/local/bin/qoqi users ls
sudo -u qoqi env QOQI_PATH=/var/lib/qoqi /usr/local/bin/qoqi versions
sudo -u qoqi env QOQI_PATH=/var/lib/qoqi /usr/local/bin/qoqi ls
```

Check waiting instances, stopped steps, disk space and the journal with `sudo journalctl -u qoqi -n 100`. If verification fails, stop the service, move the restored home aside and move the saved directory back before restarting. Keep only one daemon connected to the applications.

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

A deploy is served at once, with no restart: what runs ends its turn, instances that wait move to it at once when it would have done what they did, and the others at their next stage; the deploy says which stay, and why ([versions](../concepts/versioning.md)). `--dry` says it before. The daemon records the version before activating it. History records the migration estimate at that point. The deployment response reports actual moves. Commit the `flow.lock` it writes. `qoqi deploy shop/ --watch` deploys again on every save, for development.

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

The initial account is `admin`. Set `QOQI_ADMIN_PASSWORD_FILE` before first startup to override the default password `admin`. The first sign-in requires a password change. Operators can manage instances. Administrators can also deploy programs and manage accounts. See [`qoqi users`](../reference/cli.md#qoqi-users).

## Measures

What the steps trace with `trace.measure(name, amount, unit, key)`, the tokens and dollars of the models of `std.llm` among them, is kept with the journal of the console, under the program the daemon serves and with the attributes of the context (`trace.withAttributes`): a sample counts once, however many times its step runs. The console's **Measures** page shows each one day by day and by its attributes, for one program or all of them; `trace.total(name, 1.days())` adds up those of its own program, for a budget: two programs each with a budget of `20.usd()` a day spend 20 dollars each. The journal is indexed every few moments, so the daemon also counts what it saw itself since it started, and a total is the larger of the two. `GET /api/measures` gives the same as JSON. With `QOQI_TRACE=0`, nothing is kept, and a total counts only what the daemon saw since it started.

A measure follows OpenTelemetry's metric model: a name (`llm.dollars`), a unit in its notation (`USD`, `{token}`, `ms`), and attributes that tell amounts apart (`{"model": "claude-haiku-5-5"}`). The daemon sends nothing anywhere: each row of the table `console_measures` (`program`, `flow`, `name`, `amount`, `unit`, `attributes` as JSON, `at` in milliseconds) is a data point that a collector or a dashboard of your own can read as it is.

## Security

*   The daemon listens on `127.0.0.1` by default, and answers only to its own host names and those of `--hosts`: put it behind your own proxy, with TLS, to reach it from elsewhere.
*   Every request of the API carries the token, or a person's session: a cookie `HttpOnly` and `SameSite=Strict`, `Secure` behind TLS (the daemon reads `X-Forwarded-Proto` of a proxy). Passwords are kept as PBKDF2-SHA512; guessing is slowed down.
*   The token is for the commands and the programs: the console never asks for it, nor is it given one.
*   The addresses inboxes give with `url()`, `/hooks/<token>`, are called without the token and by any host name: their token, drawn at random, is their secret. They start with `--public-url`, the address the proxy gives the daemon. A proxy that serves only `/hooks/` to the internet, and the API to your own network, keeps the API out of reach.
*   Requests to applications are signed with each queue's secret, and checked by the SDKs; keep the secrets in the environment (`"secret": "env:SHOP_SECRET"`).
*   What a flow is given and what its steps return is written in the store as JSON. Do not give a flow what must not be stored.

## Limits

Each instance runs under the limits of any Qoqi program: `--heap-mb` and `--max-depth`, or `heap_mb` and `max_depth` in `qoqi.json`. A step that asks to be run again more than 100 times, or a step by a queue that is uncertain 20 times in a row, stops its instance.
