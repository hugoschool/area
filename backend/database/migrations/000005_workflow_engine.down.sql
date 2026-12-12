DROP TABLE IF EXISTS workflow_run_steps;
DROP TABLE IF EXISTS workflow_runs;
DROP TABLE IF EXISTS workflow_event_keys;
DROP TABLE IF EXISTS workflow_trigger_states;
DROP TABLE IF EXISTS workflow_webhook_tokens;

ALTER TABLE workflow_edges
    DROP CONSTRAINT IF EXISTS workflow_edges_source_target_branch_key;
ALTER TABLE workflow_edges
    DROP CONSTRAINT IF EXISTS workflow_edges_branch_check;
ALTER TABLE workflow_edges
    DROP COLUMN IF EXISTS branch;
ALTER TABLE workflow_edges
    ADD CONSTRAINT workflow_edges_source_node_id_target_node_id_key
    UNIQUE (source_node_id, target_node_id);

DROP INDEX IF EXISTS workflow_nodes_account_id_idx;
DROP INDEX IF EXISTS workflow_nodes_workflow_ref_key;

ALTER TABLE workflow_nodes
    DROP COLUMN IF EXISTS account_id,
    DROP COLUMN IF EXISTS node_ref;

ALTER TABLE workflows
    DROP COLUMN IF EXISTS updated_at;
