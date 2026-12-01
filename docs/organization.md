# Organization

This document explains how we organize and manage the AREA project.

## Method

We use a **Kanban-style workflow** built on GitHub's native tools.

As a team of 4, this is optimal as it allows us to split the work into small actionable tasks.

## Tools

| Tool                                                               | What we use it for                                                                            |
| ------------------------------------------------------------------ | --------------------------------------------------------------------------------------------- |
| [GitHub Projects](https://github.com/orgs/hugoschool/projects/18)  | The project board: backlog, in progress, in review, done                                      |
| [GitHub Issues](https://github.com/hugoschool/area/issues)         | Every task is an issue, with a description and a label per field                              |
| [GitHub Milestones](https://github.com/hugoschool/area/milestones) | One milestone per project step: Plan, MVP, Final Product                                      |
| [GitHub Actions](https://github.com/hugoschool/area/actions)       | CI, runs on every contribution                                                                |
| Git + conventional commits                                         | History as evidence of each member's contribution (see [CONTRIBUTING.md](../CONTRIBUTING.md)) |

## Workflow

1. **Backlog**: work lands as issues. An issue is only accepted into the backlog once it is actionable.
2. **Triage**: each issue gets a **label** (field: backend, frontend, mobile, database, ci, docs...), an **assignee**, and its **milestone**.
3. **In progress**: an assignee starts an issue and opens a PR linked to it (`closing keywords`).
4. **In review**: another member reviews; CI must be green.
5. **Done**: merged, issue auto-closed, board column updated.

Every issue must have:
- a title which clearly details what the issue is for
- a description detailed enough to be actionable
- one or multiple assignee(s)
- a label to know which scope the action is limited to
- a milestone

## Milestones

The project follows the three milestones of the subject.

| Milestone         | Deadline                     | Content                                                                                                                                                                                                             |
| ----------------- | ---------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Plan**          | 2026-11-30                   | Tech selection documents (frontend, backend, persistence), selection of additional requirements, architectural questions, task breakdown, project management method                                                 |
| **MVP**           | 2026-12-15                   | Common base, a reproducibly deployable product, one workflow running end to end (trigger, two reactions, one condition), first technical documentation, updated plan, CI running linter/tests/build, OpenAPI served |
| **Final Product** | 2027-01-17 (according to my) | All selected additional requirements, full documentation (README, CONTRIBUTING), accessibility audit, post-mortem, presentation with live demonstration                                                             |

Throughout all milestones, documentation is written to coincide with the current state of the project.
