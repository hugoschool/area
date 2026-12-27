# Workflows

This document describes the workflow model, the execution engine, the public
API and the semantics that connectors must follow.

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
  handling to `triggerManager` (`triggers.go`, `rss.go`).

`connectors.Runtime` owns the database handle, provider registry, GitHub API
base URL and guarded outbound HTTP client configured once at startup.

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
- timer `every`: `scheduled_at`, `interval_seconds`;
- timer `cron`: `scheduled_at`, `cron_expression`;
- rss: `id`, `title`, `link`, `description`, `content`, `author`,
  `published_at`, `feed_title`;
- github webhook: issue, pull request and commit fields (see the GitHub
  connector section below);
- manual runs: the request body is exposed as `body`.

Nodes that need a provider account declare `requires_account`; a user links at
most one account per provider, and the backend resolves that service's linked
account automatically. When a node runs, the engine resolves the account's access
token server-side and passes it to reaction handlers through
`NodeContext.Account`; the token is never serialized into runs, steps, API
responses or errors.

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
| `timer` | action | `cron` | `scheduled_at`, `cron_expression` |
| `timer` | reaction | `wait` | `waited_seconds`, `resumed_at` |
| `google` | reaction | `create_event` | `event_id`, `html_link`, `start`, `end` |
| `rss` | action | `new_item` | `id`, `title`, `link`, `description`, `content`, `author`, `published_at`, `feed_title` |
| `github` | action | `new_issue` | `repo`, `event`, `issue`, `issue_id`, `issue_number`, `issue_title`, `issue_body`, `issue_url`, `issue_author`, `created_at` |
| `github` | action | `new_pr` | `repo`, `event`, `pull_request`, `pr_id`, `pr_number`, `pr_title`, `pr_body`, `pr_url`, `pr_author`, `head_branch`, `base_branch`, `created_at` |
| `github` | action | `push` | `repo`, `event`, `branch`, `sha`, `commit`, `message`, `author`, `url`, `created_at` |
| `github` | reaction | `create_issue` | `issue_id`, `issue_number`, `issue_url`, `title` |
| `github` | reaction | `add_comment` | `comment_id`, `comment_url` |
| `core` | condition | `equals`, `not_equals`, `contains`, `starts_with`, `ends_with`, `exists`, `greater_than`, `less_than` | `result` |

`GET /catalog` returns the versioned, machine-readable description of every
service, action, reaction and condition, including parameter definitions,
published keys, authentication requirements (`requires_account`) and
configuration status.

### GitHub connector

GitHub capabilities require a linked GitHub account for the user and the
`github` provider must be configured with the `read:user`, `repo` and
`admin:repo_hook` OAuth scopes. `PUBLIC_BASE_URL` must be set so repository
webhooks can point at the public API route.

Parameters:

- `new_issue`, `new_pr`: `repo` (`owner/name`) required.
- `push`: `repo` required and `branch` required.
- `create_issue`: `repo`, `title` required; `body` optional.
- `add_comment`: `repo`, `issue_number` and `body` required. `issue_number` is a
  string parameter so it can reference a numeric key such as
  `{{ trigger.issue_number }}`; the handler validates a positive integer.

Webhook semantics:

- GitHub trigger actions use `TriggerWebhook` and register an
  `ActionWebhookHandler` plus a repository webhook provisioner with the workflow
  catalogue. No polling or cursor state is used.
- When an enabled GitHub workflow is created or saved, the backend creates a
  repository webhook through the linked GitHub account and stores its token,
  HMAC secret, repository and hook id in `workflow_provider_webhooks`. Disabling a
  workflow deactivates the hook, enabling reactivates it, and changing the
  repository or deleting the workflow removes the old hook.
- GitHub delivers events through the shared provider webhook endpoint at
  `POST /providers/github/webhooks/:token`. The raw request body is verified
  with `X-Hub-Signature-256` using HMAC-SHA256 before parsing;
  malformed payloads are rejected, and ignored events or duplicate deliveries are
  acknowledged without creating runs.
