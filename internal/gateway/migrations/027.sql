CREATE TABLE gateway_agent_resource_redaction_profiles (
    profile_id text NOT NULL,
    profile_revision bigint NOT NULL,
    literals text[] NOT NULL CHECK (array_ndims(literals) = 1 AND cardinality(literals) BETWEEN 1 AND 64
        AND array_position(literals, NULL) IS NULL),
    PRIMARY KEY (profile_id, profile_revision),
    FOREIGN KEY (profile_id, profile_revision)
        REFERENCES gateway_agent_resource_policy_step_profiles(profile_id, profile_revision)
);

-- Definitions are immutable; a deployment withdraws access through approvals.
CREATE FUNCTION gateway_keep_redaction_profile() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'redaction profile revisions are immutable' USING ERRCODE = 'check_violation';
END;
$$;
CREATE TRIGGER gateway_keep_redaction_profile
    BEFORE UPDATE OR DELETE ON gateway_agent_resource_redaction_profiles
    FOR EACH ROW EXECUTE FUNCTION gateway_keep_redaction_profile();

-- Deployment updates serialize with preflight, finish and result publication.
CREATE FUNCTION gateway_lock_redaction_profile_approval() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(741409, 1);
    RETURN NULL;
END;
$$;
CREATE TRIGGER gateway_lock_redaction_profile_approval
    BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE ON gateway_agent_resource_policy_step_profiles
    FOR EACH STATEMENT EXECUTE FUNCTION gateway_lock_redaction_profile_approval();
CREATE TRIGGER gateway_lock_redaction_profile_install
    BEFORE INSERT OR TRUNCATE ON gateway_agent_resource_redaction_profiles
    FOR EACH STATEMENT EXECUTE FUNCTION gateway_lock_redaction_profile_approval();

CREATE TABLE gateway_agent_resource_verified_results (
    attempt_id text PRIMARY KEY REFERENCES gateway_attempts(id),
    task_id text NOT NULL,
    lease_version bigint NOT NULL,
    policy_snapshot_digest text NOT NULL CHECK (policy_snapshot_digest ~ '^[0-9a-f]{64}$'),
    result_ref text UNIQUE CHECK (result_ref ~ '^gateway-result:[A-Za-z0-9_-]{43}$'),
    output bytea CHECK (octet_length(output) <= 32768),
    output_sha256 text NOT NULL CHECK (output_sha256 ~ '^[0-9a-f]{64}$'),
    delivered_at timestamptz NOT NULL,
    FOREIGN KEY (task_id, lease_version) REFERENCES gateway_attempts(task_id, lease_version),
    CHECK ((result_ref IS NULL) = (output IS NULL))
);
CREATE INDEX gateway_agent_resource_verified_results_task ON gateway_agent_resource_verified_results(task_id);

CREATE TABLE gateway_agent_resource_step_evidence (
    attempt_id text NOT NULL REFERENCES gateway_agent_resource_verified_results(attempt_id),
    step_ordinal integer NOT NULL CHECK (step_ordinal BETWEEN 1 AND 64),
    resource_id text NOT NULL,
    policy_revision bigint NOT NULL CHECK (policy_revision > 0),
    step_id text NOT NULL,
    step_type text NOT NULL CHECK (step_type = 'redact_literals'),
    contract_revision bigint NOT NULL CHECK (contract_revision = 1),
    profile_id text NOT NULL,
    profile_revision bigint NOT NULL,
    profile_sha256 text NOT NULL CHECK (profile_sha256 ~ '^[0-9a-f]{64}$'),
    input_sha256 text NOT NULL CHECK (input_sha256 ~ '^[0-9a-f]{64}$'),
    output_sha256 text NOT NULL CHECK (output_sha256 ~ '^[0-9a-f]{64}$'),
    verified_at timestamptz NOT NULL,
    PRIMARY KEY (attempt_id, step_ordinal),
    FOREIGN KEY (profile_id, profile_revision)
        REFERENCES gateway_agent_resource_redaction_profiles(profile_id, profile_revision)
);
