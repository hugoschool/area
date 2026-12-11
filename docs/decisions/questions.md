# Architectural questions

This document covers the "architectural questions" that each member of the group will be subjected to during the project.

During the plan phase, we must think about which questions to use.

They will have to provide the need, alternatives, evidence, decision, trade-offs, observed result and obviously,
contribute to the research. They must be provided during MVP or Final Product period.

## Workflow traversal

**Question**: How are workflows represented and traversed (nodes, condition branching), and how are the workflows stored?

### Need

Workflows must be stored and traversed by the engine. A workflow is a set of blocks (actions, reactions, conditions) linked by arrows. The engine starts from the trigger, follows the arrows, and at a condition node takes only the "true" or "false" branch. The storage must verify that every arrow links real blocks, and the connected account (OAuth2) must be linkable via a column.

### Alternatives

1. **Tables for nodes and edges (CHOSEN)** — nothing new to install; the database verifies that every edge links real nodes; the connected account (OAuth2) is linked via a column.
2. **Everything in a single JSONB column** — nothing to install, but nothing verifies the content of the JSON.
3. **Graph database (Neo4j)** — traversal is the most natural, but a second database must be deployed and learned.

### Evidence

Three tables in PostgreSQL (the database already in place):

- **`workflows`** — the workflow itself: `id`, `user_id` (→ users), `name`, `enabled` (boolean, default true), `created_at`.
- **`workflow_nodes`** — the blocks: `id`, `workflow_id` (→ workflows), `node_ref` (unique inside the workflow, used by `{{ node_2.key }}` references), `kind` (action / reaction / condition, the database rejects any other value), `service` (github, gmail, discord…), `name` (new_issue, send_email…), `params` (JSONB, block-specific settings), `account_id` (→ `oauth_accounts`, nullable), `position_x` / `position_y` (position on screen in the editor).
- **`workflow_edges`** — the arrows: `from_node` (→ workflow_nodes), `to_node` (→ workflow_nodes), `branch` (empty for a simple arrow, TRUE or FALSE for the output of a condition). Two blocks can be linked only once for a given branch; deleting a block deletes its edges.

Traversal (engine):

```
traverse(node, data):
    if node is a reaction  →  execute it, publish its declared keys
    if node is a condition →  result = test(node.params, data)
    for each edge leaving this node:
        if node is not a condition, or edge.branch = result:
            traverse(edge.to_node, data)
```

### Decision

Use three PostgreSQL tables (`workflows`, `workflow_nodes`, `workflow_edges`) with foreign keys and a check constraint on `kind`. The engine traverses the graph in Go by following edges from the trigger node, branching on condition results.

### Trade-offs

- AREA workflows are small (a few blocks); the 3 loading queries cost almost nothing, and the comfort of a graph database is not worth a second database.
- **Loops**: an arrow that goes back to an already-visited node would make the engine run forever; the editor or the engine must reject them.
- **Free-form settings**: the database does not verify the content of `params`; the Go code must validate it for each block type.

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
