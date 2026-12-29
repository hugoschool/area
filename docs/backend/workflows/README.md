# Workflows

This document describes the workflow model, the execution engine, the public
API and the semantics that connectors must follow.

Service-specific details live in separate pages:

- [Built-in workflow services](./builtin.md): webhook, timer, RSS and `core`
  conditions.
- [Provider event triggers and outbox](./provider-events.md): event sources,
  provider events, leases, retries and dispatch.
- [Adding a connector](./connectors.md): how to add a service, action, reaction
  or condition.
- Provider pages in [`../providers/`](../providers/README.md): setup and
  capabilities for [GitHub](../providers/github.md),
  [Google](../providers/google.md) and [Discord](../providers/discord.md).

## Backend structure

Environment-backed settings are loaded once through `config.Load` and passed
explicitly to the application. `main` builds the database handle, the provider
registry, the connector runtime and `routes.Dependencies`; handlers and
connectors receive these dependencies instead of reading process-wide state.

Inside `backend/workflow`, `Service` is the public API used by HTTP handlers. It
owns workflow persistence and validation and delegates:

- run queueing, worker execution, leases and pending/stale-run recovery to the
  run `runner` (`runner.go`);
- trigger synchronisation, timer/RSS scheduling and provider webhook lifecycle
  handling to `triggerManager` (`triggers.go`, `rss.go`);
- provider event sources, leader coordination and the durable outbox to the
  event-source and outbox loops (`provider_events.go`,
  `provider_event_outbox.go`; see [provider-events.md](./provider-events.md)).

`connectors.Runtime` owns the database handle, provider registry,
connector-specific settings (GitHub API base URL, Discord API/Gateway URLs and
bot token) and the guarded outbound HTTP client configured once at startup.

## Model

A workflow is owned by one user and contains:

- exactly one **action** node, also called the trigger;
- zero or one **condition** node;
- one or more **reaction** nodes;
- directed edges that link the nodes.

The common-base rules are enforced when a workflow is saved with
`enabled: true`:

- the trigger node ref is always `trigger`;
- the chain is linear until the condition, and each reaction has at most one
  successor;
- a condition has exactly two successors, one edge labelled `true` and one edge
  labelled `false`;
- both branches start with a reaction, are linear and terminate without
  merging;
- there is at most one condition and it cannot be nested;
- every node is reachable from the trigger;
- a workflow with no condition and a single reaction is valid;
- there is no structural maximum on the number of reactions.

Workflows may be stored as drafts with `enabled: false`. Drafts still validate
node kinds, parameters and references. The executable rules above are applied
when the workflow is enabled. Disabled workflows cannot be triggered until they
are enabled.

## Node references and data

Every node has a `ref` that is unique inside the workflow:

- the action is always `trigger`;
- other nodes use an identifier such as `node_2`, `node_3`.

Each capability declares the keys it publishes. Values from earlier nodes are
available through `{{ node_ref.key }}`, for example:

```text
{{ trigger.body.subject }}
{{ node_2.response_body }}
{{ node_3.result }}
```

References are validated when the workflow is saved. A reference is rejected
when:

- it points to a node that is not earlier on the path;
- the node does not exist;
- the first key is not declared by that node type;
- a nested key is used on a scalar published value.

Substitution is data-only: no expressions or functions are evaluated. At
runtime a missing value renders as an empty string; conditions that evaluate a
missing path are false, except `core.exists` which reports false explicitly.
This behaviour is deterministic and is covered by tests.

Trigger payloads are exposed under the trigger node. The available keys depend
on the service; see [builtin.md](./builtin.md) for webhook, timer and RSS
payloads and the provider pages for [GitHub](../providers/github.md),
[Google](../providers/google.md) and [Discord](../providers/discord.md).
Manual runs expose the request body as `body`.

Nodes that need a provider account declare `requires_account`. A user links at
most one account per provider, and a node may optionally carry an `account_id`;
otherwise the backend resolves that service's linked account automatically.
When a node runs, the engine resolves the account's access token
server-side and passes it to reaction handlers through `NodeContext.Account`;
the token is never serialized into runs, steps, API responses or errors.

