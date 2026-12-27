# Adding a connector or condition

This guide explains how to extend the workflow catalogue. For the workflow
model, execution and API, see [workflows/README.md](./README.md). Provider
platform details (credentials, account linking, fetchers) are in
[../providers/README.md](../providers/README.md).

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

## Adding a connector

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

- `Trigger` must be one of `workflow.TriggerWebhook`, `workflow.TriggerTimer`,
  `workflow.TriggerRSS` or `workflow.TriggerEvent`.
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
- Provider-event actions use `workflow.TriggerEvent`; register a matching
  `ProviderEventHandler` with `Catalog.RegisterActionEventHandler`, optional
  `ProviderNodeValidator` with `Catalog.RegisterProviderNodeValidator` and a
  long-lived `ProviderEventSource` with `Catalog.RegisterProviderEventSource`.
  Optional `AccountTokenRefresher` (`Catalog.RegisterAccountTokenRefresher`)
  lets a provider refresh expired account tokens before reaction execution, and
  optional `AccountUnlinkHook` (`Catalog.RegisterAccountUnlinkHook`) lets it
  invalidate per-user local caches after account unlink.
  `Service.DispatchProviderEvent` fans events out to enabled workflows and
  deduplicates them through `triggerGraph`, so connectors do not touch the
  engine or register per-workflow external subscriptions. See
  [provider-events.md](./provider-events.md).
- `Publishes` is the contract used by reference validation. Declare every key
  later nodes are allowed to read.
- `RequiresAccount` makes workflow creation require an account for that node's
  service when the workflow is enabled. A node may include an optional
  `account_id`; otherwise the backend resolves the user's linked account for
  that service when the reaction runs. Linked accounts must have a stored access
  token, obtained by completing the OAuth link flow.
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

## Adding a condition instead

Conditions use `ConditionDefinition` and `workflow.ConditionFunc`. Their
`Publishes` contract must include `result`, and a condition node must have one
outgoing `true` edge and one outgoing `false` edge. A condition handler returns
`(bool, error)`.

Adding a connector must not require changes to the engine, validation, routes
or persistence model.
