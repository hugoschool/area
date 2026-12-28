# Provider event triggers and outbox

Provider push events that do not arrive through the HTTP provider webhook
endpoint use the generic `TriggerEvent` action trigger type (`"event"` in the
catalogue). The engine itself has no provider-specific switch: connectors
register five small abstractions on the workflow catalogue.

For provider setup and capabilities, see the provider pages:
[GitHub](../providers/github.md), [Google](../providers/google.md) and
[Discord](../providers/discord.md). The workflow model and execution engine are
described in [workflows/README.md](./README.md).

## Catalogue hooks

- `ActionEventHandler` (`RegisterActionEventHandler`) is attached to an
  `TriggerEvent` action. When an event arrives, the workflow service calls
  `Match` with the workflow's trigger node and the provider event. The handler
  filters against the node parameters, normalizes IDs/payloads and returns an
  `EventKey` plus the published payload. Returning no matches ignores the event.
- `ProviderNodeValidator` (`RegisterProviderNodeValidator`) is called for every
  saved node of that service. Disabled drafts validate static parameters only;
  enabled workflows also perform remote/account checks (for Discord, channel
  existence and linked-user guild access). The service calls it during
  create/replace/enable/sync, so validation failures roll back the mutation.
- `ProviderEventSource` (`RegisterProviderEventSource`) is a long-lived event
  stream with `Provider()`, `Configured()` and `Run(ctx, dispatch)`. On
  `Service.Start`, each configured source runs under the existing PostgreSQL
  advisory leader lock keyed by `area:leader:events:<provider>` so only one
  replica connects. The service periodically checks the lock connection, cancels
  and closes the source on lock loss or shutdown, releases the lock, and retries.
  The source owns reconnects; for Discord, disgo's Gateway handles
  identify/heartbeat/resume/reconnect and the source closes it cleanly on
  cancellation. The workflow lock-slot pool reserve accounts for the fixed
  leader loops, every configured event source leader connection, and query
  connections; the effective minimum pool size is
  `4 + configured event sources` (two fixed leader loops, one workflow lock, one
  query connection, plus one long-lived leader per source). If the configured
  pool has no room left for workflow locks, lock acquisition fails fast instead
  of deadlocking the pool. `Options.Sync` mode does not start sources and does
  not reserve event-source connections.
- `AccountTokenRefresher` (`RegisterAccountTokenRefresher`) is an optional
  per-service hook used during engine account resolution. When registered, it
  resolves a usable token for `RequiresAccount` reactions and may refresh and
  persist an expired OAuth token before the handler runs. Providers without a
  refresher keep the existing behavior of rejecting expired stored tokens.
- `AccountUnlinkHook` (`RegisterAccountUnlinkHook`) is an optional per-service
  hook called after `DELETE /users/me/providers/:provider` removes an account,
  so providers can invalidate per-user local caches (Discord clears cached guild
  membership results).

Events may optionally target one user (`ProviderEvent.UserID`) and source
account (`ProviderEvent.AccountID`). Targeted events are persisted with
`target_user_id` and `target_account_id` in `workflow_provider_event_outbox`
and are dispatched only to enabled workflows owned by that user while the
matching OAuth account still exists; unlink deletes pending events through the
account foreign key. Untargeted events keep the existing fan-out and validation
behaviour. Account-private pollers such as Google use targeting, and store
opaque per-account pagination/sync state in `workflow_provider_cursors`
(deleted with the OAuth account and reset when no enabled workflow subscribes
to that resource). Polling cursors advance only after events are durably
enqueued; replays are absorbed by event key deduplication.

## Event ingestion and the durable outbox

Sources hand events to `Service.EnqueueProviderEvent`, which performs a fast
single-row insert into the PostgreSQL outbox (`workflow_provider_event_outbox`)
instead of dispatching workflows inline. The Discord Gateway source decouples
the disgo event handler from that insert with a dedicated bounded async writer:
one fixed writer goroutine and a 256-event queue per connected source. The
handler performs a non-blocking enqueue only; the writer calls
`Service.EnqueueProviderEvent` with a 5-second per-insert timeout and retries
failed inserts with exponential backoff capped at 5 seconds. Once an insert
commits, the event is durable in PostgreSQL and survives restarts. Once accepted
by the in-memory writer, an event is retried until it is inserted while the
process remains running. Under a sustained database outage the bounded queue
fills: new events are rejected with explicit queue overflow logs and counters
while accepted events remain bounded by the queue size; shutdown drains accepted
events for up to 5 seconds before canceling the insert and logging dropped-buffer
counters. A process crash or forced shutdown can lose events that were accepted
into the in-memory writer queue but not yet inserted. There are no unbounded
goroutines or queues; insert failures, overflow drops, shutdown drops, persisted
and accepted totals are logged explicitly.

## Outbox workers, leases and retries

A separate outbox worker loop (one per replica) claims rows with leases using
`FOR UPDATE SKIP LOCKED` and renews the whole claimed batch every lease/3 (10s
for the default 30s lease) while dispatching, so slow workflow dispatch or
earlier rows in a batch do not let leases expire. Renewal stops when dispatch
finishes or shuts down; a renewal error or lost ownership cancels the current
dispatch and releases unprocessed rows with a detached bounded cleanup context.
Successful dispatch deletes the row only when `claimed_by` still matches the
worker. Failures retain a bounded `last_error`, increment `attempts`, and retry
with exponential backoff capped at 5 minutes. There is no separate dead-letter
table or maximum-attempt cutoff: failed events continue retrying at the capped
backoff until the 7-day event retention purge deletes them (with an explicit log
line); expired leases are recovered after crashes or shutdown. The schema
enforces non-empty service/event names, non-negative attempts, and consistent
claim/lease ownership pairs, and indexes both claim scheduling and `created_at`
retention purges.

## Dispatch, validation and deduplication

`Service.DispatchProviderEvent` is the generic entry point. It loads enabled
workflows whose action trigger uses the event's service, reloads each graph,
invokes the registered handler, and checks whether each returned event key is
already present in `workflow_event_keys` **before** running any remote provider
validation or `ProviderNodeValidator` (with `Enabled: true`). Only new events are
validated and then triggered through `triggerGraph` deduplication. Permanent
skips (disabled/deleted workflows, unmatched events, duplicate event keys, and
`ValidationError` validation denials) are ignored; transient graph-load,
match/validation operational errors and `triggerGraph` failures are aggregated
and returned to the outbox so the row retries with backoff. Retries are safe
because `workflow_event_keys` deduplicates already-created runs. There is no
per-workflow external registration, so enabling a workflow takes effect on the
next event and disabling/deleting it stops dispatch immediately. Compensating
rollback operations after a failed workflow sync use a detached bounded context
so a canceled HTTP request cannot leave partial mutations or stale provider
state.

Provider event delivery retries are independent of reaction execution retries:
the outbox retries dispatch of provider events, while a failed reaction still
marks its step and run as failed without automatic retry (see
[workflows/README.md](./README.md#failure-semantics)).
