# Architectural questions

This document covers the "architectural questions" that each member of the group will be subjected to during the project.

During the plan phase, we must think about which questions to use.

They will have to provide the need, alternatives, evidence, decision, trade-offs, observed result and obviously,
contribute to the research. They must be provided during MVP or Final Product period.

## Workflow traversal

**Question**: How are workflows represented and traversed (nodes, condition branching), and how are the workflows stored?

### Need

Workflows must be stored and traversed by the engine. A workflow is a set of
blocks (one action/trigger, an optional condition, reactions) linked by directed
arrows. The engine starts from the trigger, follows the chain, and at the
condition takes only the matching true or false branch. Storage must reject
dangling arrows, and a service that needs OAuth2 must be able to reference the
user's linked account.

### Alternatives

- Tables for nodes and edges were chosen. They keep everything in PostgreSQL, let
foreign keys verify that every edge links real nodes, and store the linked
account on the node.

- Keeping the whole graph in a single JSONB column would avoid new tables, but the
database could not verify nodes, edges or references.

- A graph database such as **Neo4j** would make general traversal natural, but it
would add a second database to deploy and learn.

### Evidence

Three PostgreSQL tables store the graph. `workflows` holds the owner, name,
enabled flag and timestamps. `workflow_nodes` holds the blocks: workflow, node
ref, kind, service, name, JSONB params, optional OAuth account and editor
position. `workflow_edges` holds the arrows: workflow, source node, target node
and branch (`''` for a normal arrow, `'true'` or `'false'` for a condition
output).

The database verifies those relations: foreign keys reject dangling arrows, a
check constraint rejects unknown kinds, node refs are unique per workflow, and
an edge links two nodes only once per branch. Deleting a node also deletes its
edges.

At a glance:

```mermaid
erDiagram
    users ||--o{ workflows : owns
    workflows ||--o{ workflow_nodes : contains
    workflows ||--o{ workflow_edges : contains
    workflow_nodes }o--o{ workflow_edges : "source / target"
    oauth_accounts |o--o{ workflow_nodes : "optional account"
```

Enabled workflows follow a deliberately restricted shape. There is exactly one
action, the trigger with ref `trigger`, at most one condition, and a linear
reaction chain around it. The condition has exactly one true and one false edge;
both branches start with a reaction, stay linear and cannot merge.

Every node must be reachable from the trigger. Drafts can be saved with a less
constrained layout, but must pass the full shape validation before they can be
enabled or triggered.

The engine loads the graph, starts at the trigger, walks the chain, evaluates
the condition once, selects only the matching branch and executes the reactions
in order.

Each condition or reaction is recorded as a run step, and its output becomes
available to later nodes through the node ref. Trigger payloads are exposed
under `trigger`. Runs have a time limit and a step cap as guards. The full
semantics are in `docs/backend/workflows/README.md`; run history and trigger state use
separate tables outside this decision.

### Decision

Store the graph in three PostgreSQL tables (`workflows`, `workflow_nodes`, `workflow_edges`) with foreign keys, a check constraint on `kind`, and a per-workflow unique node ref. Traverse it in Go as a linear chain with at most one condition, rather than as a general graph.

### Trade-offs

AREA workflows are small, so loading a graph takes three simple queries; a graph
database is not worth a second deployment. Conditional branching is limited to
one condition and non-merging branches, which keeps execution predictable.
Supporting nested or merging branches would require a more general traversal.

Enabled workflows cannot form a cycle reachable from the trigger, so loops are
rejected when the workflow is saved or enabled. Drafts may hold invalid graphs
but cannot be triggered, and the engine's step cap is a final runtime guard.
Finally, `params` are free-form JSONB at the database level, while the Go
catalogue validates them per block type before saving or executing.

### Observed result

## Reaction failure

**Question**: What happens when a reaction fails during a workflow execution (retry, skip, dead-letter, partial failure of a multi-reaction workflow)?

### Need

### Alternatives

### Evidence

### Decision

### Trade-offs

### Observed result

## Connector extensibility

**Question**: How are Services, Actions and REActions declared and registered in the application server, so that adding a new connector touches as little existing code as possible?

### Need

The subject requires a growing catalogue of services. Each service declares
actions and reactions, their parameters and the keys they publish. Clients must
discover this catalogue without hard-coding it, and the engine must execute new
capabilities without a growing switch statement.

### Alternatives

1. **Static catalogue registry (CHOSEN)** — each connector registers typed
   definitions and handlers in `workflow.Catalog`; `GET /catalog` exposes them.
2. **Hard-coded switch in the engine** — simple at first, but every connector
   changes the engine and the API.
3. **Dynamic plugin loading** — maximum flexibility, but adds deployment and
   security complexity that the project does not need.

### Evidence

`workflow.Catalog` holds action, reaction and condition definitions with
`Params` and `Publishes`. `connectors.Register` adds the built-ins. Validation,
the engine and the catalogue endpoint read the same definitions. Adding a
connector is a new registration plus a handler; routes and persistence do not
change.

### Decision

Use the static catalogue registry. Declarations are the single source of truth
for parameter validation, save-time reference validation and client discovery.

### Trade-offs

- A process restart is required to load a changed connector.
- Definition validation must stay strict so a bad declaration fails at startup
  rather than at runtime.
- Per-service authentication status remains in `providers`, while executable
  capabilities live in `workflow.Catalog`.

### Observed result

The built-in webhook, timer and core condition capabilities are registered
through this path. `GET /catalog` returns versioned definitions with parameter
and published-key metadata.

## Actions detection

**Question**: how are Actions detected (polling, webhooks), and how do scheduled hooks run without blocking the request path?

### Need

### Alternatives

### Evidence

### Decision

### Trade-offs

### Observed result
