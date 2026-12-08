CREATE TABLE IF NOT EXISTS gateway_key_cost_alerts (
    project_id text NOT NULL REFERENCES gateway_projects(id),
    lineage_id text NOT NULL,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    period text NOT NULL CHECK (period IN ('day', 'month')),
    warning_micros text NOT NULL CHECK (warning_micros ~ '^[0-9]+$'),
    PRIMARY KEY (project_id, lineage_id, currency)
);

-- Keep the claim even if an administrator deletes and recreates a threshold.
CREATE TABLE IF NOT EXISTS gateway_cost_alert_period_events (
    project_id text NOT NULL,
    subject_id text NOT NULL,
    currency text NOT NULL,
    period text NOT NULL,
    period_start timestamptz NOT NULL,
    event_type text NOT NULL,
    PRIMARY KEY (project_id, subject_id, currency, period, period_start, event_type)
);

CREATE INDEX IF NOT EXISTS gateway_task_charge_alert_cost
    ON gateway_task_charges (key_lineage_id, currency, charged_at) WHERE key_lineage_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS gateway_model_ledger_alert_cost
    ON gateway_model_ledger (project_id, key_lineage_id, currency, reserved_at)
    WHERE key_lineage_id IS NOT NULL AND estimated_cost_micros IS NOT NULL;

CREATE OR REPLACE FUNCTION gateway_cost_alert_window(p_period text, p_at timestamptz)
RETURNS tstzrange LANGUAGE sql IMMUTABLE AS $$
    SELECT tstzrange(boundary AT TIME ZONE 'UTC',
        (boundary + CASE p_period WHEN 'day' THEN interval '1 day' ELSE interval '1 month' END) AT TIME ZONE 'UTC')
    FROM (SELECT date_trunc(p_period, p_at AT TIME ZONE 'UTC') AS boundary) utc_window;
$$;

