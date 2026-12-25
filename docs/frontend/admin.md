# Administration area (web client)

The web client exposes the administration area only to users whose
`/users/me` response carries the `admin` role. The profile page shows an
"Administration" link for those users. Opening `/admin` without a token
redirects to `/login`; a signed-in normal user is refused with an
"Administrator access required." message and no administration request is
sent.

## Pages

| Path | Purpose |
| --- | --- |
| `/admin` | List users and services, disable or re-enable them, and read the audit log |
| `/admin/users/:id` | Inspect one user, their linked provider identities and workflows |
| `/admin/users/:id/workflows/:workflowId` | Inspect a workflow graph (nodes, connections, branches) and its execution records |
| `/admin/users/:id/workflows/:workflowId/runs/:runId` | Inspect one execution record and its steps |

The pages call the protected `/admin` endpoints described in
[the administration API documentation](../backend/admin.md). Linked provider
identities never include third-party tokens, and workflow views use the
sanitized administrator response.

## Audit trail

The administration dashboard lists audit entries returned by
`GET /admin/audit-logs`. Every row shows the action time (in the active locale
and in a machine-readable `<time datetime>` element), the actor username and
user ID, the action, the target (user targets link to the user detail page)
and any details. Disabling or enabling a user or service reloads the audit
log after the change is saved, so the resulting `user.disable`,
`user.enable`, `service.disable` or `service.enable` entry appears
immediately. The log can also be refreshed manually.

## Execution records

Administration pages do not store or render a separate copy of execution
records. The workflow page links each record to its own route, and both the
owner workflow view and the administrator workflow/run views share the same
`RunHistory`/`RunDetails` components. The administrator pages read the same
records through
`GET /admin/users/:id/workflows/:workflowId/runs` and
`GET /admin/users/:id/workflows/:workflowId/runs/:runId`, which return the
workflow's existing run history.

## Tests

The frontend test suite covers the administrator API mappings, role guard,
user and service toggles, audit rendering with actor and time, sanitized user
and workflow inspection, execution record links, and error/401 handling. Run
it from `frontend/` with `pnpm test`.
