ALTER TABLE oauth_accounts
    DROP COLUMN IF EXISTS email,
    DROP COLUMN IF EXISTS username;
