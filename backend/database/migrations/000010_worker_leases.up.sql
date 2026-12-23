ALTER TABLE workflow_runs
    ADD COLUMN worker_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN lease_expires_at TIMESTAMPTZ;

CREATE INDEX workflow_runs_running_lease_idx
    ON workflow_runs (lease_expires_at)
    WHERE status = 'running';
