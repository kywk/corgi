-- Load the frozen PW01 JSON held in the transaction-local fixture table.
WITH legacy(project_id, workspaces, pool, version) AS (VALUES
    ('pw01-alpha', ARRAY['qa','review','unclaimed'], 'pool-alpha', 8),
    ('pw01-beta', ARRAY['qa'], 'pool-beta', 4)
), projects AS (
    SELECT project_id, version, jsonb_build_object('workspace_ids',workspaces,
        'capabilities',ARRAY['notes.summarize'],'tools','[]'::jsonb,'resource_pools',ARRAY[pool],
        'model_ids',ARRAY['model-notes'],'max_concurrency',2,'model_request_budget',10) AS policy
    FROM legacy
)
INSERT INTO gateway_projects (id,name,background,policy_version,limits,policy)
SELECT project_id,project_id,'fixture',version,policy,policy FROM projects;

INSERT INTO gateway_policy_versions (project_id,version,limits,policy)
SELECT p.id, v.version, p.limits, p.policy FROM gateway_projects p, generate_series(1,p.policy_version) AS v(version);

INSERT INTO gateway_workspaces (project_id,id,name,enabled)
SELECT p.id, workspace.id, workspace.id, true FROM gateway_projects p,
    jsonb_array_elements_text(p.policy->'workspace_ids') AS workspace(id);

INSERT INTO gateway_models (project_id,id,name,endpoint,model,enabled,credential,version)
VALUES ('pw01-alpha','model-notes','Notes','https://example.invalid','notes',true,'fixture',2),
    ('pw01-beta','model-notes','Notes','https://example.invalid','notes',true,'fixture',1);

INSERT INTO gateway_keys (id,project_id,name,role,workspace_ids,token_hash,created_at,revoked_at,expires_at)
SELECT k->>'id', k->>'project_id', k->>'id', 'project', ARRAY(SELECT jsonb_array_elements_text(k->'workspace_ids')),
    sha256(convert_to('gw_project_pw02_' || (k->>'id'),'UTF8')), (d->>'as_of')::timestamptz - interval '2 days',
    (k->>'revoked_at')::timestamptz,
    CASE WHEN k ? 'expires_at' THEN LEAST((k->>'expires_at')::timestamptz, now()-interval '1 day') END
FROM pw02_fixture, jsonb_array_elements(d->'legacy_keys') AS k;

WITH catalog AS (
    SELECT a->>'agent_id' AS id, bool_or((a->>'discoverable')::boolean) AS enabled,
        ARRAY[MIN(a->>'skill_version_id')] AS skills FROM pw02_fixture, jsonb_array_elements(d->'assignments') AS a GROUP BY 1
)
INSERT INTO gateway_company_agents
    (id,name,enabled,capability,model_id,model_route,model_requests,tools,harness,skills,pricing_kind,price_amount_minor,price_currency)
SELECT id,id,enabled,'notes.summarize',CASE WHEN id='agent-summary' THEN 'model-notes' ELSE '' END,
    CASE WHEN id='agent-summary' THEN 'gateway' ELSE 'none' END,(id='agent-summary')::int,'{}','',skills,'free',0,''
FROM catalog;

INSERT INTO gateway_workspace_agents (project_id,workspace_id,agent_id,allow_project_customization)
SELECT a->'legacy_scope'->>0,a->'legacy_scope'->>1,a->>'agent_id',false
FROM pw02_fixture, jsonb_array_elements(d->'assignments') AS a;

WITH revisions AS (
    SELECT a->'legacy_scope'->>0 AS project_id,a->'legacy_scope'->>1 AS workspace_id,a->>'agent_id' AS agent_id,
        (a->>'assignment_revision')::int AS revision FROM pw02_fixture, jsonb_array_elements(d->'assignments') AS a
    UNION ALL SELECT '','',a->>'agent_id',max((a->>'agent_revision')::int)
        FROM pw02_fixture, jsonb_array_elements(d->'assignments') AS a GROUP BY a->>'agent_id'
)
INSERT INTO gateway_release_revisions (project_id,workspace_id,agent_id,revision,published_at,change_reason_code,settings)
SELECT r.project_id,r.workspace_id,r.agent_id,v.revision,r.published_at,'fixture',r.settings
FROM revisions a JOIN gateway_release_revisions r USING (project_id,workspace_id,agent_id),
    generate_series(2,a.revision) AS v(revision);

INSERT INTO gateway_tasks (id,project_id,workspace_id,user_id,key_id,capability,tools,model_id,model_requests,input,
    background,policy_version,status,result_ref,idempotency_key,request_hash,created_at,updated_at,agent_id,agent_snapshot)
