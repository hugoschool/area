# Built-in workflow services

These first-party services form the workflow primitives that do not require an
external provider account: `webhook`, `timer`, `rss` and the `core` condition
service.

The workflow engine, model and API are described in
[workflows/README.md](./README.md). External integrations are documented in the
[provider pages](../providers/README.md), and provider event delivery is
described in [provider-events.md](./provider-events.md).

## Capability summary

| Service | Kind | Name | Publishes |
| --- | --- | --- | --- |
| `webhook` | action | `received` | `body`, `headers`, `query`, `received_at` |
| `webhook` | reaction | `request` | `status_code`, `response_body`, `response_headers`, `request_url` |
| `timer` | action | `every` | `scheduled_at`, `interval_seconds` |
| `timer` | action | `cron` | `scheduled_at`, `cron_expression` |
| `timer` | reaction | `wait` | `waited_seconds`, `resumed_at` |
| `rss` | action | `new_item` | `id`, `title`, `link`, `description`, `content`, `author`, `published_at`, `feed_title` |
| `core` | condition | `equals`, `not_equals`, `contains`, `starts_with`, `ends_with`, `exists`, `greater_than`, `less_than` | `result` |

The authoritative runtime catalogue is available at `GET /catalog`.

## Webhook

### Trigger: `webhook.received`

Starts the workflow when an HTTP POST arrives at the generated workflow webhook
URL (`POST /webhooks/:token`). It has no parameters and publishes:

- `body`: JSON request body;
- `headers`: request headers;
- `query`: query-string values;
- `received_at`: reception timestamp.

Sensitive request headers (`Authorization`, `Proxy-Authorization`, `Cookie`,
`Set-Cookie`, `X-Api-Key`, `X-Auth-Token`) and query parameters (`token`,
`access_token`, `api_key`, `apikey`, `key`, `secret`, `password`, `signature`,
`sig`) are omitted from the persisted payload.

### Reaction: `webhook.request`

Sends an HTTP request to a static `http`/`https` URL. Parameters are `method`
(one of GET, POST, PUT, PATCH or DELETE; default POST), `url`, optional
`headers` (JSON object) and optional `body` (text). It publishes `status_code`,
`response_body` (limited to 64 KiB), `response_headers` and `request_url`.

The `url` cannot contain `{{ }}` references. Outbound requests are refused
when the target resolves to a loopback, private, link-local or otherwise
non-public address, and redirects are re-checked through the same guard.

## Timer

### Triggers

- `timer.every` requires `interval_seconds`, defaulting to 300, between `10` and
  `604800` seconds. It publishes `scheduled_at` and `interval_seconds`.
- `timer.cron` requires a five-field `cron_expression`
  (`minute hour day-of-month month day-of-week`) evaluated in UTC, default
  `0 * * * *`. It supports lists, ranges, steps, month and weekday names, `7`
  as Sunday, and the `@hourly`, `@daily`, `@weekly`, `@monthly` and `@yearly`
  macros. Malformed expressions or expressions that never match a date are
  rejected during validation. It publishes `scheduled_at` and
  `cron_expression`.

### Reaction: `timer.wait`

Waits for `seconds` before continuing (`0.1` to `120` seconds, default `1`). It
honors context cancellation and fails its step if the step or run is cancelled
while waiting. It publishes `waited_seconds` and `resumed_at`.

## RSS

### Trigger: `rss.new_item`

Polls an RSS 2.0 or Atom feed on `interval_seconds` (required, default 300,
between `10` and `604800`) at a static `http(s)` `url`. It publishes `id`,
`title`, `link`, `description`, `content`, `author`, `published_at` and
`feed_title`.

Feed requests use the connector runtime's guarded outbound HTTP client (SSRF
checks, timeout, 1 MiB response limit and non-2xx rejection). The first
successful poll records the current feed items as a baseline and emits nothing,
so enabling a workflow does not replay existing entries. Every later poll emits
one run per new item (oldest listed item first), using the item's RSS `guid`,
Atom `id`, link or a stable hash as its identifier and
`rss:<trigger-node>:<item-id>` as the event key. `workflow_trigger_states.cursor`
stores the feed URL, interval, initialization flag and the seen item
identifiers (bounded to the most recent 1000), so an item is not emitted twice.
Fetch, parse and non-2xx failures are logged and retried at the next interval
without marking items seen. Changing the feed URL resets the baseline; disabling
or deleting the workflow removes its RSS trigger state and enabling starts a new
baseline. RSS states are tagged in the cursor and ignored by the timer
scheduler.

## Event identity and deduplication

- **Webhook**: the `X-AREA-Event-ID` header is used as the event key when
  provided. Otherwise the server hashes the JSON body. A repeat with the same
  key is acknowledged with `202` and `duplicate: true`, and no run is created.
- **Timer**: the event key is built from the trigger node and the scheduled
  slot. `workflow_trigger_states.next_run_at` stores the next slot for both
  `every` and `cron` triggers. After a restart the stored missed slot triggers
  once; missed intervals or cron occurrences are not replayed. When a due cron
  slot fires, its next slot is computed after the current time.
- **RSS**: each new item uses `rss:<trigger-node>:<item-id>`; the cursor stores
  the seen identifiers so duplicates are not emitted again.

Event keys are kept for seven days and finished run history for thirty days;
see the [workflow engine](README.md#event-identity-and-deduplication) for the
shared deduplication mechanism.

## Core conditions

The `core` service provides conditions that read a value by its `path` (a
literal value reference such as `trigger.body.priority`, not a rendered
template) and publish a boolean `result`:

| Condition | `value` parameter |
| --- | --- |
| `equals`, `not_equals` | JSON value to compare against |
| `contains`, `starts_with`, `ends_with` | String value; `contains` also matches an element of a JSON array |
| `exists` | None; true when the path resolves to a value |
| `greater_than`, `less_than` | Numeric value |

Conditions use a `true` and a `false` outgoing edge as described in the
[workflow model](./README.md#model). A missing path evaluates to false for every
condition, including `not_equals`; `core.exists` explicitly returns false when
the path does not resolve.
