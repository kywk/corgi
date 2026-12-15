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
            VALUES ('w',` + projectA + `,'P','','{}',1,'{}'),('w',` + projectB + `,'Q','','{}',1,'{}'),('other',` + projectA + `,'P','','{}',1,'{}');
        INSERT INTO gateway_access_clients(workspace_id,id,enabled,name) VALUES ('w','ac_service',true,'service');
        INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
        VALUES ('w','ac_service',` + projectA + `,true,'{invoke,resume,read}','{*}');
        INSERT INTO gateway_consumers(access_client_id,id,workspace_id,project_id) VALUES ('ac_service','c','w',` + projectA + `),('ac_service','d','w',` + projectA + `);
        INSERT INTO gateway_oauth_clients VALUES ('issuer','app','w',` + projectA + `,'c',true),('second','app','w',` + projectA + `,'d',true);
        INSERT INTO gateway_principals VALUES ('w',` + projectA + `,'c','s','service','service','c'),
            ('w',` + projectA + `,'c','u','delegated','issuer','user');`)
	reject(check, `UPDATE gateway_consumers SET project_id=`+projectB+` WHERE id='d'`)
	reject(unique, `INSERT INTO gateway_oauth_clients VALUES ('issuer','app','w',`+projectA+`,'d',true)`)
	reject(fk, `INSERT INTO gateway_oauth_clients VALUES ('issuer','another','other',`+projectA+`,'c',true)`)
	reject(unique, `INSERT INTO gateway_principals VALUES ('w',`+projectA+`,'c','u2','delegated','issuer','user')`)
	reject(fk, `INSERT INTO gateway_principals VALUES ('w',`+projectB+`,'c','s','service','service','c')`)

	exec(keyFixture)
	const submission = `INSERT INTO gateway_registrations(workspace_id,project_id,access_client_id,id,operation_id,consumer_id,lineage_id,key_id)
        VALUES ('w',` + projectA + `,'ac_keys','reg_retire','op','grant-a','family',`
	reject(fk, submission+`'unrelated')`)
	exec(submission + `'next')`)
	reject(check, `UPDATE gateway_key_lineages SET access_client_id='ac_service' WHERE lineage_id='family'`)
	reject(check, `UPDATE gateway_consumers SET access_client_id='ac_keys' WHERE id='c'`)
	reject(fk, `INSERT INTO gateway_consumers(access_client_id,id,workspace_id,project_id,lineage_id)
        VALUES ('ac_service','mismatch','w',`+projectB+`,'second')`)
	exec(`INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id)
        VALUES ('w','ac_service',` + projectB + `)`)
	reject(fk, `INSERT INTO gateway_consumers(access_client_id,id,workspace_id,project_id,lineage_id)
        VALUES ('ac_service','mismatch','w',`+projectB+`,'second')`)
	reject(check, `INSERT INTO gateway_registration_namespaces VALUES ('w',`+projectA+`,'system.child')`)
	exec(`INSERT INTO gateway_registration_namespaces VALUES ('w',` + projectA + `,'erp.team');
        INSERT INTO gateway_namespace_grants VALUES ('w',` + projectA + `,'erp.team','ac_keys',false,true,false)`)
	reject(fk, `INSERT INTO gateway_namespace_grants VALUES ('w',`+projectB+`,'erp.team','ac_keys',true,true,true)`)
	reject(fk, `INSERT INTO gateway_consumers(access_client_id,id,workspace_id,project_id,lineage_id) VALUES ('ac_keys','outside','other',`+projectA+`,'family')`)
	reject(fk, `INSERT INTO gateway_oauth_clients VALUES ('issuer','bad','w',`+projectA+`,'grant-a',true)`)
	reject(unique, `INSERT INTO gateway_consumers(access_client_id,id,workspace_id,project_id,lineage_id) VALUES ('ac_keys','duplicate','w',`+projectA+`,'family')`)
	reject(check, `UPDATE gateway_consumers SET lineage_id='second' WHERE id='grant-a'`)
	reject(check, `UPDATE gateway_keys SET lineage_id='second' WHERE id='first'`)
	reject(check, `UPDATE gateway_consumers SET enabled=false,create_subproject=true WHERE id='grant-a'`)
	const key = `INSERT INTO gateway_keys(workspace_id,expires_at,token_mask,lineage_id,id,token_hash,supersedes_key_id)
        VALUES ('w',now()+interval '1 day','masked',`
	reject(fk, key+`'family','bad','z','unrelated')`)
	reject(unique, key+`'family','duplicate','a','next')`)
	reject(unique, key+`'family','another','z',NULL)`)
	exec(`INSERT INTO gateway_key_cost_alerts VALUES ('w',` + projectA + `,'family','USD','day','100')`)
	reject(fk, `INSERT INTO gateway_key_cost_alerts VALUES ('w',`+projectB+`,'second','USD','day','100')`)

	// Issuance checks the final grant set. Later revocation may leave zero grants.
	reject(check, `INSERT INTO gateway_key_lineages(access_client_id,workspace_id,lineage_id,name,environment,owner_actor_id,owning_team)
        VALUES ('ac_keys','w','empty','demo','non_prod','owner','team');
        INSERT INTO gateway_keys(workspace_id,lineage_id,id,token_hash,token_mask,expires_at)
        VALUES ('w','empty','orphan','z','masked',now()+interval '1 day')`)
	exec(`UPDATE gateway_consumers SET enabled=false WHERE lineage_id='family';
        UPDATE gateway_key_lineages SET revoked_at=now() WHERE lineage_id='family'`)
	reject(check, `UPDATE gateway_key_lineages SET revoked_at=NULL WHERE lineage_id='family'`)
	const request = `INSERT INTO gateway_key_requests(id,workspace_id,name,owner_actor_id,owning_team,description,
        status,requested_by,requester_kind,requested_at,request_expires_at)
        VALUES ('req','w','demo','owner','team','demo','pending','owner','ldap',now(),now()+interval '1 day');`
	exec(request + `INSERT INTO gateway_key_request_grants(workspace_id,request_id,project_id,enabled,actions,targets)
        VALUES ('w','req',` + projectA + `,true,'{read}','{summary}'),('w','req',` + projectB + `,true,'{invoke}','{*}')`)
	reject(fk, `UPDATE gateway_key_requests SET access_client_id='ac_missing'`)
	exec(`UPDATE gateway_key_requests SET access_client_id='ac_keys'`)
	reject(fk, `INSERT INTO gateway_key_request_grants VALUES ('other','req',`+projectA+`,true,'{read}','{*}',false)`)
	reject(check, `UPDATE gateway_key_requests SET status='approved',decided_by='owner',decided_at=now()`)
	exec(`UPDATE gateway_key_requests SET status='approved',decided_by='reviewer',decided_at=now();
        INSERT INTO gateway_key_reviews(id,workspace_id,lineage_id,due_at) VALUES ('review','w','second',now())`)
	reject(unique, `INSERT INTO gateway_key_reviews(id,workspace_id,lineage_id,due_at) VALUES ('repeat','w','second',now())`)
	reject(fk, `INSERT INTO gateway_key_reviews(id,workspace_id,lineage_id,due_at) VALUES ('outside','other','second',now())`)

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
        VALUES ('w',` + projectA + `,'r','remote',false,`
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
            VALUES ('w',` + projectA + `,'m','provider','model',1,false);
        INSERT INTO gateway_contracts VALUES ('w',` + projectA + `,'summary');
        INSERT INTO gateway_contract_versions VALUES ('w',` + projectA + `,'summary',1,'{}','{}','{}','{}','none','required',60,'{}');
        INSERT INTO gateway_publications(workspace_id,project_id,id,alias,tool_name)
            VALUES ('w',` + projectA + `,'pub','summary','summary'),('w',` + projectB + `,'pub','summary','summary');`)
	reject(unique, `INSERT INTO gateway_publications(workspace_id,project_id,id,alias,tool_name)
        VALUES ('w',`+projectA+`,'duplicate','summary','another')`)
	reject(check, `UPDATE gateway_publications SET alias='renamed' WHERE project_id=`+projectA+``)
	reject(check, `UPDATE gateway_contract_versions SET timeout_seconds=90`)

	const publish = `INSERT INTO gateway_publication_revisions(workspace_id,project_id,publication_id,revision,
        contract_id,contract_version,agent_id,group_id,strategy,member_count) VALUES ('w',`
	reject(fk, publish+projectB+`,'pub',1,'summary',1,NULL,'g','ordered',1)`)
	reject(check, publish+projectA+`,'pub',1,'summary',1,'r','g','ordered',1)`)
	const direct = publish + projectA + `,'pub',1,'summary',1,'r',NULL,'ordered',1);`
	reject(check, direct)
	reject(check, direct+`INSERT INTO gateway_publication_members VALUES ('w',`+projectA+`,'pub',1,'m',1,'managed',1,1,NULL)`)
	// Each multi-statement query commits as a unit, including the deferred count check.
	exec(direct + `
        INSERT INTO gateway_publication_members VALUES ('w',` + projectA + `,'pub',1,'r',1,'remote',1,NULL,1);
        UPDATE gateway_publications SET enabled=true,current_revision=1 WHERE project_id=` + projectA + `;`)
	exec(publish + projectA + `,'pub',2,'summary',1,NULL,'g','round_robin',2);
        INSERT INTO gateway_publication_members VALUES ('w',` + projectA + `,'pub',2,'r',1,'remote',1,NULL,1),
            ('w',` + projectA + `,'pub',2,'m',2,'managed',1,1,NULL);
        UPDATE gateway_publications SET current_revision=2 WHERE project_id=` + projectA + `;`)
	reject(fk, `UPDATE gateway_publications SET current_revision=2 WHERE project_id=`+projectB+``)
	reject(check, `DELETE FROM gateway_publication_members WHERE revision=1`)

	// A newly approved endpoint needs its own assignment snapshot.
	exec(`INSERT INTO gateway_remote_approvals(agent_id,revision,approved_by,review) VALUES ('r',2,'reviewer','{}');
        UPDATE gateway_remote_agents SET approved_revision=2 WHERE agent_id='r';
        UPDATE gateway_project_agents SET remote_revision=2 WHERE agent_id='r';`)
	reject(check, publish+projectA+`,'pub',3,'summary',1,'r',NULL,'ordered',1);
        INSERT INTO gateway_publication_members VALUES ('w',`+projectA+`,'pub',3,'r',1,'remote',1,NULL,2)`)
}

const keyFixture = `
    INSERT INTO gateway_access_clients(workspace_id,id,enabled,name) VALUES ('w','ac_keys',true,'shared');
    INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
        VALUES ('w','ac_keys',` + projectA + `,true,'{read,invoke}','{*}'),
               ('w','ac_keys',` + projectB + `,true,'{invoke}','{*}');
    INSERT INTO gateway_key_lineages(access_client_id,workspace_id,lineage_id,name,environment,owner_actor_id,owning_team)
        VALUES ('ac_keys','w','family','demo','non_prod','owner','team'),('ac_keys','w','second','demo','non_prod','owner','team');
    INSERT INTO gateway_consumers(access_client_id,id,workspace_id,project_id,lineage_id,enabled,actions,targets)
        VALUES ('ac_keys','grant-a','w',` + projectA + `,'family',true,'{read}','{summary}'),
               ('ac_keys','grant-b','w',` + projectB + `,'family',true,'{invoke}','{*}'),
               ('ac_keys','grant-c','w',` + projectA + `,'second',true,'{read}','{*}');
    INSERT INTO gateway_keys(workspace_id,expires_at,token_mask,lineage_id,id,token_hash,supersedes_key_id)
        VALUES ('w',now()+interval '1 day','masked','family','first','a',NULL),
               ('w',now()+interval '1 day','masked','family','next','b','first'),
               ('w',now()+interval '1 day','masked','second','unrelated','c',NULL);`

// Quoted SQL literals shared by the schema fixtures.
const projectA = `'prj_00000000-0000-4000-8000-000000000001'`
const projectB = `'prj_00000000-0000-4000-8000-000000000002'`