- Supported events and payloads:
  - `issues` with action `opened` → `new_issue` fields, key
    `github:issue:<repo>:<issue_id>`;
  - `pull_request` with action `opened` → `new_pr` fields, key
    `github:pr:<repo>:<pr_id>`;
  - `push` to a matching `refs/heads/<branch>` → one event per commit, key
    `github:push:<repo>:<branch>:<sha>`.
- The payload repository and branch must match the trigger parameters.
  Workflow event-key deduplication prevents a replay from creating a second run.
- The GitHub API client uses bounded responses, request timeouts and the
  connector runtime's guarded outbound HTTP client. Repository webhook failures
  surface to the workflow mutation instead of leaving an enabled workflow
  unregistered.
- Reactions return provider errors as reaction errors. The account token is
  resolved server-side from the user's linked GitHub account and is never written
  to run payloads, step outputs or errors. The webhook secret is stored
  server-side and is never returned by the API or logs.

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

Runs have a 10-minute time limit and each condition or reaction has a 2-minute
step timeout. The `timer` `wait` reaction accepts a delay from 0.1 to 120
seconds (2 minutes), matching the step timeout; it honors context cancellation
and fails its step if the step or run is cancelled while waiting.

Triggers are refused when the workflow owner is disabled or any node in the
workflow depends on a service disabled by an administrator. Creating,
replacing or enabling a workflow that uses a disabled service is rejected, and
provider webhook lifecycle calls are skipped while the provider is disabled.
Pending runs that were persisted before the user or service was disabled fail
when a worker picks them up. See [`docs/backend/admin.md`](admin.md).

The `timer` `cron` action accepts standard five-field cron expressions
(`minute hour day-of-month month day-of-week`) evaluated in UTC. It supports
lists, ranges, steps, month and weekday names, `7` as Sunday, and the usual
`@hourly`, `@daily`, `@weekly`, `@monthly` and `@yearly` macros. Expressions
that are malformed or never match a date are rejected during validation. The
`every` action accepts intervals from 10 to 604800 seconds (default 300).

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
  slot. `workflow_trigger_states.next_run_at` stores the next slot for both
  `every` and `cron` triggers. After a restart the stored missed slot triggers
  once; missed intervals or cron occurrences are not replayed. When a due cron
  slot fires, its next slot is computed after the current time.
- **RSS**: the `rss/new_item` action polls a static RSS 2.0 or Atom feed URL on
  its configured `interval_seconds`. Feed requests use the connector runtime's
  guarded outbound HTTP client (SSRF checks, timeout, 1 MiB response limit and
  non-2xx rejection). The first successful poll records the current feed items
  as a baseline and emits nothing, so enabling a workflow does not replay existing
  entries. Every later poll emits one run per new item (oldest listed item
  first), using the item's RSS `guid`, Atom `id`, link or a stable hash as its
  identifier and `rss:<trigger-node>:<item-id>` as the event key.
  `workflow_trigger_states.cursor` stores the feed URL, interval,
  initialization flag and the seen item identifiers (bounded to the most recent
  1000), so an item is not emitted twice. Fetch, parse and non-2xx failures are
  logged and retried at the next interval without marking items seen. Changing
  the feed URL resets the baseline; disabling or deleting the workflow removes
  its RSS trigger state and enabling starts a new baseline. RSS states are
  tagged in the cursor and ignored by the timer scheduler.
- **GitHub webhooks**: deliveries are verified with `X-Hub-Signature-256` and
  normalized into stable event keys (`github:issue:<repo>:<id>`,
  `github:pr:<repo>:<id>`, `github:push:<repo>:<branch>:<sha>`), so redelivered
  events are acknowledged without creating a second run.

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
events and error responses.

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

Connectors are registered once at startup by `connectors.Register(catalog,
runtime)`. `routes.NewWorkflowService` builds the `connectors.Runtime` from the
loaded `config.Config`, database handle and provider registry, with a guarded
outbound HTTP client configured for the SSRF policy. The engine, validation and
API all read from the same `workflow.Catalog`, so adding a capability does not
require an engine switch statement.

