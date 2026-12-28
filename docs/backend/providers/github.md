# GitHub provider

GitHub is an OAuth 2.0 provider used for external login, account linking and
GitHub workflow triggers and reactions. For the shared provider platform
(registry, linking flow, token storage and routes), see
[providers/README.md](./README.md). For workflow execution semantics, see
[workflows/README.md](../workflows/README.md).

## Configuration

```sh
OAUTH_GITHUB_CLIENT_ID=""
OAUTH_GITHUB_CLIENT_SECRET=""
# Optional: GitHub Enterprise or local test server
GITHUB_API_BASE_URL="https://api.github.com"
```

Register these callback URLs in the GitHub OAuth application:

```text
<PUBLIC_BASE_URL>/auth/providers/github/callback   # external login
<PUBLIC_BASE_URL>/providers/github/callback        # account linking
```

The provider requests the `read:user`, `repo` and `admin:repo_hook` OAuth
scopes. Workflow triggers need `repo` and `admin:repo_hook` to register
repository webhooks, and reactions need `repo` to create issues and comments.
Accounts linked before `admin:repo_hook` was requested must relink GitHub before
saving GitHub trigger workflows.

GitHub does not implement OIDC; its OAuth 2.0 user API is used to establish the
GitHub identity (numeric user ID). External login creates or refreshes the
matching `oauth_accounts` connection in the same transaction; see
[auth.md](../auth.md) for the generic external-login flow.

## Identity fetcher

`backend/oauth/github.go` is the reference `oauth.Fetcher` implementation.
`GitHubFetcher.Fetch` builds an authenticated client, calls `GET /user`,
applies a timeout and a response size limit, and maps the JSON into an
`oauth.Profile`. `ID` and `Username` must be non-empty. `GITHUB_API_BASE_URL`
overrides the API base URL for a GitHub Enterprise instance or tests; it
defaults to `https://api.github.com`.

## Workflow capabilities

GitHub capabilities require a linked GitHub account (`RequiresAccount: true`)
and a configured `github` provider. `PUBLIC_BASE_URL` must be set so repository
webhooks can point at the public API route.

| Kind | Name | Publishes |
| --- | --- | --- |
| action | `new_issue` | `repo`, `event`, `issue`, `issue_id`, `issue_number`, `issue_title`, `issue_body`, `issue_url`, `issue_author`, `created_at` |
| action | `new_pr` | `repo`, `event`, `pull_request`, `pr_id`, `pr_number`, `pr_title`, `pr_body`, `pr_url`, `pr_author`, `head_branch`, `base_branch`, `created_at` |
| action | `push` | `repo`, `event`, `branch`, `sha`, `commit`, `message`, `author`, `url`, `created_at` |
| reaction | `create_issue` | `issue_id`, `issue_number`, `issue_url`, `title` |
| reaction | `add_comment` | `comment_id`, `comment_url` |

### Parameters

- `new_issue`, `new_pr`: `repo` (`owner/name`) required.
- `push`: `repo` required and `branch` required.
- `create_issue`: `repo`, `title` required; `body` optional.
- `add_comment`: `repo`, `issue_number` and `body` required. `issue_number` is a
  string parameter so it can reference a numeric key such as
  `{{ trigger.issue_number }}`; the handler validates a positive integer.

### Webhooks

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
  - `issues` with action `opened` → `new_issue` fields;
  - `pull_request` with action `opened` → `new_pr` fields;
  - `push` to a matching `refs/heads/<branch>` → one event per commit.
- The payload repository and branch must match the trigger parameters.
  Workflow event-key deduplication prevents a replay from creating a second run.

### Event identity and deduplication

GitHub webhook deliveries are verified with `X-Hub-Signature-256` and normalized
into stable event keys:

- issue: `github:issue:<repo>:<id>`;
- pull request: `github:pr:<repo>:<id>`;
- push: `github:push:<repo>:<branch>:<sha>`.

Redelivered events are acknowledged without creating a second run. Event keys
are kept for seven days. See
[workflows/README.md](../workflows/README.md#event-identity-and-deduplication)
for the engine-level deduplication rules.

### Security and failure behavior

- The GitHub API client uses bounded responses, request timeouts and the
  connector runtime's guarded outbound HTTP client. Repository webhook failures
  surface to the workflow mutation instead of leaving an enabled workflow
  unregistered.
- Reactions return provider errors as reaction errors. The account token is
  resolved server-side from the user's linked GitHub account and is never written
  to run payloads, step outputs or errors. The webhook token and secret are
  stored server-side in `workflow_provider_webhooks` and are never returned by
  the API or logs. Like OAuth tokens, they are not encrypted at rest yet pending
  `SEC-CRYPTO` (#48).
