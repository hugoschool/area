DROP TABLE admin_audit_logs;
DROP TABLE disabled_services;

ALTER TABLE users
    DROP COLUMN disabled_at,
    DROP COLUMN disabled,
    DROP COLUMN role;