SELECT t->>'task_id',t->'legacy_scope'->>0,t->'legacy_scope'->>1,t->>'user_id',t->>'key_id','notes.summarize','{}',
    COALESCE(t->'snapshot'->>'model_id',''),(t->'snapshot'->>'model_id' IS NOT NULL)::int,convert_to((t->'input')::text,'UTF8'),
    'fixture',COALESCE((t->'snapshot'->>'policy_version')::bigint,1),t->>'status',COALESCE(t->>'result_ref',''),
    t->>'idempotency_key',''::bytea,(d->>'as_of')::timestamptz,(d->>'as_of')::timestamptz,
    COALESCE(t->'snapshot'->>'agent_id',''),NULLIF(t->'snapshot','null'::jsonb) || '{"model_route":"gateway"}'::jsonb
FROM pw02_fixture, jsonb_array_elements(d->'tasks') AS t;

INSERT INTO gateway_nodes (id,name,kind,mode,pool_id,capacity,project_ids,token_hash,capabilities,heartbeat_at,model_route)
VALUES ('node-alpha','Alpha','worker','managed','pool-alpha',2,ARRAY['pw01-alpha'],'node-alpha',ARRAY['notes.summarize'],now(),'gateway'),
    ('node-beta','Beta','worker','managed','pool-beta',2,ARRAY['pw01-beta'],'node-beta',ARRAY['notes.summarize'],now(),'gateway');

INSERT INTO gateway_claim_requests (node_id,request_id,requested_task_id)
SELECT t->'attempt'->>'node_id',t->'attempt'->>'attempt_id',t->>'task_id'
FROM pw02_fixture, jsonb_array_elements(d->'tasks') AS t WHERE t ? 'attempt';

INSERT INTO gateway_attempts (id,task_id,node_id,claim_id,lease_version,expires_at,model_version,model_reserved,
    pool_id,model_route,claimed_at,reclaimed_at)
SELECT a->>'attempt_id',t->>'task_id',n.id,a->>'attempt_id',(a->>'lease_version')::bigint,
    greatest((a->>'expires_at')::timestamptz,now()+interval '1 hour'),CASE n.id WHEN 'node-alpha' THEN 2 ELSE 1 END,1,
    n.pool_id,'gateway',(d->>'as_of')::timestamptz,CASE WHEN t->>'status'<>'running' THEN now() END
FROM pw02_fixture CROSS JOIN LATERAL jsonb_array_elements(d->'tasks') AS t
CROSS JOIN LATERAL (SELECT t->'attempt' AS a) AS attempt
JOIN gateway_nodes n ON n.id=a->>'node_id';

UPDATE gateway_tasks t SET attempt_id=a.id FROM gateway_attempts a WHERE a.task_id=t.id;

INSERT INTO gateway_task_charges (task_id,currency,amount_minor,charged_at)
SELECT c->>'task_id',c->>'currency',(c->>'amount_minor')::bigint,(d->>'as_of')::timestamptz
FROM pw02_fixture, jsonb_array_elements(d->'task_fees') AS c;

INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status)
SELECT c->>'attempt_id',c->>'request_id',''::bytea,
    CASE WHEN bool_or(c->>'state'='settled') THEN 'succeeded' ELSE 'pending' END
FROM pw02_fixture, jsonb_array_elements(d->'model_receipts') AS c GROUP BY 1,2;

INSERT INTO gateway_model_ledger (attempt_id,request_id,route_attempt,route_key,project_id,model_id,model_version,model_route,
    reserved_at,period_start,period_end,currency,price_snapshot,reserved_cost_micros,state,outcome,reason_code,estimated_cost_micros)
SELECT a.id,c->>'request_id',(c->>'route_attempt')::int,c->>'route_key',t.project_id,'model-notes',(c->>'model_version')::bigint,
    'gateway',(d->>'as_of')::timestamptz,(c->>'period_start')::timestamptz,(c->>'period_end')::timestamptz,c->>'currency',
    jsonb_build_object('version',(c->>'price_version')::bigint),
    COALESCE((c->>'held_micros')::bigint,(c->>'estimated_cost_micros')::bigint,0),
    c->>'state',c->>'outcome','fixture',(c->>'estimated_cost_micros')::bigint
FROM pw02_fixture CROSS JOIN LATERAL jsonb_array_elements(d->'model_receipts') AS c
JOIN gateway_attempts a ON a.id=c->>'attempt_id' JOIN gateway_tasks t ON t.id=a.task_id WHERE c->>'source'='managed_model';

INSERT INTO gateway_audit (id,at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version,
    actor_kind,actor_id,credential_id,request_id) OVERRIDING SYSTEM VALUE
SELECT (e->>'id')::bigint,(e->>'at')::timestamptz,e->>'action','ok',e->'legacy_scope'->>0,e->'legacy_scope'->>1,'',
    COALESCE(e->>'task_id',''),COALESCE(e->>'attempt_id',''),'','',COALESCE((e->>'policy_version')::bigint,0),
    e->'actor'->>'kind',e->'actor'->>'id',COALESCE(e->>'credential_id',''),COALESCE(e->>'request_id','')
FROM pw02_fixture, jsonb_array_elements(d->'audit') AS e;
