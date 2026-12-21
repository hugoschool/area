DROP INDEX IF EXISTS workflow_runs_running_lease_idx;

ALTER TABLE workflow_runs
    DROP COLUMN IF EXISTS lease_expires_at,
    DROP COLUMN IF EXISTS worker_id;
