ALTER TABLE gateway_task_charges
    ADD COLUMN IF NOT EXISTS key_id text,
    ADD COLUMN IF NOT EXISTS key_lineage_id text;
ALTER TABLE gateway_model_ledger
    ADD COLUMN IF NOT EXISTS key_id text,
    ADD COLUMN IF NOT EXISTS key_lineage_id text;
ALTER TABLE gateway_model_calls
    ADD COLUMN IF NOT EXISTS key_id text,
    ADD COLUMN IF NOT EXISTS key_lineage_id text;
ALTER TABLE gateway_attempts
    ADD COLUMN IF NOT EXISTS key_id text,
    ADD COLUMN IF NOT EXISTS key_lineage_id text;

-- Capture the submitting Key from the task when each accounting row is first
-- written. This also covers older Gateway writers and leaves existing rows null.
CREATE OR REPLACE FUNCTION gateway_capture_task_cost_key() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    SELECT t.key_id, t.key_lineage_id INTO NEW.key_id, NEW.key_lineage_id
    FROM gateway_tasks t WHERE t.id = NEW.task_id;
    RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION gateway_capture_model_cost_key() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    SELECT t.key_id, t.key_lineage_id INTO NEW.key_id, NEW.key_lineage_id
    FROM gateway_attempts a JOIN gateway_tasks t ON t.id = a.task_id
    WHERE a.id = NEW.attempt_id;
    RETURN NEW;
END;
$$;

CREATE OR REPLACE TRIGGER gateway_task_charge_key BEFORE INSERT ON gateway_task_charges
    FOR EACH ROW EXECUTE FUNCTION gateway_capture_task_cost_key();
CREATE OR REPLACE TRIGGER gateway_external_attempt_cost_key BEFORE INSERT ON gateway_attempts
    FOR EACH ROW WHEN (NEW.model_route = 'external') EXECUTE FUNCTION gateway_capture_task_cost_key();
CREATE OR REPLACE TRIGGER gateway_model_receipt_key BEFORE INSERT ON gateway_model_calls
    FOR EACH ROW EXECUTE FUNCTION gateway_capture_model_cost_key();
CREATE OR REPLACE TRIGGER gateway_model_ledger_key BEFORE INSERT ON gateway_model_ledger
    FOR EACH ROW EXECUTE FUNCTION gateway_capture_model_cost_key();
