package testdb

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/lib/pq"
)

func TestAgentTasksSchema(t *testing.T) {
	db, err := sql.Open("postgres", New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := func(want pq.ErrorCode, query string) {
		t.Helper()
		_, err := db.Exec(query)
		if want == "" && err == nil {
			return
		}
		var pg *pq.Error
		if !errors.As(err, &pg) || pg.Code != want {
			t.Fatalf("%s: want SQLSTATE %q, got %v", query, want, err)
		}
	}
	const ok, fk, unique, check = "", "23503", "23505", "23514"
	run(ok, `
        INSERT INTO gateway_workspaces(id,name) VALUES ('w','W');
        INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits)
            VALUES ('w',`+projectA+`,'P','','{}',1,'{}'),('w',`+projectB+`,'Q','','{}',1,'{}');
        INSERT INTO gateway_policy_versions VALUES ('w',`+projectA+`,1,'{}','{}');
        INSERT INTO gateway_access_clients(workspace_id,id,enabled,name) VALUES ('w','ac_service',true,'service');
        INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
        VALUES ('w','ac_service',`+projectA+`,true,'{invoke,resume,read}','{*}');
        INSERT INTO gateway_consumers(access_client_id,id,workspace_id,project_id) VALUES ('ac_service','c','w',`+projectA+`);
        INSERT INTO gateway_principals VALUES ('w',`+projectA+`,'c','u','delegated','issuer','user'),
            ('w',`+projectA+`,'c','v','delegated','issuer','other');
        INSERT INTO gateway_contexts VALUES ('w',`+projectA+`,'c','u','ctx'),('w',`+projectA+`,'c','v','other');
`+remoteAgentFixture+`
        INSERT INTO gateway_agent_grants VALUES ('w','r',true,1,'approved');
        INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,kind,allow_project_customization,remote_revision)
            VALUES ('w',`+projectA+`,'r','remote',false,1);
        INSERT INTO gateway_contracts VALUES ('w',`+projectA+`,'summary');
        INSERT INTO gateway_contract_versions VALUES ('w',`+projectA+`,'summary',1,'{}','{}','{}','{}','none','required',60,'{}');
        INSERT INTO gateway_publications(workspace_id,project_id,id,alias,tool_name) VALUES ('w',`+projectA+`,'pub','summary','summary');
        INSERT INTO gateway_publication_revisions(workspace_id,project_id,publication_id,revision,
            contract_id,contract_version,agent_id,strategy,member_count)
            SELECT 'w',`+projectA+`,'pub',n,'summary',1,'r','ordered',1 FROM generate_series(1,2) n;
        INSERT INTO gateway_publication_members SELECT 'w',`+projectA+`,'pub',n,'r',1,'remote',1,NULL,1
            FROM generate_series(1,2) n;`)
	run(fk, `INSERT INTO gateway_contexts VALUES ('w',`+projectB+`,'c','u','ctx')`)

	const task = `INSERT INTO gateway_tasks(workspace_id,project_id,user_id,capability,tools,model_requests,
        input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at,
        id,consumer_id,principal_id,publication_id,publication_revision,a2a_context_id)
        VALUES ('w',` + projectA + `,'actor','summary','{}',0,'','',1,'queued','same','hash',now(),now(),`
	run(ok, task+`'internal',NULL,NULL,NULL,NULL,NULL)`)
	run(check, `UPDATE gateway_tasks SET source_key_id='forged' WHERE id='internal'`)
	run(check, `UPDATE gateway_tasks SET subproject_prices='{}' WHERE id='internal'`)
	run(check, task+`'partial','c','u',NULL,NULL,'ctx')`)
	run(fk, task+`'wrong','c','v','pub',1,'ctx')`)
	run(fk, task+`'missing','c','u','pub',3,'ctx')`)
	run(ok, task+`'a','c','u','pub',1,'ctx')`)
	run(ok, task+`'b','c','u','pub',2,'ctx')`)
	run(ok, task+`'other','c','v','pub',1,'other')`)
	run(check, `UPDATE gateway_tasks SET key_lineage_id='fake' WHERE id='a'`)

	const msg = `INSERT INTO gateway_messages(workspace_id,project_id,consumer_id,principal_id,
        publication_id,message_id,task_id,seq,action,request_hash) VALUES ('w',` + projectA + `,'c',`
	run(ok, msg+`'u','pub','m','a',1,'send','hash')`)
	run(unique, msg+`'u','pub','m','b',1,'send','different')`)
	run(ok, msg+`'v','pub','m','other',1,'send','hash')`)
	run(fk, msg+`'v','pub','x','a',2,'input','hash')`)
	run(check, `INSERT INTO gateway_resumes VALUES ('a','x','hash')`)
	run(ok, `UPDATE gateway_tasks SET status='waiting_auth' WHERE id='a'`)
	run(ok, msg+`'u','pub','x','a',2,'auth','hash')`)
	run(unique, msg+`'u','pub','x','a',3,'input','hash')`)
	run(unique, msg+`'u','pub','y','a',2,'input','hash')`)

	const attempt = `INSERT INTO gateway_attempts(id,task_id,kind,attempt_no) VALUES ('att','a','remote',1);`
	const remote = `INSERT INTO gateway_remote_attempts(attempt_id,agent_id,dispatch_id,remote_revision)
        VALUES ('att','r','dispatch',`
	run(fk, attempt)
	run(check, attempt+remote+`2)`)
	run(ok, attempt+remote+`1)`)
	checkRegistrationSchema(t, run)
	var occupied bool
	if err := db.QueryRow(`SELECT EXISTS (SELECT FROM gateway_pool_occupancy)`).Scan(&occupied); err != nil || occupied {
		t.Fatalf("remote attempt occupied a node pool: occupied=%v err=%v", occupied, err)
	}
	run(check, `UPDATE gateway_attempts SET lease_version=1 WHERE id='att'`)
	run(check, `UPDATE gateway_attempts SET model_used=0 WHERE id='att'`)
	run(fk, `UPDATE gateway_tasks SET attempt_id='att' WHERE id='b'`)
	const next = `INSERT INTO gateway_attempts(id,task_id,kind,attempt_no) VALUES ('next','a','remote',`
	run(unique, next+`2)`)
	run(ok, `UPDATE gateway_attempts SET reclaimed_at=now() WHERE id='att'`)
	run(unique, next+`1)`)
	run(ok, `UPDATE gateway_tasks SET status='rejected' WHERE id='a'`)
	run(check, `UPDATE gateway_tasks SET status='queued' WHERE id='a'`)
	var version int64
	if err := db.QueryRow(`SELECT version FROM gateway_tasks WHERE id='a'`).Scan(&version); err != nil || version != 3 {
		t.Fatalf("expected two state transitions, version=%d err=%v", version, err)
	}

	run(ok, keyFixture+`
        INSERT INTO gateway_principals VALUES ('w',`+projectA+`,'grant-a','svc','service','service','grant-a');
        INSERT INTO gateway_contexts VALUES ('w',`+projectA+`,'grant-a','svc','service-ctx');
        INSERT INTO gateway_push_destinations VALUES
            ('dest','w',`+projectA+`,'grant-a','pub','https://example.invalid/events',now()+interval '1 day',true),
            ('other','w',`+projectA+`,'grant-c','pub','https://example.invalid/events',now()+interval '1 day',true);`)
	const keyed = `INSERT INTO gateway_tasks(workspace_id,project_id,user_id,capability,tools,model_requests,
        input,background,policy_version,status,created_at,updated_at,id,consumer_id,principal_id,publication_id,
        publication_revision,a2a_context_id,key_lineage_id,key_id)
        VALUES ('w',` + projectA + `,'svc','summary','{}',0,'','',1,'queued',now(),now(),
            'key-task','grant-a','svc','pub',1,'service-ctx',`
	run(fk, keyed+`NULL,NULL)`)
	run(fk, keyed+`'second','unrelated')`)
	run(fk, keyed+`'family','unrelated')`)
	run(ok, keyed+`'family','first')`)
	const subscribe = `INSERT INTO gateway_task_subscriptions(task_id,workspace_id,project_id,user_id,
        consumer_id,principal_id,destination_id,push_key_id)
        VALUES ('key-task','w',` + projectA + `,'svc','grant-a','svc',`
	run(fk, subscribe+`'other','next')`)
	run(fk, subscribe+`'dest','unrelated')`)
	run(check, subscribe+`'dest',NULL)`)
	run(ok, subscribe+`'dest','next')`)
	run(check, `UPDATE gateway_task_subscriptions SET push_key_id='first'`)
	assertPush := func(want bool) {
		t.Helper()
		var active bool
		err := db.QueryRow(`SELECT EXISTS(SELECT FROM gateway_active_push WHERE task_id='key-task')`).Scan(&active)
		if err != nil || active != want {
			t.Fatalf("push active=%v want=%v err=%v", active, want, err)
		}
	}
	run(ok, `UPDATE gateway_keys SET revoked_at=now() WHERE id='first';
        UPDATE gateway_consumers SET enabled=false WHERE id='grant-b'`)
	assertPush(true)
	run(ok, `UPDATE gateway_consumers SET enabled=false WHERE id='grant-a'`)
	assertPush(false)
	run(ok, `UPDATE gateway_consumers SET enabled=true,targets='{other}' WHERE id='grant-a'`)
	assertPush(false)
	run(ok, `UPDATE gateway_consumers SET targets='{*}',actions='{invoke}' WHERE id='grant-a'`)
	assertPush(false)
	run(ok, `UPDATE gateway_consumers SET actions='{read}' WHERE id='grant-a';
        UPDATE gateway_key_lineages SET suspended_at=now() WHERE lineage_id='family'`)
	assertPush(false)
	run(ok, `UPDATE gateway_key_lineages SET suspended_at=NULL WHERE lineage_id='family'`)
	assertPush(true)
	run(ok, `UPDATE gateway_push_destinations SET enabled=false WHERE id='dest'`)
	assertPush(false)
	run(ok, `UPDATE gateway_push_destinations SET enabled=true WHERE id='dest';
        UPDATE gateway_keys SET revoke_after=now() WHERE id='next'`)
	assertPush(false)
}

const remoteAgentFixture = `
        INSERT INTO gateway_company_agents(id,name,enabled,capability,pricing_kind,price_amount_minor,price_currency,kind)
            VALUES ('r','Remote',false,'summary','free',0,'','remote');
        INSERT INTO gateway_remote_agents(agent_id,card_url,connection_mode,timeout_seconds,cost_policy_id)
            VALUES ('r','https://example.invalid/card','direct',60,'fixed');
        INSERT INTO gateway_remote_revisions(agent_id,revision,card_url,connection_mode,timeout_seconds,cost_policy_id,
            endpoint,protocol_version,capabilities,digest)
            SELECT agent_id,n,card_url,connection_mode,timeout_seconds,cost_policy_id,
                'https://example.invalid/http','1.0','{}','digest-'||n
            FROM gateway_remote_agents CROSS JOIN generate_series(1,2) n;
        INSERT INTO gateway_remote_approvals(agent_id,revision,approved_by,review)
            VALUES ('r',1,'reviewer','{}'),('r',2,'reviewer','{}');
        UPDATE gateway_remote_agents SET approved_revision=1;`
