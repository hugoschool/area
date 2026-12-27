# MVP - Updated Plan and Analysis of Meaningful Changes

Baseline: [Plan Milestone](https://github.com/hugoschool/area/milestone/1), see [`docs/decisions/`](../decisions/) and [`docs/organization.md`](../organization.md).

## State

| Area                        | State                                                                                                                                                                                                                                                                      |
| --------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Accounts and authentication | Local registration/login with JWT; OAuth providers link to an existing account (identity only, tokens not persisted yet). See [`docs/backend/providers/README.md`](../backend/providers/README.md).                                                                        |
| Workflows                   | Webhook and timer triggers, `core` condition, webhook reaction; validation, persistence, run history, in-process workers, deduplication and SSRF guard. API and `/catalog` exposed; Swagger served at `/docs`. See [`docs/backend/workflows/README.md`](../backend/workflows/README.md). |
| Web client                  | Accounts, profile, provider linking, settings, i18n, runtime backend URL; workflow editor, workflow list, run logs and detail page.                                                                                                                                        |
| Mobile client               | Capacitor Android build; debug APK served by Docker Compose.                                                                                                                                                                                                               |
| Deployment and CI           | Docker Compose for database, backend, frontend and APK server; CI runs lint, format, tests and build; images tagged by SHA/`devel` on `main`; version tag creates a GitHub Release with APK and generated changelog. See [`docs/release/`](../release/).                   |
| Documentation               | Building, architecture, decisions, provider/workflow engine and release guides; OpenAPI specification.                                                                                                                                                                     |

### Selected additional requirements

`SYS-BACKUP` was removed from the selection at MVP, leaving five requirements:

| Requirement       | Progress at MVP                                                                                                                                                                                  |
| ----------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **SYS-RELEASE**   | Advanced: immutable images, tag release with APK and changelog, README badges. Remaining: deploy published images, report version, post-deploy check with rollback, redeploy an earlier release. |
| **SYS-K8S**       | Work has been started, however not pushed in the repository yet and needs to be reviewed.                                                                                                        |
| **SEC-CRYPTO**    | Not started; provider tokens are not persisted yet.                                                                                                                                              |
| **ENG-ADMIN**     | Not started.                                                                                                                                                                                     |
| **ENG-TEMPLATES** | Not started.                                                                                                                                                                                     |
| **SYS-BACKUP**    | Removed from the selection at MVP.                                                                                                                                                               |

Only one of the five selected requirements has observable progress at MVP.

## Written analysis of meaningful changes

1. **Workflow engine uses an in-process worker queue.**

As described during the Plan phase, we chose a modular monolith and
mentioned an external queue worker only as a later option.

Persisting runs in PostgreSQL and processing them inside the backend avoids a separate service,
but graph replacement and runs are serialized only within one process, and reactions have no retries.
Multi-instance deployments will need shared coordination.

2. **OAuth narrowed to account linking.**

Providers no longer log users in; users link accounts explicitly.
This gives a clearer security boundary, but tokens are not stored yet, so third-party reactions
cannot call provider APIs until token persistence and encryption exist.

3. **Web client built quickly and will be reworked.**

The frontend was assembled under time pressure to deliver a usable workflow editor, run
logs, profile and settings by MVP. It works, but its structure and layout were not
planned for long-term growth. For Final Product we will rework it into a
dashboard-style application with consistent navigation, shared layout and reusable
components instead of continuing to extend the current screens.

4. **Release and mobile packaging moved earlier.**

Immutable images, tag-driven releases, generated changelogs and APK delivery in Compose/releases
were added ahead of most remaining features. The APK is debug-signed and release automation is not
complete until rollback and redeploy are demonstrated.

5. **`SYS-BACKUP` removed from the selection.**

We have decided to remove it from the additional features. It was quite a lot of extra work whilst
we still hit the requirements we were looking for.

## Updated plan to Final Product

### Final Product backlog

All assignees, target dates and dependencies are available on the GitHub Project.

| Workstream               | Tasks                                                                                                                                                            |
| ------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Frontend rework          | As mentioned previously, rework the frontend to be more "dashboard" like                                                                                         |
| Finish `SYS-RELEASE`     | Deploy published images; report version/commit; post-deploy check and automatic rollback; redeploy earlier release                                               |
| Implement `SYS-K8S`      | Manifests for full stack, secrets wiring, probes, replica loss test, diagnosis with `kubectl`                                                                    |
| OAuth and `SEC-CRYPTO`   | Persist provider tokens; authenticated encryption with external key, rotation and tamper refusal; no tokens in logs; GitHub/RSS connectors using linked accounts |
| `ENG-ADMIN`              | Admin role and protected area; disable users/services; inspect workflows without tokens; audit log; admin UI                                                     |
| `ENG-TEMPLATES`          | Versioned export without credentials; import binding to subscriptions; reject missing service or invalid file atomically; docs and UI                            |
| Verification and docs    | Critical behavior tests; OpenAPI sync; README/HOWTOCONTRIBUTE; accessibility audit for web and mobile; post-mortem                                               |
| Final freeze and defense | End-to-end run from published release; demo trigger/condition/two reactions; reproduce rollback; rehearse defense with per-member contribution evidence          |

### Milestones and risks

- **2026-12-15, MVP review:** demo working, five-feature selection frozen, final issues assigned.
- **Weekly reviews:** each feature must have a demonstrable slice in a deployed environment, not only code in the repository.
- **2027-01-17: Final Product defense**

**Risks**:
- only one selected requirement is observable at MVP
- three unstarted features and two incomplete ones remain before Final
- multi-replica Kubernetes conflicts with the workflow engine's single-process serialization
- tokens must not hold real credentials until encryption exists
