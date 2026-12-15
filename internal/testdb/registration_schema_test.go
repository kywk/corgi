package testdb

import (
	"testing"

	"github.com/lib/pq"
)

// Reuse the publication, two task revisions, principals and remote attempt in TestAgentTasksSchema.
func checkRegistrationSchema(t *testing.T, run func(pq.ErrorCode, string)) {
	t.Helper()
	const ok, fk, unique, check = "", "23503", "23505", "23514"
	const scope = "'w'," + projectA + ",'ac_service',"
	const digest = "('sha256:'||repeat('a',64))"
	const instance = `INSERT INTO gateway_client_instances(workspace_id,project_id,access_client_id,instance_id)
        VALUES (` + scope + `gen_random_uuid())`
	run(ok, instance)
	run(unique, `INSERT INTO gateway_client_instances SELECT * FROM gateway_client_instances`)
	run(check, `UPDATE gateway_client_instances SET expires_at=last_seen+interval '89 seconds'`)
	run(check, `UPDATE gateway_client_instances SET app_name='private/path'`)
	run(ok, `INSERT INTO gateway_client_manifests(workspace_id,project_id,access_client_id,manifest_hash,manifest_index)
        VALUES (`+scope+digest+`,'{}')`)
	run(unique, `INSERT INTO gateway_client_manifests SELECT * FROM gateway_client_manifests`)
	const reg = `INSERT INTO gateway_registrations(workspace_id,project_id,access_client_id,id,manifest_hash,consumer_id)
        VALUES (` + scope
	run(ok, reg+`'reg_one',`+digest+`,'c')`)
	run(unique, reg+`'reg_two',`+digest+`,'c')`)
	const candidate = `INSERT INTO gateway_registration_candidates(workspace_id,project_id,access_client_id,id,kind,full_name,behavior_hash,declaration)
        VALUES (` + scope
	run(ok, candidate+`'agent','agent','reader',`+digest+`,'{}')`)
	run(ok, candidate+`'skill','skill','erp.read',`+digest+`,'{}')`)
	run(unique, candidate+`'duplicate','agent','reader',`+digest+`,'{}')`)
	run(ok, `INSERT INTO gateway_registration_items VALUES (`+scope+`'reg_one','item_a','agent');
        INSERT INTO gateway_registration_namespaces VALUES ('w',`+projectA+`,'erp');
        INSERT INTO gateway_registration_resources VALUES ('w',`+projectA+`,'res','erp','skill','read');
        INSERT INTO gateway_registration_resource_revisions(workspace_id,project_id,resource_id,revision,content_hash,source_client_id,candidate_id)
        VALUES ('w',`+projectA+`,'res',1,`+digest+`,'ac_service','skill');
        INSERT INTO gateway_agent_requirements VALUES (`+scope+`'req','reader');
        INSERT INTO gateway_requirement_revisions VALUES (`+scope+`'req',1,'agent',`+digest+`);
        INSERT INTO gateway_agent_bindings VALUES (`+scope+`'bind_read','req')`)
	run(fk, `INSERT INTO gateway_requirement_revisions VALUES (`+scope+`'req',2,'skill',`+digest+`)`)
	run(fk, `INSERT INTO gateway_registration_resource_revisions(workspace_id,project_id,resource_id,revision,content_hash,source_client_id,candidate_id)
        VALUES ('w',`+projectA+`,'res',2,`+digest+`,'ac_service','agent')`)
	const revision = `INSERT INTO gateway_binding_revisions(workspace_id,project_id,access_client_id,binding_id,revision,
        requirement_id,requirement_revision,publication_id,publication_revision,candidate_hash,contract_snapshot,policy_snapshot,status,is_default)
        SELECT ` + scope + `'bind_read',n,'req',1,'pub',n,` + digest + `,'{}','{}','reviewing',false FROM generate_series(1,2) n`
	run(ok, revision)
	run(check, `UPDATE gateway_binding_revisions SET policy_snapshot='{}'`)
	const member = `INSERT INTO gateway_binding_members VALUES (` + scope + `'bind_read',1,'pub',`
	run(fk, member+`2,'r',1,'{}')`)
	run(ok, member+`1,'r',1,'{}')`)
	const resource = `INSERT INTO gateway_binding_resources VALUES (` + scope + `'bind_read',1,'res',`
	run(fk, resource+`2,'project',1)`)
	run(fk, resource+`1,'platform',1)`)
	run(ok, resource+`1,'project',1)`)
	run(check, `DELETE FROM gateway_binding_resources`)
	run(ok, `UPDATE gateway_binding_revisions SET status='enabled',is_default=(revision=1)`)
	run(check, member+`1,'late',2,'{}')`)
	run(unique, `UPDATE gateway_binding_revisions SET is_default=true WHERE revision=2`)

	run(ok, `INSERT INTO gateway_binding_evidence VALUES (`+scope+`'bind_read',1,'ev_one',`+digest+`,'{}','{}','tester',true,'{}')`)
	const decision = `INSERT INTO gateway_binding_decisions VALUES (` + scope + `'bind_read',`
	run(fk, decision+`2,'ev_one','admin','op',1,'approve','tested','{}')`)
	run(ok, decision+`1,'ev_one','admin','op',1,'approve','tested','{}')`)
	run(check, `DELETE FROM gateway_binding_decisions`)
	const pin = `INSERT INTO gateway_task_binding_pins VALUES (` + scope + `'c',`
	run(fk, pin+`'v','pub',1,'a','bind_read',1,'a2a',NULL,'{}')`)
	run(fk, pin+`'u','pub',1,'a','bind_read',2,'a2a',NULL,'{}')`)
	run(ok, pin+`'u','pub',1,'a','bind_read',1,'manifest',`+digest+`,'{}')`)
	const actual = `INSERT INTO gateway_task_binding_members VALUES (` + scope + `'bind_read',1,'a','att',`
	run(fk, actual+`'unknown','{}')`)
	run(ok, actual+`'r','{}')`)
	run(ok, `UPDATE gateway_binding_revisions SET status='retired',is_default=false WHERE revision=1`)
	run(check, `UPDATE gateway_binding_revisions SET status='enabled' WHERE revision=1`)
	run(ok, `UPDATE gateway_binding_revisions SET status='revoked' WHERE revision=1`)
	run(check, `UPDATE gateway_binding_revisions SET status='disabled' WHERE revision=1`)
}
