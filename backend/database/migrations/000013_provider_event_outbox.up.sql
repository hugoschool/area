CREATE TABLE workflow_provider_event_outbox (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    service TEXT NOT NULL,
    event TEXT NOT NULL,
    occurrence TEXT NOT NULL DEFAULT '',
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    received_at TIMESTAMPTZ NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    available_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    claimed_by TEXT NOT NULL DEFAULT '',
    lease_expires_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT workflow_provider_event_outbox_service_check
        CHECK (btrim(service) <> ''),
    CONSTRAINT workflow_provider_event_outbox_event_check
        CHECK (btrim(event) <> ''),
    CONSTRAINT workflow_provider_event_outbox_attempts_check
        CHECK (attempts >= 0),
    CONSTRAINT workflow_provider_event_outbox_claim_check
        CHECK (
            (claimed_by = '' AND lease_expires_at IS NULL)
            OR (claimed_by <> '' AND lease_expires_at IS NOT NULL)
        )
);

CREATE INDEX workflow_provider_event_outbox_available_idx
    ON workflow_provider_event_outbox (available_at, lease_expires_at, id);

CREATE INDEX workflow_provider_event_outbox_created_idx
    ON workflow_provider_event_outbox (created_at);
