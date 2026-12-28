DROP TABLE IF EXISTS workflow_provider_cursors;

DROP INDEX IF EXISTS workflow_provider_event_outbox_target_user_idx;

ALTER TABLE workflow_provider_event_outbox
    DROP COLUMN IF EXISTS target_user_id;
