ALTER TABLE oauth_accounts
    DROP COLUMN token_expiry,
    DROP COLUMN refresh_token,
    DROP COLUMN access_token;
