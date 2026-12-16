package testdb

import (
	"fmt"
	"testing"
)

const transferChild = `'prj_00000000-0000-4000-8000-000000000003'`

func TestSubprojectTransfers(t *testing.T) {
	const ok, check, fk, duplicate = "", "23514", "23503", "23505"
	run, assert := subprojectDB(t)
	run(ok, `INSERT INTO gateway_workspaces(id,name) VALUES ('w','Source'),('b','Target');
        INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits,status)
        VALUES ('w',`+projectA+`,'Parent','','{}',1,'{}','active'),('w',`+projectB+`,'Other','','{}',1,'{}','active'),
            ('w',`+transferChild+`,'Child','','{}',1,'{}','suspended'),('b',`+transferChild+`,'Child','','{}',1,'{}','suspended');
        `+keyFixture+remoteAgentFixture+`
        INSERT INTO gateway_access_clients(workspace_id,id,name) VALUES ('b','ac_keys','shared');
        INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,external_id,creator_access_client_id)
        VALUES ('w',`+transferChild+`,'w',`+projectA+`,'example','ac_keys');`+approval("'w',"+projectA+",'ac_keys'"))
	assert(`SELECT availability_offset=0 FROM gateway_subprojects`)
	run(check, `UPDATE gateway_subprojects SET availability_offset=-1`)
	run(check, `UPDATE gateway_subprojects SET workspace_id='b',epoch=2`)
	run(check, `INSERT INTO gateway_subproject_access(source_workspace_id,access_client_id,project_id,independent)
        VALUES ('b','ac_keys',`+transferChild+`,true)`)
	const request = `INSERT INTO gateway_subproject_transfers(transfer_id,project_id,source_workspace_id,
        target_workspace_id,epoch,revision,requested_by,status,reason,requirements,running_tasks,idempotency_key,accept_immediately)
        VALUES ($1,` + transferChild + `,$2,$3,1,2,'admin','pending','move',1,1,$4,false)`
	run(check, request, "same", "w", "w", "r")
	run(fk, request, "wrong", "b", "w", "r")
	run(fk, request, "missing", "w", "unknown", "r")
	run(ok, localBinding("w", 1))
	run(ok, submitChild("w", 1, "first", "one"))
	const subscribe = `INSERT INTO gateway_task_subscriptions(task_id,workspace_id,project_id,user_id,consumer_id,principal_id,destination_id)
        VALUES ('one','w',` + transferChild + `,'svc','local1','svc','dest')`
	run(ok, `INSERT INTO gateway_push_destinations VALUES
        ('dest','w',`+transferChild+`,'local1','pub','https://example.invalid/events',now()+interval '1 day',true)`)
	run(ok, subscribe)
	run(ok, request, "reject", "w", "b", "r")
	run(duplicate, request, "another", "w", "b", "other")
	run(check, `UPDATE gateway_subproject_transfers SET revision=9`)
	run(check, `UPDATE gateway_subproject_transfers SET status='accepted'`)
	run(ok, `UPDATE gateway_subproject_transfers SET status='rejected',decided_by='reviewer',decided_at=now(),decision_reason='no'`)
	run(check, `UPDATE gateway_subproject_transfers SET status='accepted'`)
	run(duplicate, request, "replay", "w", "b", "r")
	run(ok, request, "cancel", "w", "b", "c")
	run(ok, `UPDATE gateway_subproject_transfers SET status='cancelled',decided_by='admin',decided_at=now() WHERE status='pending'`)
	run(ok, request, "accept", "w", "b", "a")
	const accept = `UPDATE gateway_subproject_transfers SET status='accepted',decided_by='reviewer',decided_at=now()
        WHERE status='pending';`
	run(check, accept)
	run(ok, accept+transferTo("b", 2))
	run(check, submitChild("w", 1, "first", "stale"))
	assert(`SELECT dispatchable FROM gateway_task_bindings('one')`)
	run(ok, localBinding("b", 2))
	run(fk, submitChild("b", 2, "unrelated", "wrong-lineage"))
	run(ok, `UPDATE gateway_subproject_access SET denied=true`)
	run(check, submitChild("b", 2, "first", "denied"))
	run(ok, `UPDATE gateway_subproject_access SET denied=false`)
	run(ok, submitChild("b", 2, "next", "two"))
	run(check, `UPDATE gateway_tasks SET source_workspace_id='b'`)
	run(ok, `INSERT INTO gateway_subproject_transfers(transfer_id,project_id,source_workspace_id,
        target_workspace_id,epoch,revision,requested_by,status,reason,requirements,running_tasks,idempotency_key,
        accept_immediately,decided_at,decided_by)
        VALUES ('return',`+transferChild+`,'b','w',2,4,'admin','accepted','return',1,1,'a',true,now(),'admin');`+transferTo("w", 3))
	run(check, subscribe)
	run(check, `UPDATE gateway_task_subscriptions SET cancelled_at=NULL`)
	run(check, `INSERT INTO gateway_subproject_bindings
        SELECT workspace_id,project_id,epoch,local_access_client_id,parent_workspace_id,parent_project_id,access_client_id,
            requirement_id,requirement_revision,inherited_id,binding_id,binding_revision,9
        FROM gateway_subproject_bindings WHERE epoch=1`)
	run(check, submitChild("b", 2, "next", "stale"))
	assert(`SELECT count(*)=2 AND bool_and(dispatchable) FROM gateway_execution_bindings`)
	assert(`SELECT NOT EXISTS (SELECT FROM gateway_subprojects JOIN gateway_subproject_mappings USING(project_id,epoch))`)
	run(ok, `UPDATE gateway_tasks SET status='succeeded';
        INSERT INTO gateway_task_charges(task_id,amount_minor,currency,charged_at)
        VALUES ('two',500,'TWD',now()),('one',1000,'TWD',now())`)
	run(duplicate, `INSERT INTO gateway_task_charges SELECT * FROM gateway_task_charges WHERE task_id='one'`)
	run(check, `UPDATE gateway_task_charges SET amount_minor=1`)
	assert(`SELECT array_agg(t.workspace_id ORDER BY t.subproject_epoch)=ARRAY['w','b']
        AND array_agg(c.amount_minor ORDER BY t.subproject_epoch)=ARRAY[1000,500]::bigint[]
        AND bool_and(t.source_workspace_id='w' AND t.key_id IS NULL AND c.key_id=t.source_key_id
            AND c.key_lineage_id='family' AND t.source_consumer_id='grant-a')
        FROM gateway_tasks t JOIN gateway_task_charges c ON t.id=c.task_id`)
}

