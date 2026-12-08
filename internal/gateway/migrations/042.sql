ALTER TABLE gateway_rudy_sandbox_runs
    ADD COLUMN test_site_binding text NOT NULL DEFAULT '',
    ADD COLUMN preflight_key text,
    ADD COLUMN preflight_digest bytea;

CREATE UNIQUE INDEX gateway_rudy_sandbox_preflight_key
    ON gateway_rudy_sandbox_runs(project_id, resource_id, requested_by, preflight_key)
    WHERE preflight_key IS NOT NULL;

CREATE TABLE gateway_rudy_sandbox_tickets (
    run_id text NOT NULL REFERENCES gateway_rudy_sandbox_runs(id),
    case_id text NOT NULL,
    state text NOT NULL CHECK (state IN ('pending_confirmation','created','rejected')),
    ticket_id text NOT NULL DEFAULT '',
    cleanup_state text NOT NULL CHECK (cleanup_state IN ('not_applicable','unconfirmed','pending','retained','failed','deleted')),
    action text NOT NULL CHECK (action IN ('','create','reconcile','cleanup')),
    action_token text NOT NULL,
    action_deadline timestamptz NOT NULL,
    reconciled_at timestamptz,
    PRIMARY KEY (run_id, case_id),
    CHECK ((state = 'created') = (ticket_id <> ''))
);
