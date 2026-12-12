package testdb

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/lib/pq"
)

func TestAgentGatewaySchema(t *testing.T) {
	db, err := sql.Open("postgres", New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	reject := func(code pq.ErrorCode, query string) {
		t.Helper()
		_, err := db.Exec(query)
		var pg *pq.Error
		if !errors.As(err, &pg) || pg.Code != code {
			t.Fatalf("%s: want SQLSTATE %s, got %v", query, code, err)
		}
	}
	const fk, unique, check = "23503", "23505", "23514"
	exec(`
        INSERT INTO gateway_workspaces(id,name) VALUES ('w','W'),('other','Other');
        INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits)
            VALUES ('w','p','P','','{}',1,'{}'),('w','q','Q','','{}',1,'{}'),('other','p','P','','{}',1,'{}');
        INSERT INTO gateway_consumers(id,workspace_id,project_id) VALUES ('c','w','p'),('d','w','p');
        INSERT INTO gateway_oauth_clients VALUES ('issuer','app','w','p','c',true),('second','app','w','p','d',true);
        INSERT INTO gateway_principals VALUES ('w','p','c','s','service','service','c'),
            ('w','p','c','u','delegated','issuer','user');`)
	reject(check, `UPDATE gateway_consumers SET project_id='q' WHERE id='d'`)
	reject(unique, `INSERT INTO gateway_oauth_clients VALUES ('issuer','app','w','p','d',true)`)
	reject(fk, `INSERT INTO gateway_oauth_clients VALUES ('issuer','another','other','p','c',true)`)
	reject(unique, `INSERT INTO gateway_principals VALUES ('w','p','c','u2','delegated','issuer','user')`)
	reject(fk, `INSERT INTO gateway_principals VALUES ('w','q','c','s','service','service','c')`)

	const key = `INSERT INTO gateway_keys (workspace_id,project_id,name,created_at,expires_at,environment,
        owner_actor_id,owning_team,lineage_id,id,token_hash,consumer_id,supersedes_key_id)
        VALUES ('w','p','demo',now(),now()+interval '1 day','non_prod','owner','team','root',`
	exec(key + `'root','a','c',NULL)`)
	reject(fk, key+`'next','b','d','root')`)
	exec(key + `'next','b','c','root')`)

	const company = `INSERT INTO gateway_company_agents(id,name,enabled,capability,pricing_kind,price_amount_minor,price_currency,kind)
        VALUES ('r','Remote',false,'summary','free',0,'',`
	reject(check, company+`'managed')`)
	exec(company + `'remote')`)
	reject(check, `UPDATE gateway_company_agents SET harness='local' WHERE id='r'`)
	exec(`
        INSERT INTO gateway_remote_agents(agent_id,card_url,connection_mode,timeout_seconds,cost_policy_id)
            VALUES ('r','https://example.invalid/card','direct',60,'fixed');
        INSERT INTO gateway_remote_revisions(agent_id,revision,card_url,connection_mode,timeout_seconds,cost_policy_id,
            endpoint,protocol_version,capabilities,digest)
            SELECT agent_id,n,card_url,connection_mode,timeout_seconds,cost_policy_id,
                'https://example.invalid/http','1.0','{}','digest-'||n
            FROM gateway_remote_agents CROSS JOIN generate_series(1,2) n;
        INSERT INTO gateway_remote_approvals(agent_id,revision,approved_by,review) VALUES ('r',1,'reviewer','{}');
        UPDATE gateway_remote_agents SET approved_revision=1, discovered_revision=2;`)
	reject(fk, `UPDATE gateway_remote_agents SET approved_revision=2`)
	reject(check, `UPDATE gateway_remote_revisions SET digest='changed' WHERE revision=1`)

	const assign = `INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,kind,allow_project_customization,remote_revision)
        VALUES ('w','p','r','remote',false,`
	reject(fk, assign+`1)`)
	exec(`INSERT INTO gateway_agent_grants VALUES ('w','r',true,1,'approved')`)
	reject(fk, assign+`2)`)
	exec(assign + `1)`)

	exec(`
        INSERT INTO gateway_providers(id,kind,name,endpoint,enabled)
            VALUES ('provider','openai_compatible','Provider','https://example.invalid',true);
        INSERT INTO gateway_provider_models(provider_id,model_id) VALUES ('provider','model');
        INSERT INTO gateway_company_agents(id,name,enabled,capability,pricing_kind,price_amount_minor,price_currency,
            provider_id,model_id,model_route,model_requests,tools,harness,skills)
            VALUES ('m','Managed',true,'summary','free',0,'','provider','model','gateway',1,'{}','local','{}');
        INSERT INTO gateway_agent_grants VALUES ('w','m',true,1,'approved');
        INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,provider_id,model_id,company_revision,allow_project_customization)
            VALUES ('w','p','m','provider','model',1,false);
        INSERT INTO gateway_contracts VALUES ('w','p','summary');
        INSERT INTO gateway_contract_versions VALUES ('w','p','summary',1,'{}','{}','{}','{}','none','required',60,'{}');
        INSERT INTO gateway_publications(workspace_id,project_id,id,alias,tool_name)
            VALUES ('w','p','pub','summary','summary'),('w','q','pub','other','summary');`)
	reject(unique, `INSERT INTO gateway_publications(workspace_id,project_id,id,alias,tool_name)
        VALUES ('other','p','pub','summary','summary')`)
	reject(check, `UPDATE gateway_publications SET alias='renamed' WHERE project_id='p'`)
	reject(check, `UPDATE gateway_contract_versions SET timeout_seconds=90`)

	const publish = `INSERT INTO gateway_publication_revisions(workspace_id,project_id,publication_id,revision,
        contract_id,contract_version,agent_id,group_id,strategy,member_count) VALUES ('w',`
	reject(fk, publish+`'q','pub',1,'summary',1,NULL,'g','ordered',1)`)
	reject(check, publish+`'p','pub',1,'summary',1,'r','g','ordered',1)`)
	const direct = publish + `'p','pub',1,'summary',1,'r',NULL,'ordered',1);`
	reject(check, direct)
	reject(check, direct+`INSERT INTO gateway_publication_members VALUES ('w','p','pub',1,'m',1,'managed',1,1,NULL)`)
	// Each multi-statement query commits as a unit, including the deferred count check.
	exec(direct + `
        INSERT INTO gateway_publication_members VALUES ('w','p','pub',1,'r',1,'remote',1,NULL,1);
        UPDATE gateway_publications SET enabled=true,current_revision=1 WHERE project_id='p';`)
	exec(publish + `'p','pub',2,'summary',1,NULL,'g','round_robin',2);
        INSERT INTO gateway_publication_members VALUES ('w','p','pub',2,'r',1,'remote',1,NULL,1),
            ('w','p','pub',2,'m',2,'managed',1,1,NULL);
        UPDATE gateway_publications SET current_revision=2 WHERE project_id='p';`)
	reject(fk, `UPDATE gateway_publications SET current_revision=2 WHERE project_id='q'`)
	reject(check, `DELETE FROM gateway_publication_members WHERE revision=1`)

	// A newly approved endpoint needs its own assignment snapshot.
	exec(`INSERT INTO gateway_remote_approvals(agent_id,revision,approved_by,review) VALUES ('r',2,'reviewer','{}');
        UPDATE gateway_remote_agents SET approved_revision=2 WHERE agent_id='r';
        UPDATE gateway_project_agents SET remote_revision=2 WHERE agent_id='r';`)
	reject(check, publish+`'p','pub',3,'summary',1,'r',NULL,'ordered',1);
        INSERT INTO gateway_publication_members VALUES ('w','p','pub',3,'r',1,'remote',1,NULL,2)`)
}
