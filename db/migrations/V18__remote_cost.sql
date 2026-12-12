-- A fixed task fee owns one hold, including across continuations. Only a proven
-- pre-execution rejection can release it and select another member.
ALTER TABLE gateway_remote_attempts ADD UNIQUE (attempt_id, agent_id, remote_revision);

CREATE TABLE gateway_remote_costs (
    task_id text NOT NULL REFERENCES gateway_tasks(id),
    agent_id text NOT NULL,
    remote_revision bigint NOT NULL,
    attempt_id text UNIQUE,
    reserved_at timestamptz NOT NULL,
    period_start timestamptz NOT NULL,
    period_end timestamptz NOT NULL,
    currency text,
    amount_minor bigint NOT NULL,
    amount_micros bigint GENERATED ALWAYS AS (amount_minor * 1000000) STORED,
    state text NOT NULL DEFAULT 'reserved' CHECK (state IN ('reserved','settled','released')),
    PRIMARY KEY (task_id, agent_id),
    FOREIGN KEY (task_id, attempt_id) REFERENCES gateway_attempts(task_id, id),
    FOREIGN KEY (attempt_id, agent_id, remote_revision)
        REFERENCES gateway_remote_attempts(attempt_id, agent_id, remote_revision),
    FOREIGN KEY (agent_id, remote_revision) REFERENCES gateway_remote_approvals,
    CHECK (period_start <= reserved_at AND reserved_at < period_end),
    CHECK ((currency IS NULL AND amount_minor = 0) OR
           (currency IS NOT NULL AND currency ~ '^[A-Z]{3}$' AND amount_minor > 0)),
    CHECK (state <> 'settled' OR amount_minor = 0 OR attempt_id IS NOT NULL)
);
CREATE UNIQUE INDEX gateway_remote_fee_active ON gateway_remote_costs(task_id) WHERE state <> 'released';
CREATE INDEX gateway_remote_fee_period ON gateway_remote_costs(currency, reserved_at) WHERE state <> 'released';
CREATE TRIGGER gateway_remote_price_binding BEFORE UPDATE OF task_id, agent_id, remote_revision,
    reserved_at, period_start, period_end, currency, amount_minor ON gateway_remote_costs
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

-- Queued cancellation can bypass the dispatcher. Close the reservation in the
-- same transaction as the terminal state, independently of usage reconciliation.
CREATE FUNCTION gateway_close_remote_fee() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE gateway_remote_costs
       SET state = CASE WHEN NEW.status = 'succeeded' THEN 'settled' ELSE 'released' END
     WHERE task_id = NEW.id AND state = 'reserved';
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_close_remote_fee AFTER UPDATE OF status ON gateway_tasks
    FOR EACH ROW WHEN (NEW.consumer_id IS NOT NULL AND NEW.model_id IS NULL
        AND NEW.status IN ('succeeded','failed','cancelled','rejected'))
    EXECUTE FUNCTION gateway_close_remote_fee();

ALTER VIEW gateway_cost_budget_exposure RENAME TO gateway_nonremote_budget_exposure;
CREATE VIEW gateway_cost_budget_exposure AS
    SELECT * FROM gateway_nonremote_budget_exposure
    UNION ALL
    SELECT t.workspace_id, t.project_id, c.currency, c.reserved_at,
           CASE WHEN c.state = 'settled' THEN c.amount_micros ELSE 0 END,
           CASE WHEN c.state = 'reserved' THEN c.amount_micros ELSE 0 END
      FROM gateway_remote_costs c JOIN gateway_tasks t ON t.id = c.task_id
     WHERE c.state <> 'released' AND c.currency IS NOT NULL;