This walkthrough adds a fictional `example` service with:

- an action named `event_received`, triggered by the generic webhook receiver;
- a reaction named `send_message`, which would call the Example API.

The files touched are:

| File | Change |
| --- | --- |
| `backend/providers/builtin.go` | Declare the service in the provider registry. |
| `backend/connectors/example.go` | Declare the action, reaction and reaction handler. |
| `backend/connectors/connectors.go` | Call the new registration function. |
| `backend/connectors/example_test.go` | Cover the definitions and handler. |

### 1. Declare the service

Add the service to `builtins()` in `backend/providers/builtin.go`:

```go
{
    ID:          "example",
    Name:        "Example",
    Description: "Example service used by the connector guide.",
    Auth:        providers.AuthNone,
}
```

Use `AuthOAuth2` instead when users must link an account:

```go
{
    ID:          "example",
    Name:        "Example",
    Description: "Example service used by the connector guide.",
    Auth:        providers.AuthOAuth2,
    OAuth2: &providers.OAuth2Config{
        AuthURL:  "https://example.com/oauth/authorize",
        TokenURL: "https://example.com/oauth/token",
        Scopes:   []string{"messages:write"},
    },
}
```

OAuth credentials are read from `OAUTH_EXAMPLE_CLIENT_ID` and
`OAUTH_EXAMPLE_CLIENT_SECRET`. The service then appears in `GET /providers` and
`GET /catalog`.

### 2. Declare the action and reaction

Create `backend/connectors/example.go`:

```go
package connectors

import (
    "context"
    "fmt"
    "strings"

    "github.com/hugoschool/area/backend/workflow"
)

func registerExample(catalog *workflow.Catalog, runtime *Runtime) error {
    if err := catalog.RegisterAction(workflow.ActionDefinition{
        Service:         "example",
        Name:            "event_received",
        DisplayName:     "Example event received",
        Description:     "Starts when the generic webhook receives an event.",
        Trigger:         workflow.TriggerWebhook,
        Params:          []workflow.Param{},
        RequiresAccount: false,
        Publishes: []workflow.Publish{
            {Key: "body", Type: workflow.PublishObject, Description: "Webhook body."},
            {Key: "headers", Type: workflow.PublishObject, Description: "Webhook headers."},
        },
    }); err != nil {
        return err
    }

    return catalog.RegisterReaction(workflow.ReactionDefinition{
        Service:         "example",
        Name:            "send_message",
        DisplayName:     "Send a message",
        Description:     "Sends a message through the Example API.",
        RequiresAccount: false,
        Params: []workflow.Param{
            {
                Key:      "message",
                Label:    "Message",
                Type:     workflow.ParamText,
                Required: true,
            },
        },
        Publishes: []workflow.Publish{
            {Key: "delivered", Type: workflow.PublishBoolean, Description: "Delivery result."},
            {Key: "message_id", Type: workflow.PublishString, Description: "Provider-side identifier."},
        },
    }, workflow.ReactionFunc(runtime.sendExampleMessage))
}

func (r *Runtime) sendExampleMessage(ctx context.Context, node workflow.NodeContext) (map[string]any, error) {
    message, _ := node.Node.Params["message"].(string)
    if strings.TrimSpace(message) == "" {
        return nil, fmt.Errorf("example: message is required")
    }

    // Replace this block with the real API call. Use r.client for outbound HTTP
    // requests so the configured timeout, size limits and SSRF guard apply.
    _ = ctx

    return map[string]any{
        "delivered":  true,
        "message_id": "example-123",
    }, nil
}
```

Important rules:

- `Trigger` must be one of `workflow.TriggerWebhook`, `workflow.TriggerTimer`
  or `workflow.TriggerRSS`.
- Actions have no execution handler. The trigger type tells the service whether
  to create a webhook token, timer state or RSS polling state. The RSS fetcher
  is injected through `workflow.Options.FeedFetcher` from
  `routes.NewWorkflowService` so `workflow` does not import `connectors`.
