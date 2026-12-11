ALTER TABLE workflows
    ADD COLUMN updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

ALTER TABLE workflow_nodes
    ADD COLUMN node_ref TEXT,
    ADD COLUMN account_id BIGINT REFERENCES oauth_accounts(id) ON DELETE SET NULL;

UPDATE workflow_nodes SET node_ref = 'node_' || id WHERE node_ref IS NULL;
ALTER TABLE workflow_nodes ALTER COLUMN node_ref SET NOT NULL;

CREATE UNIQUE INDEX workflow_nodes_workflow_ref_key
    ON workflow_nodes (workflow_id, node_ref);
CREATE INDEX workflow_nodes_account_id_idx
    ON workflow_nodes (account_id);

ALTER TABLE workflow_edges
    ADD COLUMN branch TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_edges
    ADD CONSTRAINT workflow_edges_branch_check
    CHECK (branch IN ('', 'true', 'false'));
ALTER TABLE workflow_edges
    DROP CONSTRAINT IF EXISTS workflow_edges_source_node_id_target_node_id_key;
ALTER TABLE workflow_edges
    ADD CONSTRAINT workflow_edges_source_target_branch_key
    UNIQUE (source_node_id, target_node_id, branch);

CREATE TABLE workflow_webhook_tokens (
    workflow_id BIGINT PRIMARY KEY REFERENCES workflows(id) ON DELETE CASCADE,
    node_id BIGINT NOT NULL REFERENCES workflow_nodes(id) ON DELETE CASCADE,
    token TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE workflow_trigger_states (
    workflow_id BIGINT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    node_id BIGINT NOT NULL REFERENCES workflow_nodes(id) ON DELETE CASCADE,
    cursor JSONB NOT NULL DEFAULT '{}',
    next_run_at TIMESTAMPTZ,
    last_run_at TIMESTAMPTZ,
    PRIMARY KEY (workflow_id, node_id)
);

CREATE INDEX workflow_trigger_states_next_run_idx
    ON workflow_trigger_states (next_run_at)
    WHERE next_run_at IS NOT NULL;

CREATE TABLE workflow_event_keys (
    workflow_id BIGINT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    node_id BIGINT NOT NULL REFERENCES workflow_nodes(id) ON DELETE CASCADE,
    event_key TEXT NOT NULL,
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (workflow_id, node_id, event_key)
);

CREATE INDEX workflow_event_keys_first_seen_idx
    ON workflow_event_keys (first_seen_at);

CREATE TABLE workflow_runs (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workflow_id BIGINT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    trigger_node_id BIGINT REFERENCES workflow_nodes(id) ON DELETE SET NULL,
    trigger_source TEXT NOT NULL CHECK (trigger_source IN ('webhook', 'timer', 'rss', 'manual')),
    event_key TEXT NOT NULL DEFAULT '',
    payload JSONB NOT NULL DEFAULT '{}',
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'running', 'succeeded', 'failed')),
    error TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX workflow_runs_workflow_created_idx
    ON workflow_runs (workflow_id, created_at DESC);
CREATE INDEX workflow_runs_status_idx
    ON workflow_runs (status);

CREATE TABLE workflow_run_steps (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id BIGINT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
    node_id BIGINT REFERENCES workflow_nodes(id) ON DELETE SET NULL,
    node_ref TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('action', 'condition', 'reaction')),
    service TEXT NOT NULL,
    name TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('succeeded', 'failed', 'skipped')),
    output JSONB NOT NULL DEFAULT '{}',
    error TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ
);

CREATE INDEX workflow_run_steps_run_idx
    ON workflow_run_steps (run_id, id);