Because the payload is persisted with the run, sensitive request headers and
query parameters are omitted from webhook payloads. See
[builtin.md](./builtin.md#webhook) for the exact list.

## Capabilities

The capability catalogue lives in `backend/connectors`. The built-in set for
this milestone is:

| Service | Kind | Details |
| --- | --- | --- |
| `webhook` | action, reaction | [builtin.md](./builtin.md#webhook) |
| `timer` | action, reaction | [builtin.md](./builtin.md#timer) |
| `rss` | action | [builtin.md](./builtin.md#rss) |
| `core` | condition | [builtin.md](./builtin.md#core-conditions) |
| `google` | action, reaction | [providers/google.md](../providers/google.md#workflow-capabilities) |
| `github` | action, reaction | [providers/github.md](../providers/github.md#workflow-capabilities) |
| `discord` | action, reaction | [providers/discord.md](../providers/discord.md#workflow-capabilities) |

Each service page lists its actions, reactions and conditions, including
parameter definitions and published keys. `GET /catalog` returns the versioned,
machine-readable description of every service, action, reaction and condition,
including configuration status and authentication requirements
(`requires_account`).

## Execution

A trigger:

1. checks that the workflow is enabled and valid;
2. records the event id and creates a workflow run in one transaction;
3. dispatches the run to the in-process worker queue.

The engine loads the current graph, starts at the action, walks the linear
chain, evaluates the condition once, selects only the matching branch, and
executes the reactions on that branch in order.

Runs are persisted before dispatch. If the service stops while a run is still
queued, it stays `pending` and is dispatched again on the next start or by the
periodic pending-run recovery. Runs interrupted while `running` cannot be safely
replayed and are marked `failed` on restart.

Graph replacement, enable/disable/delete operations and run execution are
serialized across backend replicas with PostgreSQL advisory locks keyed by
workflow ID; see
[the Kubernetes deployment guide](../../deploy/kubernetes.md#replicas-and-background-work).

Every condition and reaction creates a `workflow_run_steps` row with its
snapshotted ref, service, name, status, output and timing. Reaction outputs are
added to the run context so later nodes can reference them.

Runs have a 10-minute time limit and each condition or reaction has a 2-minute
step timeout. Timer-specific interval, cron and `wait` rules are in
[builtin.md](./builtin.md#timer).

Triggers are refused when the workflow owner is disabled or any node in the
workflow depends on a service disabled by an administrator. Creating,
replacing or enabling a workflow that uses a disabled service is rejected, and
provider webhook lifecycle calls are skipped while the provider is disabled.
Pending runs that were persisted before the user or service was disabled fail
when a worker picks them up. See [`../admin.md`](../admin.md).

## Failure semantics

Reaction execution has no automatic retries in this milestone. If a reaction
fails:

- its step is stored with `failed` and the error message;
- the current branch stops;
- the run is marked `failed`;
- because the common-base graph has only one selected branch, the remaining
  nodes of that branch do not execute.

Other runs are independent. Reaction retries, idempotency and dead-letter
handling are tracked by the "Reaction failure" architectural question and remain
out of scope for this engine milestone. Provider event delivery retries are
handled by the outbox described in
[provider-events.md](./provider-events.md#outbox-workers-leases-and-retries).

## Event identity and deduplication

The engine must not treat one occurrence as a new event indefinitely. Every
trigger produces a stable event key stored in `workflow_event_keys` for seven
days; finished run history is kept for thirty days. A repeat with the same key
is ignored and does not create another run.

The key formats and trigger-specific rules are documented with each service:

- generic webhook, timer and RSS triggers:
  [builtin.md](./builtin.md#event-identity-and-deduplication);
- GitHub and Discord triggers: [GitHub](../providers/github.md#event-identity-and-deduplication)
  and [Discord](../providers/discord.md#event-identity-and-deduplication);
- provider event outbox dispatch and validation order:
  [provider-events.md](./provider-events.md#dispatch-validation-and-deduplication).

## API

| Method | Path | Auth | Purpose |
| --- | --- | --- | --- |
| `GET` | `/catalog` | none | Versioned capability discovery |
| `GET` | `/workflows` | bearer | List the user's workflows |
| `POST` | `/workflows` | bearer | Create a workflow and its graph |
| `GET` | `/workflows/:id` | bearer | Read a workflow and its graph |
| `PUT` | `/workflows/:id` | bearer | Replace name, enabled state and graph |
| `PATCH` | `/workflows/:id` | bearer | Rename or enable/disable |
| `DELETE` | `/workflows/:id` | bearer | Delete a workflow |
| `POST` | `/workflows/:id/runs` | bearer | Run once with an optional body |
| `GET` | `/workflows/:id/runs` | bearer | Run history |
| `GET` | `/workflows/:id/runs/:runId` | bearer | One run and its steps |
| `POST` | `/webhooks/:token` | none | Public generic webhook trigger |
| `POST` | `/providers/:provider/webhooks/:token` | Provider-specific | Shared provider webhook ingress |

`POST /providers/:provider/webhooks/:token` is the shared public ingress for
provider-managed webhooks. The `:provider` segment selects the provider
integration and its webhook token. Each provider defines its own registration
lifecycle, authentication and signature verification, payload format, supported
events and error responses. See the provider pages for
[GitHub](../providers/github.md#webhooks) and
[Discord](../providers/discord.md); the generic webhook trigger is described in
[builtin.md](./builtin.md#webhook).

All workflow routes check ownership and return `404` for another user's
workflow.

### Example

```json
{
  "name": "Notify on high-priority webhook",
  "enabled": true,
  "nodes": [
    {
      "ref": "trigger",
      "kind": "action",
      "service": "webhook",
      "name": "received",
      "params": {},
      "position": {"x": 0, "y": 0}
    },
    {
      "ref": "node_2",
      "kind": "condition",
      "service": "core",
      "name": "equals",
      "params": {"path": "trigger.body.priority", "value": "high"},
      "position": {"x": 200, "y": 0}
    },
    {
      "ref": "node_3",
      "kind": "reaction",
      "service": "webhook",
      "name": "request",
      "params": {
        "method": "POST",
        "url": "https://example.com/hook",
        "body": "{\"message\":\"{{ trigger.body.message }}\"}"
      },
      "position": {"x": 400, "y": -80}
    },
    {
      "ref": "node_4",
      "kind": "reaction",
      "service": "webhook",
      "name": "request",
      "params": {
        "method": "POST",
        "url": "https://example.com/ignored",
        "body": "{}"
      },
      "position": {"x": 400, "y": 80}
    }
  ],
  "edges": [
    {"source": "trigger", "target": "node_2"},
    {"source": "node_2", "target": "node_3", "branch": "true"},
    {"source": "node_2", "target": "node_4", "branch": "false"}
  ]
}
```

The response contains the workflow and, for workflows triggered by the built-in
`webhook.received` action, a `webhook_url`. Send a JSON object to that URL to
start the workflow:

```sh
curl -X POST "$WEBHOOK_URL" \
  -H 'Content-Type: application/json' \
  -H 'X-AREA-Event-ID: demo-1' \
  -d '{"priority":"high","message":"hello"}'
```

## Extending workflows

Connector and condition development—including the catalogue contracts,
registration steps and tests—is documented in
[connectors.md](./connectors.md).