- Provider-specific webhook actions register an `ActionWebhookHandler` with
  `Catalog.RegisterActionWebhookHandler` to normalize deliveries, a
  `ProviderWebhookReceiver` with `Catalog.RegisterProviderWebhookReceiver` to
  verify and decode raw provider deliveries, and a `ProviderWebhookLifecycle`
  with `Catalog.RegisterProviderWebhookLifecycle` to manage external webhook
  registration and metadata.
- `Publishes` is the contract used by reference validation. Declare every key
  later nodes are allowed to read.
- `RequiresAccount` makes workflow creation require a linked account for that
  node's service when the workflow is enabled. The node does not select an
  account: a user links at most one account per provider, and the backend
  resolves that linked account when the reaction runs. Linked accounts must have
  a stored access token, obtained by completing the OAuth link flow.
- Reaction parameters are already rendered when the handler runs. References
  such as `{{ trigger.body.message }}` have been resolved.
- Return provider failures as errors. A failed reaction records a failed step
  and stops the selected branch. Never copy account tokens into outputs or
  error messages.

### 3. Register the connector

Update `backend/connectors/connectors.go`:

```go
func Register(catalog *workflow.Catalog, runtime *Runtime) error {
    if err := registerWebhook(catalog, runtime); err != nil {
        return err
    }
    if err := registerTimer(catalog); err != nil {
        return err
    }
    if err := registerExample(catalog, runtime); err != nil {
        return err
    }
    return registerCoreConditions(catalog)
}
```

For webhook and OAuth-backed connectors, no route, engine or persistence change
is required. The new definitions automatically appear in `GET /catalog`.

### 4. Use the new service in a workflow

The API accepts the new action and reaction by their registered service/name
pair:

```json
{
  "name": "Example workflow",
  "enabled": true,
  "nodes": [
    {
      "ref": "trigger",
      "kind": "action",
      "service": "example",
      "name": "event_received",
      "params": {},
      "position": {"x": 0, "y": 0}
    },
    {
      "ref": "reaction",
      "kind": "reaction",
      "service": "example",
      "name": "send_message",
      "params": {
        "message": "New event: {{ trigger.body.message }}"
      },
      "position": {"x": 280, "y": 0}
    }
  ],
  "edges": [
    {"source": "trigger", "target": "reaction"}
  ]
}
```

Because the action uses `TriggerWebhook`, the workflow response includes a
`webhook_url`. Posting to it starts the workflow, and the reaction receives the
rendered message.

The shared `POST /providers/:provider/webhooks/:token` ingress resolves the
`ProviderWebhookReceiver` registered for that provider. The receiver verifies
the delivery according to the provider protocol, decodes its event and payload,
and may return a protocol-specific acknowledgement. The workflow service then
runs the provider's action handler and triggers matching workflows. The generic
`/webhooks/:token` receiver is unauthenticated and does not verify
provider-specific signatures.

### 5. Test the connector

Add a test that registers the definitions:

```go
func TestRegisterExample(t *testing.T) {
    catalog := workflow.NewCatalog()
    if err := registerExample(catalog, NewRuntime(Dependencies{})); err != nil {
        t.Fatalf("register example: %v", err)
    }
    if _, ok := catalog.Action("example", "event_received"); !ok {
        t.Fatal("example action is not registered")
    }
    if _, ok := catalog.Reaction("example", "send_message"); !ok {
        t.Fatal("example reaction is not registered")
    }
}
```

Cover the reaction handler with a table test for success, missing parameters and
provider errors, then run:

```sh
cd backend
go test ./connectors/... ./workflow/...
```

### Adding a condition instead

Conditions use `ConditionDefinition` and `workflow.ConditionFunc`. Their
`Publishes` contract must include `result`, and a condition node must have one
outgoing `true` edge and one outgoing `false` edge. A condition handler returns
`(bool, error)`.

Adding a connector must not require changes to the engine, validation, routes
or persistence model.
