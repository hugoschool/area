DROP INDEX IF EXISTS workflow_provider_event_outbox_target_account_idx;

ALTER TABLE workflow_provider_event_outbox
    DROP COLUMN IF EXISTS target_account_id;
