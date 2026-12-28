ALTER TABLE workflow_provider_event_outbox
    ADD COLUMN target_user_id BIGINT REFERENCES users(id) ON DELETE CASCADE;

CREATE INDEX workflow_provider_event_outbox_target_user_idx
    ON workflow_provider_event_outbox (target_user_id, service)
    WHERE target_user_id IS NOT NULL;

CREATE TABLE workflow_provider_cursors (
    provider TEXT NOT NULL,
    account_id BIGINT NOT NULL REFERENCES oauth_accounts(id) ON DELETE CASCADE,
    resource TEXT NOT NULL,
    cursor JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, account_id, resource),
    CONSTRAINT workflow_provider_cursors_provider_check CHECK (btrim(provider) <> ''),
    CONSTRAINT workflow_provider_cursors_resource_check CHECK (btrim(resource) <> '')
);