-- Accounting writers share this transaction with the ticket 08 outbox and
-- delivery rows. Like operation.emit, only enabled matching subscriptions
-- receive a delivery. The period claim and envelope commit together.
CREATE OR REPLACE FUNCTION gateway_enqueue_cost_alert(
    p_project text, p_subject text, p_lineage text, p_workspaces text[], p_currency text,
    p_period text, p_start timestamptz, p_type text, p_occurred_at timestamptz,
    p_estimated numeric, p_threshold text
) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    event_id text;
BEGIN
    INSERT INTO gateway_cost_alert_period_events (project_id, subject_id, currency, period, period_start, event_type)
    VALUES (p_project, COALESCE(p_lineage, p_subject), p_currency, p_period, p_start, p_type)
    ON CONFLICT DO NOTHING;
    IF NOT FOUND THEN RETURN; END IF;

    event_id := 'evt-' || gen_random_uuid()::text;
    INSERT INTO gateway_event_outbox (id, event_type, project_id, body)
    VALUES (event_id, p_type, p_project, convert_to(jsonb_build_object(
        'id', event_id, 'version', 1, 'type', p_type,
        'occurred_at', to_char(p_occurred_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
        'project_id', p_project, 'workspace_ids', COALESCE(p_workspaces, '{}'::text[]),
        'subject', jsonb_strip_nulls(jsonb_build_object(
            'kind', CASE WHEN p_lineage IS NULL THEN 'project' ELSE 'key' END,
            'id', p_subject, 'lineage_id', p_lineage)),
        'data', jsonb_build_object('currency', p_currency, 'estimated_micros', p_estimated::text,
            'period_start', to_char(p_start AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
            CASE WHEN p_lineage IS NULL THEN 'limit_micros' ELSE 'warning_micros' END, p_threshold)
    )::text, 'UTF8'));
    INSERT INTO gateway_event_deliveries (subscription_id, event_id, next_attempt_at, queued_at)
    SELECT id, event_id, p_occurred_at, p_occurred_at FROM gateway_event_subscriptions
    WHERE enabled AND p_type = ANY(event_types) AND (project_id IS NULL OR project_id = p_project);
END;
$$;

CREATE OR REPLACE FUNCTION gateway_observe_key_cost(
    p_project text, p_key text, p_lineage text, p_currency text, p_at timestamptz, p_occurred_at timestamptz
) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    alert gateway_key_cost_alerts%ROWTYPE;
    period_window tstzrange;
    estimated numeric;
    workspace_ids text[];
BEGIN
    SELECT * INTO alert FROM gateway_key_cost_alerts
    WHERE project_id = p_project AND lineage_id = p_lineage AND currency = p_currency FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN; END IF;

    period_window := gateway_cost_alert_window(alert.period, p_at);
    IF EXISTS (SELECT 1 FROM gateway_cost_alert_period_events
        WHERE project_id = p_project AND subject_id = p_lineage AND currency = p_currency
            AND period = alert.period AND period_start = lower(period_window) AND event_type = 'key.cost_warning')
    THEN RETURN; END IF;

    -- Key costs include incurred task fees and priced model usage. The model
    -- reservation time determines the window, even when settlement is late.
    SELECT COALESCE((SELECT sum(c.amount_minor) * 1000000
        FROM gateway_task_charges c JOIN gateway_tasks t ON t.id = c.task_id
        WHERE t.project_id = p_project AND c.key_lineage_id = p_lineage AND c.currency = p_currency
            AND c.charged_at >= lower(period_window) AND c.charged_at < upper(period_window)), 0)
        + COALESCE((SELECT sum(estimated_cost_micros) FROM gateway_model_ledger
        WHERE project_id = p_project AND key_lineage_id = p_lineage AND currency = p_currency
            AND estimated_cost_micros IS NOT NULL
            AND reserved_at >= lower(period_window) AND reserved_at < upper(period_window)), 0)
    INTO estimated;

    -- The wire format has no fixed integer width. Skip thresholds longer than
    -- the sum before converting the decimal string to PostgreSQL numeric.
    IF length(alert.warning_micros) > length(estimated::text) THEN RETURN; END IF;
    IF estimated > alert.warning_micros::numeric THEN
        SELECT k.workspace_ids INTO workspace_ids FROM gateway_keys k WHERE k.id = p_key AND k.project_id = p_project;
        PERFORM gateway_enqueue_cost_alert(p_project, p_key, p_lineage, workspace_ids, p_currency,
            alert.period, lower(period_window), 'key.cost_warning', p_occurred_at, estimated, alert.warning_micros);
    END IF;
END;
$$;

CREATE OR REPLACE FUNCTION gateway_observe_cost_budget(
    p_project text, p_currency text, p_at timestamptz, p_occurred_at timestamptz
) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    budget gateway_cost_budgets%ROWTYPE;
    period_window tstzrange;
    exposure numeric;
    warned boolean;
    exhausted boolean;
BEGIN
    SELECT * INTO budget FROM gateway_cost_budgets
    WHERE project_id = p_project AND currency = p_currency FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN; END IF;

    period_window := gateway_cost_alert_window(budget.period, p_at);
    SELECT COALESCE(bool_or(event_type = 'budget.warning'), false), COALESCE(bool_or(event_type = 'budget.exhausted'), false)
    INTO warned, exhausted FROM gateway_cost_alert_period_events
    WHERE project_id = p_project AND subject_id = p_project AND currency = p_currency
        AND period = budget.period AND period_start = lower(period_window)
        AND event_type IN ('budget.warning', 'budget.exhausted');
    IF warned AND (exhausted OR budget.mode <> 'hard') THEN RETURN; END IF;

    SELECT COALESCE(sum(estimated_micros + held_micros), 0) INTO exposure
    FROM gateway_cost_budget_exposure WHERE project_id = p_project AND currency = p_currency
        AND reserved_at >= lower(period_window) AND reserved_at < upper(period_window);

    IF NOT warned AND exposure >= budget.warning_micros THEN
        PERFORM gateway_enqueue_cost_alert(p_project, p_project, NULL, NULL, p_currency,
            budget.period, lower(period_window), 'budget.warning', p_occurred_at, exposure, budget.limit_micros::text);
    END IF;
    IF NOT exhausted AND budget.mode = 'hard' AND exposure >= budget.limit_micros THEN
        PERFORM gateway_enqueue_cost_alert(p_project, p_project, NULL, NULL, p_currency,
            budget.period, lower(period_window), 'budget.exhausted', p_occurred_at, exposure, budget.limit_micros::text);
    END IF;
END;
$$;

CREATE OR REPLACE FUNCTION gateway_check_task_charge_alert() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    project text;
BEGIN
    SELECT project_id INTO project FROM gateway_tasks WHERE id = NEW.task_id;
    PERFORM gateway_observe_key_cost(project, NEW.key_id, NEW.key_lineage_id, NEW.currency, NEW.charged_at, NEW.charged_at);
    RETURN NEW;
END;
$$;

CREATE OR REPLACE TRIGGER gateway_check_task_charge_alert AFTER INSERT ON gateway_task_charges
    FOR EACH ROW WHEN (NEW.key_id IS NOT NULL AND NEW.key_lineage_id IS NOT NULL AND NEW.amount_minor > 0)
    EXECUTE FUNCTION gateway_check_task_charge_alert();

CREATE OR REPLACE FUNCTION gateway_check_model_cost_alert() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Reconciliation can only keep or reduce the original Project exposure.
    IF TG_OP = 'INSERT' AND NEW.state <> 'released' THEN
        PERFORM gateway_observe_cost_budget(NEW.project_id, NEW.currency, NEW.reserved_at, NEW.reserved_at);
    END IF;
    IF NEW.key_id IS NOT NULL AND NEW.key_lineage_id IS NOT NULL AND NEW.estimated_cost_micros > 0 THEN
        PERFORM gateway_observe_key_cost(NEW.project_id, NEW.key_id, NEW.key_lineage_id, NEW.currency,
            NEW.reserved_at, COALESCE(NEW.reconciled_at, NEW.reserved_at));
    END IF;
    RETURN NEW;
END;
$$;

CREATE OR REPLACE TRIGGER gateway_check_model_reservation_alert AFTER INSERT ON gateway_model_ledger
    FOR EACH ROW WHEN (NEW.currency IS NOT NULL) EXECUTE FUNCTION gateway_check_model_cost_alert();
CREATE OR REPLACE TRIGGER gateway_check_model_settlement_alert AFTER UPDATE OF estimated_cost_micros ON gateway_model_ledger
    FOR EACH ROW WHEN (NEW.estimated_cost_micros IS NOT NULL AND OLD.estimated_cost_micros IS DISTINCT FROM NEW.estimated_cost_micros)
    EXECUTE FUNCTION gateway_check_model_cost_alert();

-- Sandbox reservations are included in the existing Project budget view.
CREATE OR REPLACE FUNCTION gateway_check_sandbox_budget_alert() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM gateway_observe_cost_budget(NEW.project_id, NEW.currency, NEW.reserved_at,
        COALESCE(NEW.finished_at, NEW.reserved_at));
    RETURN NEW;
END;
$$;

CREATE OR REPLACE TRIGGER gateway_check_sandbox_budget_alert AFTER UPDATE OF reserved_at, exposure_micros ON gateway_rudy_sandbox_runs
    FOR EACH ROW WHEN (NEW.reserved_at IS NOT NULL AND NEW.currency IS NOT NULL
        AND (OLD.reserved_at IS NULL OR NEW.exposure_micros > OLD.exposure_micros))
    EXECUTE FUNCTION gateway_check_sandbox_budget_alert();