func transferTo(target string, epoch int) string {
	return fmt.Sprintf(`
        UPDATE gateway_projects SET status='suspended' WHERE id=%[3]s;
        UPDATE gateway_task_subscriptions SET cancelled_at=now() WHERE cancelled_at IS NULL;
        UPDATE gateway_publications SET enabled=false;
        UPDATE gateway_access_clients SET enabled=false WHERE subproject_local;
        UPDATE gateway_binding_revisions SET status='retired',is_default=false WHERE status='enabled';
        UPDATE gateway_subproject_access SET revision=revision+1,can_rename=false,can_archive=false;
        UPDATE gateway_subprojects SET workspace_id='%[1]s',epoch=%[2]d,revision=revision+1,activated=false;
        UPDATE gateway_subproject_epochs SET ended_at=now() WHERE ended_at IS NULL;
        INSERT INTO gateway_subproject_epochs(workspace_id,project_id,epoch,started_at,actor_id)
        VALUES ('%[1]s',%[3]s,%[2]d,now(),'admin')`, target, epoch, transferChild)
}

func approval(scope string) string {
	return fmt.Sprintf(`
        INSERT INTO gateway_registration_candidates(workspace_id,project_id,access_client_id,id,kind,full_name,behavior_hash,declaration,status)
        VALUES (%[1]s,'agent','agent','reader','sha256:'||repeat('a',64),'{}','approved');
        INSERT INTO gateway_agent_requirements VALUES (%[1]s,'req','reader');
        INSERT INTO gateway_requirement_revisions VALUES (%[1]s,'req',1,'agent','sha256:'||repeat('a',64));`, scope)
}

