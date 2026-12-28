ALTER TABLE workflow_provider_event_outbox
    ADD COLUMN target_account_id BIGINT REFERENCES oauth_accounts(id) ON DELETE CASCADE;

CREATE INDEX workflow_provider_event_outbox_target_account_idx
    ON workflow_provider_event_outbox (target_account_id)
    WHERE target_account_id IS NOT NULL;
