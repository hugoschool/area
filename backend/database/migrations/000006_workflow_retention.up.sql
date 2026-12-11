CREATE INDEX workflow_runs_retention_idx
    ON workflow_runs (created_at)
    WHERE status IN ('succeeded', 'failed');
