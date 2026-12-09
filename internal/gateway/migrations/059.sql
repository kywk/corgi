CREATE TABLE IF NOT EXISTS gateway_key_lifecycle_actions (
    key_id text NOT NULL REFERENCES gateway_keys(id) ON DELETE CASCADE,
    action text NOT NULL,
    days_before_expiry integer NOT NULL,
    reference_at timestamptz NOT NULL,
    PRIMARY KEY (key_id, action, days_before_expiry),
    CHECK (
        (action IN ('key.idle', 'key.suspended') AND days_before_expiry = 0)
        OR (action = 'key.expiring' AND days_before_expiry IN (30, 7, 1))
    )
);
