CREATE TABLE IF NOT EXISTS gateway_event_outbox (
    id text PRIMARY KEY,
    event_type text NOT NULL,
    project_id text NOT NULL,
    body bytea NOT NULL
);

CREATE TABLE IF NOT EXISTS gateway_event_subscriptions (
    id text PRIMARY KEY,
    url text NOT NULL,
    event_types text[] NOT NULL,
    project_id text,
    enabled boolean NOT NULL
);

CREATE TABLE IF NOT EXISTS gateway_event_subscription_secrets (
    subscription_id text NOT NULL REFERENCES gateway_event_subscriptions(id),
    sealed_secret bytea NOT NULL,
    expires_at timestamptz,
    PRIMARY KEY (subscription_id, sealed_secret)
);
CREATE UNIQUE INDEX IF NOT EXISTS gateway_event_subscription_current_secret
    ON gateway_event_subscription_secrets (subscription_id) WHERE expires_at IS NULL;

CREATE TABLE IF NOT EXISTS gateway_event_deliveries (
    id text PRIMARY KEY DEFAULT ('delivery-' || gen_random_uuid()::text),
    subscription_id text NOT NULL REFERENCES gateway_event_subscriptions(id),
    event_id text NOT NULL REFERENCES gateway_event_outbox(id),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered', 'dead')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    retry_attempts integer NOT NULL DEFAULT 0 CHECK (retry_attempts >= 0),
    first_attempt_at timestamptz,
    last_status integer,
    next_attempt_at timestamptz,
    queued_at timestamptz NOT NULL,
    UNIQUE (subscription_id, event_id),
    CHECK ((status = 'pending') = (next_attempt_at IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS gateway_event_deliveries_due
    ON gateway_event_deliveries (next_attempt_at, id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS gateway_event_deliveries_subscription
    ON gateway_event_deliveries (subscription_id, queued_at DESC, id DESC);