func localBinding(ws string, epoch int) string {
	project := "'" + ws + "'," + transferChild
	scope := project + ",'ac_local'"
	return fmt.Sprintf(`
        INSERT INTO gateway_policy_versions VALUES (%[1]s,1,'{}','{}');
        INSERT INTO gateway_access_clients(workspace_id,id,name,subproject_local,enabled) VALUES ('%[3]s','ac_local','local',true,true);
        INSERT INTO gateway_access_client_projects(workspace_id,project_id,access_client_id,enabled,actions,targets)
        VALUES (%[2]s,true,'{invoke}','{*}');
        INSERT INTO gateway_consumers(workspace_id,project_id,access_client_id,id,enabled)
        VALUES (%[2]s,'local%[4]d',true);
        INSERT INTO gateway_subproject_mappings VALUES ('w','ac_keys',%[5]s,%[4]d,'%[3]s','ac_local','local%[4]d');
        INSERT INTO gateway_principals VALUES (%[1]s,'local%[4]d','svc','service','subproject','grant-a');
        INSERT INTO gateway_contexts VALUES (%[1]s,'local%[4]d','svc','ctx');
        INSERT INTO gateway_agent_grants VALUES ('%[3]s','r',true,1,'approved');
        INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,kind,allow_project_customization,remote_revision)
        VALUES (%[1]s,'r','remote',false,1);
        INSERT INTO gateway_contracts VALUES (%[1]s,'summary');
        INSERT INTO gateway_contract_versions VALUES (%[1]s,'summary',1,'{}','{}','{}','{}','none','required',60,'{}');
        INSERT INTO gateway_publications(workspace_id,project_id,id,alias,tool_name) VALUES (%[1]s,'pub','summary','summary');
        INSERT INTO gateway_publication_revisions(workspace_id,project_id,publication_id,revision,contract_id,contract_version,agent_id,strategy,member_count)
        VALUES (%[1]s,'pub',1,'summary',1,'r','ordered',1);
        INSERT INTO gateway_publication_members VALUES (%[1]s,'pub',1,'r',1,'remote',1,NULL,1);
        UPDATE gateway_publications SET current_revision=1,enabled=true WHERE workspace_id='%[3]s';
        %[6]s
        INSERT INTO gateway_agent_bindings VALUES (%[2]s,'bind_read','req');
        INSERT INTO gateway_binding_revisions(workspace_id,project_id,access_client_id,binding_id,revision,
            requirement_id,requirement_revision,publication_id,publication_revision,candidate_hash,contract_snapshot,policy_snapshot,status)
        VALUES (%[2]s,'bind_read',1,'req',1,'pub',1,'sha256:'||repeat('a',64),'{}','{"policyRevision":1,"grants":{"r":1}}','reviewing');
        INSERT INTO gateway_binding_members VALUES (%[2]s,'bind_read',1,'pub',1,'r',1,'{}');
        UPDATE gateway_binding_revisions SET status='enabled',is_default=true WHERE workspace_id='%[3]s';
        INSERT INTO gateway_subproject_bindings
        SELECT %[1]s,%[4]d,'ac_local',workspace_id,project_id,access_client_id,requirement_id,revision,inherited_id,
            'bind_read',1,2*%[4]d FROM gateway_inherited_requirements;
        UPDATE gateway_subprojects SET activated=true,revision=revision+1;
        UPDATE gateway_projects SET status='active' WHERE workspace_id='%[3]s' AND id=%[5]s;`,
		project, scope, ws, epoch, transferChild, approval(scope))
}

func submitChild(ws string, epoch int, key, task string) string {
	return fmt.Sprintf(`
        INSERT INTO gateway_tasks(workspace_id,project_id,user_id,capability,tools,model_requests,input,background,
            policy_version,status,created_at,updated_at,id,consumer_id,principal_id,publication_id,publication_revision,a2a_context_id,
            source_key_id,source_lineage_id,source_consumer_id,parent_project_id,subproject_epoch,subproject_access_revision,subproject_prices)
        VALUES ('%[1]s',%[2]s,'svc','summary','{}',0,'','',1,'queued',now(),now(),'%[3]s','local%[4]d','svc','pub',1,'ctx',
            '%[5]s','family','grant-a',%[6]s,%[4]d,%[4]d,'{}');
        INSERT INTO gateway_task_binding_pins VALUES ('%[1]s',%[2]s,'ac_local','local%[4]d','svc','pub',1,'%[3]s','bind_read',1,'a2a',NULL,'{}')`,
		ws, transferChild, task, epoch, key, projectA)
}
