DROP INDEX IF EXISTS login_codes_expires_at_idx;
DROP INDEX IF EXISTS login_codes_user_id_idx;
DROP TABLE IF EXISTS login_codes;

DROP INDEX IF EXISTS user_identities_user_id_idx;
DROP TABLE IF EXISTS user_identities;
