ALTER TABLE gateway_keys
    ADD COLUMN IF NOT EXISTS handover_state text NOT NULL DEFAULT 'none'
        CHECK (handover_state IN ('none', 'pending', 'suspended_pending')),
    ADD COLUMN IF NOT EXISTS handover_due_at timestamptz,
    ADD COLUMN IF NOT EXISTS handover_suspended_at timestamptz;

CREATE INDEX IF NOT EXISTS gateway_keys_handover_owner
    ON gateway_keys (owner_actor_id) WHERE revoked_at IS NULL AND owner_actor_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS gateway_keys_handover_due
    ON gateway_keys (handover_due_at) WHERE revoked_at IS NULL AND handover_state = 'pending';
CREATE INDEX IF NOT EXISTS gateway_keys_handover_suspended
    ON gateway_keys (handover_suspended_at) WHERE revoked_at IS NULL AND handover_state = 'suspended_pending';

CREATE TABLE IF NOT EXISTS gateway_actor_offboardings (
    actor_id text PRIMARY KEY,
    revoked_sessions bigint NOT NULL CHECK (revoked_sessions >= 0),
    revoked_assignments bigint NOT NULL CHECK (revoked_assignments >= 0),
    handover_keys bigint NOT NULL CHECK (handover_keys >= 0)
);
