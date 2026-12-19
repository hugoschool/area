ALTER TABLE oauth_accounts
    ADD COLUMN access_token TEXT NOT NULL DEFAULT '',
    ADD COLUMN refresh_token TEXT NOT NULL DEFAULT '',
    ADD COLUMN token_expiry TIMESTAMPTZ;
