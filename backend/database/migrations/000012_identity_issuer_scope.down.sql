ALTER TABLE user_identities DROP CONSTRAINT user_identities_issuer_subject_key;
ALTER TABLE user_identities ADD CONSTRAINT user_identities_provider_subject_key UNIQUE (provider, subject);
