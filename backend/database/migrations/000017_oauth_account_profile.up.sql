ALTER TABLE oauth_accounts
    ADD COLUMN username TEXT NOT NULL DEFAULT '',
    ADD COLUMN email TEXT NOT NULL DEFAULT '';

UPDATE oauth_accounts AS a
SET username = i.username,
    email = i.email
FROM user_identities AS i
WHERE i.provider = a.provider
  AND i.subject = a.provider_user_id;
