# Administration area

The web client page is documented in
[the frontend administration guide](../frontend/admin.md).

The backend exposes an administration API under `/admin`. Every route requires
a bearer token whose user holds the `admin` role. Requests without a token are
refused with `401`, and authenticated users with the `user` role are refused
with `403`.

## Administrator role

Users have a `role` column (`user` or `admin`). Public registration always
creates a normal `user`; the role cannot be self-assigned and is never read
from environment variables. `GET /users/me` returns the caller's role.

Promote an existing user into an administrator with the `promote-admin` script
from the `backend/` directory:

```sh
./scripts/promote-admin.sh alice
```

The script loads `DATABASE_URL` from the environment or `backend/.env`,
promotes the matching user, and records a system-attributed `user.role_grant`
audit entry in the same transaction. Running it again for an existing
administrator is a no-op, and an unknown username fails without changing
anything.

With the container image built from `backend/Dockerfile`, run the bundled
command in the container:

```sh
docker compose exec backend ./promote-admin alice
```

In Kubernetes, execute the same command in a backend pod:

```sh
kubectl exec -n area deploy/backend -- ./promote-admin alice
```

## API

All routes below are protected by the administrator role.

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/admin/users` | List users with role, disabled state and timestamps |
| `GET` | `/admin/users/:id` | Inspect one user and their linked provider identities |
| `PATCH` | `/admin/users/:id` | Disable or re-enable a user (`{"disabled": true\|false}`); cannot disable yourself or the last active administrator |
| `GET` | `/admin/users/:id/workflows` | List the user's AREA workflows |
| `GET` | `/admin/users/:id/workflows/:workflowId` | Inspect the user's workflow graph |
| `GET` | `/admin/users/:id/workflows/:workflowId/runs` | List the workflow's execution records |
| `GET` | `/admin/users/:id/workflows/:workflowId/runs/:runId` | Inspect one run and its steps |
| `GET` | `/admin/services` | List provider services with configuration and disabled state |
| `GET` | `/admin/services/:service` | Inspect one service |
| `PATCH` | `/admin/services/:service` | Disable or re-enable a service (`{"disabled": true\|false}`) |
| `GET` | `/admin/audit-logs` | List state-changing administrative actions |

`GET /admin/audit-logs` accepts optional `limit` (default 100, capped at 500),
`action`, `target_type` and `target_id` query parameters.

## Inspecting user AREA without third-party tokens

Administrators inspect the same stored workflows and execution records that
owners use; run history and steps are not duplicated. Workflow views returned
by the admin routes omit the generic webhook URL token and redact node
parameters declared secret in the catalogue. User detail combines login
identities from `user_identities` with linked workflow provider accounts from
`oauth_accounts`, selecting only provider, provider user ID/subject and
timestamps. OAuth access tokens, refresh tokens, token types and expiries are
never selected or returned by the administration API.

## Disabled users

Disabling a user:

- prevents new logins through `POST /login` and external provider flows, and
  existing bearer tokens from authenticating;
- blocks OAuth account linking and callbacks for that user;
- stops their workflows from triggering, whether fired by webhook, provider
  webhook, provider event, timer, RSS poll or manual run.

Re-enabling restores authentication and triggering. Existing workflow runs and
audit records are kept.

## Disabled services

Disabling a service (a provider such as `github`, `google`, `discord`, `rss`,
`timer` or `webhook`):

- blocks every workflow that contains a node depending on that service from
  triggering, including triggers, conditions and reactions;
- blocks manual runs, timer scheduling and RSS polling for those workflows;
- rejects creating, replacing or enabling workflows that use the service;
- refuses new OAuth account-linking flows for that service;
- skips provider webhook lifecycle calls while the service is disabled;
- rejects runs that were already persisted as pending when they are picked up.

Re-enabling the service lets the workflows trigger again. The service state is
stored in PostgreSQL (`disabled_services`), so it applies across all replicas.

## Audit log

State-changing administrative actions update the target and append an
`admin_audit_logs` row in the same database transaction. Each entry records the
actor user ID and username snapshot, action, target type and ID, optional
details and creation time:

| Action | Target |
| --- | --- |
| `user.disable` | `user` with the user ID |
| `user.enable` | `user` with the user ID |
| `user.role_grant` | `user` with the user ID; actor is `system`, details carry the source |
| `service.disable` | `service` with the service ID |
| `service.enable` | `service` with the service ID |

Repeated requests that do not change state do not append an audit entry.
Promoting a user with the `promote-admin` script appends a `user.role_grant`
entry with actor user ID `0` and username `system`; its details include the
promoted username, role and `source` (`script:promote-admin`). Running the
script for a user who is already an administrator does not append another
entry.
