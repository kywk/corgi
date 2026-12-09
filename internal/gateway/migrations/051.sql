ALTER TABLE gateway_keys
    ADD COLUMN IF NOT EXISTS environment text CHECK (environment IN ('prod', 'non_prod')),
    ADD COLUMN IF NOT EXISTS owner_actor_id text,
    ADD COLUMN IF NOT EXISTS owning_team text,
    ADD COLUMN IF NOT EXISTS description text;

CREATE TABLE IF NOT EXISTS gateway_governance_settings (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    settings jsonb NOT NULL
);

INSERT INTO gateway_governance_settings (settings) VALUES ('{
    "non_prod_max_days": 30,
    "rotation_overlap_default_days": 14,
    "rotation_overlap_max_days": 90,
    "legacy_expiry_backfill_days": 90,
    "request_ttl_days": 7,
    "handover_suspend_days": 14,
    "handover_revoke_days": 30,
    "review_prod_days": 90,
    "review_non_prod_days": 180,
    "review_grace_days": 14,
    "idle_prod_notify_days": 90,
    "idle_prod_suspend_days": 120,
    "idle_non_prod_notify_days": 30,
    "idle_non_prod_suspend_days": 45,
    "metadata_required_from": null
}') ON CONFLICT (singleton) DO NOTHING;
