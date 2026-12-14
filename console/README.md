# The console of qoqi serve

The pages `qoqi serve` shows at its address: what each instance is doing, read as code; starting one from a form made from the types of its flow; cancelling one, with what it will do first; writing a program, checking and deploying it; a year of activity. See [running in production](../docs/guides/production.md#the-console).

```text
src/
  app/        the router and the frame of the pages (shell.tsx)
  auth/       setting up, signing in, who is there
  features/   one folder a section: overview, flows, instances, activity,
              editor (CodeMirror, loaded when opened), deployments, settings
  components/ what the sections share; ui/ is the AppSwite kit
  lib/        the API, its queries, the stream of events, the types
```

It is a React app built with the AppSwite kit (Radix, Tailwind, OKLCH tokens), and everything it shows comes from the daemon's API.

```text
$ make all              # the console, then qoqi with it
$ make console          # tests, then builds into internal/flowd/console, which qoqi embeds
$ make console-check    # typechecks and tests, builds nothing
$ make console-dev      # serves it from here, with /api sent to a daemon on 127.0.0.1:7070
```

With `make console-dev`, open `http://localhost:5173` and sign in (`admin`, `admin` the first time). `QOQI_FLOW=http://127.0.0.1:7071 npm run dev` for a daemon elsewhere.

## Find an execution

Open **Executions** or use the global search with `/` or `⌘K` / `Ctrl+K`. Select several states to match any of them. Other filters narrow that selection. **Inbox** matches a waiting flow listening to a message, including webhooks. It does not imply human approval.

The search box on Executions supports these queries.

- `flow:Expense status:waiting after:24h` finds recent waits.
- `stage:asking retries:>1` finds executions at this stage with at least two retries.
- `field:author=lin` matches an exact top-level scalar input. Use the field filter for values containing spaces.
- `expense:1042` searches text. For an exact match use `instance:expense:1042`.
- `parent:order:4`, `version:38d0ab33` and `inbox:pending` narrow the list further.

Choose **Views** to save filters and sort order for your account. Shared URLs contain the search terms. Keep sensitive values out of URLs and saved views. A row opens a preview and its ID opens the full execution. Use **Pause** on the first page to hold the list still. Older pages stay in place until refreshed. The selection supports copying IDs and links for the current page.

**Event log** shows recorded events in reverse chronological order. Choose **Output** for printed lines. The **Timeline** tab scopes history to one execution and its birth. See the [HTTP API](../docs/reference/http-api.md#console-queries) for storage and timing details.
