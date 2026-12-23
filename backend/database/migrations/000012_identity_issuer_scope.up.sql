-- Backfill identities created before issuer scoping used the provider ID as
-- their issuer (built-in providers) and replace the identity key with
-- (issuer, subject).
UPDATE user_identities SET issuer = provider WHERE issuer = '';

ALTER TABLE user_identities DROP CONSTRAINT user_identities_provider_subject_key;
ALTER TABLE user_identities ADD CONSTRAINT user_identities_issuer_subject_key UNIQUE (issuer, subject);
