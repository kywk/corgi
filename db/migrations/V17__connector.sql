-- Only a deployment with the pinned policy can open or use a route.
CREATE TABLE gateway_connector_routes (
    route_id text PRIMARY KEY,
    policy_hash bytea NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    generation text,
    lease_until timestamptz
);

-- Ephemeral encrypted exchange. Claimed requests are never requeued.
CREATE TABLE gateway_connector_calls (
    id text PRIMARY KEY,
    route_id text NOT NULL REFERENCES gateway_connector_routes,
    generation text NOT NULL,
    state text NOT NULL CHECK (state IN ('queued','claimed','done')),
    next_check_at timestamptz NOT NULL,
    payload bytea NOT NULL
);
CREATE INDEX gateway_connector_due ON gateway_connector_calls(route_id,state,next_check_at);
CREATE INDEX gateway_connector_expiry ON gateway_connector_calls(next_check_at);
