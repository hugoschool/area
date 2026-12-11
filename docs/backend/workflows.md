# Workflows

This document describes the workflow model, the execution engine, the public
API and the semantics that connectors must follow.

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

The `url` parameter of the `webhook.request` reaction must be a static
`http`/`https` URL; it cannot contain `{{ }}` references. Outbound requests from
that reaction are refused when the target resolves to a loopback, private,
link-local or otherwise non-public address, and redirects are re-checked through
the same guard.

Trigger payloads are exposed under the trigger node:

- webhook: `body`, `headers`, `query`, `received_at`;
- timer: `scheduled_at`, `interval_seconds`;
- manual runs: the request body is exposed as `body`.

Because the payload is persisted with the run, sensitive request headers
(`Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie`, `X-Api-Key`,
`X-Auth-Token`) and query parameters (`token`, `access_token`, `api_key`,
`apikey`, `key`, `secret`, `password`, `signature`, `sig`) are omitted from
`headers` and `query`.

## Capabilities

The capability catalogue lives in `backend/connectors`. The built-in set for
this milestone is:

| Service | Kind | Name | Publishes |
| --- | --- | --- | --- |
| `webhook` | action | `received` | `body`, `headers`, `query`, `received_at` |
| `webhook` | reaction | `request` | `status_code`, `response_body`, `response_headers`, `request_url` |
| `timer` | action | `every` | `scheduled_at`, `interval_seconds` |
| `core` | condition | `equals`, `not_equals`, `contains`, `starts_with`, `ends_with`, `exists`, `greater_than`, `less_than` | `result` |

`GET /catalog` returns the versioned, machine-readable description of every
service, action, reaction and condition, including parameter definitions,
published keys, authentication requirements and configuration status.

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

Graph replacement is serialized with run execution inside one backend process.
If the API is run as more than one instance, those instances need external
coordination (for example a shared lock) to keep the same guarantee.

Every condition and reaction creates a `workflow_run_steps` row with its
snapshotted ref, service, name, status, output and timing. Reaction outputs are
added to the run context so later nodes can reference them.

## Failure semantics

There are no retries in this milestone. If a reaction fails:

- its step is stored with `failed` and the error message;
- the current branch stops;
- the run is marked `failed`;
- because the common-base graph has only one selected branch, the remaining
  nodes of that branch do not execute.

Other runs are independent. Retries, idempotency and dead-letter handling are
tracked by the "Reaction failure" architectural question and remain out of
scope for this engine milestone.

## Hook identity and deduplication

The engine must not treat one occurrence as a new event indefinitely.

- **Webhook**: the `X-AREA-Event-ID` header is used as the event key when
  provided. Otherwise the server hashes the JSON body. A repeat with the same
  key is acknowledged with `202` and `duplicate: true`, and no run is created.
  Event keys are kept for seven days. Finished run history is kept for thirty
  days.
- **Timer**: the event key is built from the trigger node and the scheduled
  slot. `workflow_trigger_states.next_run_at` stores the next slot. After a
  restart the most recent missed slot triggers once; missed intervals are not
  replayed.
- **RSS**: the trigger-state cursor is designed to store item identifiers so a
  feed item is never emitted twice. The connector itself is tracked separately.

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
| `POST` | `/webhooks/:token` | none | Public webhook trigger |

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

The response contains the workflow and, for webhook triggers, a
`webhook_url`. Send a JSON object to that URL to start the workflow:

```sh
curl -X POST "$WEBHOOK_URL" \
  -H 'Content-Type: application/json' \
  -H 'X-AREA-Event-ID: demo-1' \
  -d '{"priority":"high","message":"hello"}'
```

## Adding a connector

1. Add a declaration in `backend/connectors`.
2. Register the action, reaction or condition on `workflow.Catalog`.
3. Declare every parameter and every published key.
4. Implement `ReactionHandler` or `ConditionHandler`.
5. Add the service to `providers` if it needs authentication or a
   configuration status.
6. Cover the definition and handler with tests.

Adding a connector must not require changes to the engine, validation, routes
or persistence model.
