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
            VALUES ('w','p','P','','{}',1,'{}'),('w','q','Q','','{}',1,'{}');
        INSERT INTO gateway_policy_versions VALUES ('w','p',1,'{}','{}');
        INSERT INTO gateway_consumers(id,workspace_id,project_id) VALUES ('c','w','p');
        INSERT INTO gateway_principals VALUES ('w','p','c','u','delegated','issuer','user'),
            ('w','p','c','v','delegated','issuer','other');
        INSERT INTO gateway_contexts VALUES ('w','p','c','u','ctx'),('w','p','c','v','other');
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
        UPDATE gateway_remote_agents SET approved_revision=1;
        INSERT INTO gateway_agent_grants VALUES ('w','r',true,1,'approved');
        INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,kind,allow_project_customization,remote_revision)
            VALUES ('w','p','r','remote',false,1);
        INSERT INTO gateway_contracts VALUES ('w','p','summary');
        INSERT INTO gateway_contract_versions VALUES ('w','p','summary',1,'{}','{}','{}','{}','none','required',60,'{}');
        INSERT INTO gateway_publications(workspace_id,project_id,id,alias,tool_name) VALUES ('w','p','pub','summary','summary');
        INSERT INTO gateway_publication_revisions(workspace_id,project_id,publication_id,revision,
            contract_id,contract_version,agent_id,strategy,member_count)
            SELECT 'w','p','pub',n,'summary',1,'r','ordered',1 FROM generate_series(1,2) n;
        INSERT INTO gateway_publication_members SELECT 'w','p','pub',n,'r',1,'remote',1,NULL,1
            FROM generate_series(1,2) n;`)
	run(fk, `INSERT INTO gateway_contexts VALUES ('w','q','c','u','ctx')`)

	const task = `INSERT INTO gateway_tasks(workspace_id,project_id,user_id,capability,tools,model_requests,
        input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at,
        id,consumer_id,principal_id,publication_id,publication_revision,a2a_context_id)
        VALUES ('w','p','actor','summary','{}',0,'','',1,'queued','same','hash',now(),now(),`
	run(ok, task+`'internal',NULL,NULL,NULL,NULL,NULL)`)
	run(check, task+`'partial','c','u',NULL,NULL,'ctx')`)
	run(fk, task+`'wrong','c','v','pub',1,'ctx')`)
	run(fk, task+`'missing','c','u','pub',3,'ctx')`)
	run(ok, task+`'a','c','u','pub',1,'ctx')`)
	run(ok, task+`'b','c','u','pub',2,'ctx')`)
	run(ok, task+`'other','c','v','pub',1,'other')`)
	run(check, `UPDATE gateway_tasks SET key_lineage_id='fake' WHERE id='a'`)

	const msg = `INSERT INTO gateway_messages(workspace_id,project_id,consumer_id,principal_id,
        publication_id,message_id,task_id,seq,action,request_hash) VALUES ('w','p','c',`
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
}
