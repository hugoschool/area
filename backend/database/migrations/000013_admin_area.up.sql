ALTER TABLE users
    ADD COLUMN role TEXT NOT NULL DEFAULT 'user'
        CHECK (role IN ('user', 'admin')),
    ADD COLUMN disabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN disabled_at TIMESTAMPTZ;

CREATE TABLE disabled_services (
    service TEXT PRIMARY KEY,
    disabled_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    disabled_by BIGINT REFERENCES users(id) ON DELETE SET NULL
);

CREATE TABLE admin_audit_logs (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_user_id BIGINT NOT NULL,
    actor_username TEXT NOT NULL,
    action TEXT NOT NULL,
    target_type TEXT NOT NULL,
    target_id TEXT NOT NULL,
    details JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX admin_audit_logs_created_idx
    ON admin_audit_logs (created_at DESC, id DESC);
CREATE INDEX admin_audit_logs_target_idx
    ON admin_audit_logs (target_type, target_id);
