CREATE TABLE gateway_rudy_chat_settings (
    version bigint PRIMARY KEY CHECK (version >= 0),
    routes jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(routes)='array'),
    confirmed_by text NOT NULL DEFAULT '',
    confirmed_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO gateway_rudy_chat_settings (version) VALUES (0);

CREATE TABLE gateway_rudy_chat_model_checks (
    id text PRIMARY KEY,
    actor_id text NOT NULL,
    idempotency_key text,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    provider_version bigint NOT NULL,
    connection_digest bytea NOT NULL,
    status text NOT NULL CHECK (status IN ('running','succeeded','failed')),
    reason_code text NOT NULL DEFAULT '',
    usage_status text NOT NULL CHECK (usage_status IN ('reserved','measured','unknown','not_sent')),
    input_tokens bigint CHECK (input_tokens >= 0),
    output_tokens bigint CHECK (output_tokens >= 0),
    accounted_tokens bigint NOT NULL CHECK (accounted_tokens >= 0),
    started_at timestamptz NOT NULL,
    deadline timestamptz NOT NULL,
    finished_at timestamptz,
    UNIQUE (actor_id,idempotency_key)
);
CREATE INDEX gateway_rudy_chat_checks_started ON gateway_rudy_chat_model_checks (started_at);
CREATE INDEX gateway_rudy_chat_checks_model ON gateway_rudy_chat_model_checks (provider_id,model_id,started_at DESC);
CREATE INDEX gateway_rudy_chat_checks_deadline ON gateway_rudy_chat_model_checks (deadline) WHERE status='running';

-- Only carry forward bootstrap evidence when the original connection can still be confirmed.
WITH verified AS (
    INSERT INTO gateway_rudy_chat_model_checks
        (id,actor_id,provider_id,model_id,provider_version,connection_digest,status,usage_status,
         input_tokens,output_tokens,accounted_tokens,started_at,deadline,finished_at)
    SELECT v.id,d.activated_by,p.id,v.model_id,p.version,sha256(convert_to(p.endpoint,'UTF8') || sha256(p.credential)),
           v.status,v.usage_status,v.input_tokens,v.output_tokens,0,v.started_at,v.deadline,v.finished_at
    FROM gateway_rudy_gateway_draft d JOIN gateway_rudy_gateway_verifications v ON v.id=d.activation_work_id
    JOIN gateway_workbench_providers p ON p.id=d.provider_id AND p.endpoint=d.endpoint AND p.version=1
    WHERE p.credential IS NOT NULL AND v.status='succeeded'
    RETURNING id,provider_id,model_id,actor_id,finished_at
)
INSERT INTO gateway_rudy_chat_settings (version,routes,confirmed_by,confirmed_at)
SELECT 1,jsonb_build_array(jsonb_build_object('provider_id',provider_id,'model_id',model_id,
    'verification_work_id',id,'data_policy','workspace_grant')),actor_id,finished_at FROM verified;

-- Receipts and routing metadata survive deletion of private conversation text.
CREATE TABLE gateway_rudy_chat_turns (
    id text PRIMARY KEY,
    actor_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    idempotency_key text NOT NULL,
    settings_version bigint NOT NULL,
    status text NOT NULL CHECK (status IN ('running','answered','guidance')),
    reason_code text NOT NULL DEFAULT '',
    attempts jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(attempts)='array'),
    hard_limit_tokens bigint NOT NULL CHECK (hard_limit_tokens >= 0),
    accounted_tokens bigint NOT NULL CHECK (accounted_tokens BETWEEN 0 AND hard_limit_tokens),
    started_at timestamptz NOT NULL,
    deadline timestamptz NOT NULL,
    finished_at timestamptz,
    UNIQUE (actor_id,workspace_id,idempotency_key)
);
CREATE INDEX gateway_rudy_chat_turns_owner ON gateway_rudy_chat_turns (actor_id,workspace_id,project_id,started_at DESC);
CREATE INDEX gateway_rudy_chat_turns_quota ON gateway_rudy_chat_turns (started_at);
CREATE INDEX gateway_rudy_chat_turns_deadline ON gateway_rudy_chat_turns (deadline) WHERE status='running';

CREATE TABLE gateway_rudy_chat_content (
    work_id text PRIMARY KEY REFERENCES gateway_rudy_chat_turns(id),
    conversation_id text NOT NULL DEFAULT '',
    ciphertext bytea NOT NULL
);
CREATE INDEX gateway_rudy_chat_content_conversation ON gateway_rudy_chat_content (conversation_id) WHERE conversation_id<>'';
