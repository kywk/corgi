-- Old Gateway and node writers retain the v1 model call and charge contracts.
-- Only new, priced reservations have enough evidence for monetary enforcement.
CREATE TABLE gateway_model_prices (
    project_id text NOT NULL,
    model_id text NOT NULL,
    model_version bigint NOT NULL CHECK (model_version > 0),
    model_route text NOT NULL CHECK (model_route IN ('gateway', 'node_direct')),
    route_key text NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    effective_at timestamptz NOT NULL,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    input_micros_per_token bigint NOT NULL CHECK (input_micros_per_token BETWEEN 0 AND 100000000000),
    output_micros_per_token bigint NOT NULL CHECK (output_micros_per_token BETWEEN 0 AND 100000000000),
    input_token_limit bigint NOT NULL CHECK (input_token_limit BETWEEN 1 AND 10000000),
    output_token_limit bigint NOT NULL CHECK (output_token_limit BETWEEN 1 AND 10000000),
    output_limit_field text NOT NULL CHECK (output_limit_field IN ('max_tokens', 'max_completion_tokens')),
    binding_sha256 text NOT NULL CHECK (
        (model_route = 'gateway' AND binding_sha256 = '') OR
        (model_route = 'node_direct' AND binding_sha256 ~ '^[0-9a-f]{64}$')),
    PRIMARY KEY (project_id, model_id, model_route, route_key, version),
    UNIQUE (project_id, model_id, model_version, model_route, route_key, effective_at),
    FOREIGN KEY (project_id, model_id) REFERENCES gateway_models(project_id, id)
);

CREATE TABLE gateway_cost_budgets (
    project_id text NOT NULL REFERENCES gateway_projects(id),
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    period text NOT NULL CHECK (period IN ('day', 'month')),
    mode text NOT NULL CHECK (mode IN ('shadow', 'hard')),
    warning_micros bigint NOT NULL CHECK (warning_micros >= 0),
    limit_micros bigint NOT NULL CHECK (limit_micros >= warning_micros),
    PRIMARY KEY (project_id, currency)
);

ALTER TABLE gateway_nodes ADD COLUMN model_accounting boolean NOT NULL DEFAULT false;

CREATE TABLE gateway_model_ledger (
    attempt_id text NOT NULL,
    request_id text NOT NULL,
    route_attempt integer NOT NULL CHECK (route_attempt > 0),
    route_key text NOT NULL,
    project_id text NOT NULL REFERENCES gateway_projects(id),
    model_id text NOT NULL,
    model_version bigint NOT NULL,
    model_route text NOT NULL CHECK (model_route IN ('gateway', 'node_direct')),
    reserved_at timestamptz NOT NULL,
    period_start timestamptz NOT NULL,
    period_end timestamptz NOT NULL CHECK (period_start <= reserved_at AND reserved_at < period_end),
    currency text CHECK (currency ~ '^[A-Z]{3}$'),
    price_snapshot jsonb,
    reserved_cost_micros bigint CHECK (reserved_cost_micros >= 0),
    state text NOT NULL CHECK (state IN ('reserved','started','pending','settled','released')),
    outcome text CHECK (outcome IN ('succeeded','failed','unknown','not_sent')),
    reason_code text NOT NULL,
    started_at timestamptz,
    dispatch_token_hash bytea,
    wire_hash bytea,
    input_tokens bigint CHECK (input_tokens >= 0),
    output_tokens bigint CHECK (output_tokens >= 0),
    estimated_cost_micros bigint CHECK (estimated_cost_micros >= 0 AND estimated_cost_micros <= reserved_cost_micros),
    reconciled_at timestamptz,
    CHECK ((price_snapshot IS NULL) = (currency IS NULL) AND (currency IS NULL) = (reserved_cost_micros IS NULL)),
    PRIMARY KEY (attempt_id, request_id, route_attempt),
    FOREIGN KEY (attempt_id, request_id) REFERENCES gateway_model_calls(attempt_id, request_id)
);

CREATE INDEX gateway_model_ledger_project_period ON gateway_model_ledger(project_id, currency, reserved_at)
    WHERE currency IS NOT NULL AND state <> 'released';
CREATE INDEX gateway_task_charges_at ON gateway_task_charges(charged_at, task_id);

-- A deployment proof violation keeps the original reservation and prevents
-- further hard-capped dispatch through that price binding.
CREATE INDEX gateway_model_ledger_price_violations
    ON gateway_model_ledger(project_id, model_id, model_version, model_route, route_key)
    WHERE reason_code IN ('usage_out_of_bounds','usage_invalid');

CREATE FUNCTION gateway_reject_accounting_snapshot_update() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'Accounting snapshots are immutable';
END;
$$;

CREATE TRIGGER gateway_model_prices_immutable BEFORE UPDATE ON gateway_model_prices
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_accounting_snapshot_update();
CREATE TRIGGER gateway_model_ledger_snapshot_immutable BEFORE UPDATE OF
    attempt_id,request_id,route_attempt,route_key,project_id,model_id,model_version,model_route,
    reserved_at,period_start,period_end,currency,price_snapshot,reserved_cost_micros ON gateway_model_ledger
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_accounting_snapshot_update();
