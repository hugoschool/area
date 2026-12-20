DROP TABLE IF EXISTS workflow_provider_webhooks;

ALTER TABLE workflow_runs
    DROP CONSTRAINT IF EXISTS workflow_runs_trigger_source_check;
UPDATE workflow_runs
SET trigger_source = 'manual'
WHERE trigger_source NOT IN ('webhook', 'timer', 'rss', 'manual');
ALTER TABLE workflow_runs
    ADD CONSTRAINT workflow_runs_trigger_source_check
    CHECK (trigger_source IN ('webhook', 'timer', 'rss', 'manual'));

ALTER TABLE oauth_accounts
    DROP COLUMN IF EXISTS token_type;
