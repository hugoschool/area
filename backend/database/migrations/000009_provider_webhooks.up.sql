ALTER TABLE oauth_accounts
    ADD COLUMN token_type TEXT NOT NULL DEFAULT '';

ALTER TABLE workflow_runs
    DROP CONSTRAINT IF EXISTS workflow_runs_trigger_source_check;
ALTER TABLE workflow_runs
    ADD CONSTRAINT workflow_runs_trigger_source_check
    CHECK (trigger_source ~ '^[a-z][a-z0-9_]{0,31}$');

CREATE TABLE workflow_provider_webhooks (
    workflow_id BIGINT PRIMARY KEY REFERENCES workflows(id) ON DELETE CASCADE,
    node_id BIGINT NOT NULL REFERENCES workflow_nodes(id) ON DELETE CASCADE,
    provider TEXT NOT NULL,
    token TEXT NOT NULL UNIQUE,
    secret TEXT NOT NULL,
    metadata TEXT NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX workflow_provider_webhooks_provider_idx
    ON workflow_provider_webhooks (provider);
