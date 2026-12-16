package testdb

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/lib/pq"
)

func subprojectDB(t *testing.T) (func(pq.ErrorCode, string, ...any), func(string)) {
	db, err := sql.Open("postgres", New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	const ok = ""
	run := func(want pq.ErrorCode, query string, args ...any) {
		t.Helper()
		_, err := db.Exec(query, args...)
		if err == nil && want == ok {
			return
		}
		var pg *pq.Error
		if !errors.As(err, &pg) || pg.Code != want {
			t.Fatalf("%s %v: want SQLSTATE %q, got %v", query, args, want, err)
		}
	}
	assert := func(query string) {
		t.Helper()
		var pass bool
		if err := db.QueryRow(query).Scan(&pass); err != nil || !pass {
			t.Fatalf("%s: %v, %v", query, pass, err)
		}
	}
	return run, assert
}

func TestSubprojectAC02(t *testing.T) {
	const ok, check, fk, duplicate = "", "23514", "23503", "23505"
	run, assert := subprojectDB(t)
	run(ok, `INSERT INTO gateway_workspaces(id,name) VALUES ('a','A'),('b','B');
        INSERT INTO gateway_access_clients(workspace_id,id,name) VALUES ('a','ac_erp','ERP'),('b','ac_erp','ERP');
        INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits,status)
        SELECT 'a','prj_00000000-0000-4000-8000-'||lpad(n::text,12,'0'),'結帳流程測試','','{}',1,'{}',
            CASE WHEN n<=2 THEN 'active' ELSE 'suspended' END FROM generate_series(1,12) n;
        INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id)
        SELECT 'a','ac_erp',id FROM gateway_projects WHERE id IN (`+projectA+`,`+projectB+`)`)
	assert(`SELECT bool_and(p.subproject_limit=100 AND p.subproject_policy_revision=1
        AND a.subproject_rate_limit=10 AND a.subproject_policy_revision=1 AND NOT cp.create_subproject)
        FROM gateway_access_client_projects cp JOIN gateway_projects p ON p.id=cp.project_id
        JOIN gateway_access_clients a ON a.id=cp.access_client_id AND a.workspace_id=cp.workspace_id`)
	run(check, `UPDATE gateway_projects SET subproject_limit=0`)
	run(check, `UPDATE gateway_access_clients SET subproject_rate_limit=-1`)
	run(check, `UPDATE gateway_projects SET subproject_policy_revision=0`)
	run(check, `UPDATE gateway_access_clients SET subproject_policy_revision=0`)

	child := func(n int) string { return fmt.Sprintf("prj_00000000-0000-4000-8000-%012d", n) }
	const create = `INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,
        external_id,creator_access_client_id) VALUES ('a',$1,'a',$2,$3,'ac_erp')`
	for i, id := range []string{"X", "x", "..", strings.Repeat("a", 128), "WS-001"} {
		run(ok, create, child(i+3), child(1), id)
	}
	for _, id := range []string{"", strings.Repeat("a", 129), "中文", "a/b", "a ", "a\n"} {
		run(check, create, child(8), child(1), id)
	}
	run(ok, create, child(8), child(2), "X")
	run(check, create, child(1), child(1), "self")
	run(check, create, child(2), child(1), "active")
	const c = `'prj_00000000-0000-4000-8000-000000000003'`
	run(ok, `INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id)
        VALUES ('a','ac_erp',`+c+`)`)
	run(fk, create, child(9), child(3), "grandchild")
	run(check, `UPDATE gateway_subprojects SET parent_project_id=`+projectB+` WHERE project_id=`+c)
	run(check, `UPDATE gateway_subprojects SET external_id='other'`)
	run(check, `DELETE FROM gateway_subprojects`)
	assert(`SELECT count(*)=6 AND bool_and(s.revision=1 AND s.epoch=1 AND s.last_used_at IS NULL
        AND s.created_at=e.started_at AND e.ended_at IS NULL AND p.name='結帳流程測試' AND p.status='suspended'
        AND a.derived AND NOT (a.denied OR a.independent OR a.can_rename OR a.can_archive))
        FROM gateway_subprojects s JOIN gateway_subproject_epochs e USING(project_id,epoch,workspace_id)
        JOIN gateway_projects p ON p.id=s.project_id AND p.workspace_id=s.workspace_id
        JOIN gateway_subproject_access a ON a.project_id=s.project_id AND a.source_workspace_id='a' AND a.access_client_id='ac_erp'`)
	const replay = `INSERT INTO gateway_subproject_idempotency(parent_workspace_id,parent_project_id,
        access_client_id,idempotency_key,request_hash,project_id) VALUES ('a',$1,'ac_erp',$2,'hash',$3)`
	run(ok, replay, child(1), "create-1", child(3))
	run(duplicate, replay, child(1), "create-1", child(4))
	run(ok, replay, child(2), "create-1", child(8))
	run(fk, replay, child(2), "wrong-parent", child(3))
	run(check, `UPDATE gateway_subproject_idempotency SET request_hash='changed'`)
	run(ok, `UPDATE gateway_projects SET status='archived' WHERE id=`+c+`;
        UPDATE gateway_subprojects SET archived_at=now() WHERE project_id=`+c)
	run(duplicate, create, child(9), child(1), "X")
	run(check, `UPDATE gateway_subprojects SET archived_at=NULL WHERE project_id=`+c)
	assert(`SELECT count(*)=5 AND count(*) FILTER (WHERE archived_at IS NULL)=4 FROM gateway_subprojects
        WHERE parent_workspace_id='a' AND parent_project_id=` + projectA)

	const moving = `'prj_00000000-0000-4000-8000-000000000004'`
	run(ok, `INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits,status)
        VALUES ('b',`+moving+`,'投影','','{}',1,'{}','suspended');
        INSERT INTO gateway_access_clients(workspace_id,id,name,subproject_local) VALUES ('b','ac_local','local',true);
        INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id)
        VALUES ('b','ac_local',`+moving+`)`)
	const localConsumer = `INSERT INTO gateway_consumers(workspace_id,project_id,access_client_id,id)
        VALUES ('b',` + moving + `,'ac_local','local');`
	run(check, localConsumer)
	run(check, `INSERT INTO gateway_key_lineages(workspace_id,access_client_id,lineage_id,name,environment,owner_actor_id,owning_team)
        VALUES ('b','ac_local','line','test','non_prod','owner','team')`)
	run(check, `INSERT INTO gateway_subproject_access(source_workspace_id,access_client_id,project_id,derived)
        VALUES ('b','ac_erp',`+moving+`,true)`)
	run(check, `UPDATE gateway_subproject_epochs SET ended_at=now() WHERE project_id=`+moving)
	run(fk, `UPDATE gateway_subprojects SET workspace_id='b',epoch=2,revision=revision+1 WHERE project_id=`+moving)
	move := func(ws string, epoch int) {
		t.Helper()
		run(ok, fmt.Sprintf(`UPDATE gateway_subprojects SET workspace_id='%[1]s',epoch=%[2]d,revision=revision+1 WHERE project_id=%[3]s;
            UPDATE gateway_subproject_epochs SET ended_at=now() WHERE project_id=%[3]s AND ended_at IS NULL;
            INSERT INTO gateway_subproject_epochs(workspace_id,project_id,epoch,started_at,actor_id)
                VALUES ('%[1]s',%[3]s,%[2]d,now(),'admin')`, ws, epoch, moving))
	}
	move("b", 2)
	const mapping = `INSERT INTO gateway_subproject_mappings(source_workspace_id,access_client_id,project_id,
        epoch,workspace_id,local_access_client_id,consumer_id) VALUES ($1,'ac_erp',` + moving + `,$2,'b','ac_local',$3)`
	run(check, mapping, "b", 2, "local")
	run(check, mapping, "a", 1, "local")
	run(fk, mapping, "a", 2, "wrong")
	run(ok, localConsumer+`INSERT INTO gateway_subproject_mappings(source_workspace_id,access_client_id,project_id,
        epoch,workspace_id,local_access_client_id,consumer_id) VALUES ('a','ac_erp',`+moving+`,2,'b','ac_local','local')`)
	run(check, `INSERT INTO gateway_oauth_clients(issuer,client_id,workspace_id,project_id,consumer_id)
        VALUES ('issuer','client','b',`+moving+`,'local')`)
	run(ok, `INSERT INTO gateway_policy_versions VALUES ('b',`+moving+`,1,'{}','{}')`)
	run(fk, `INSERT INTO gateway_tasks(id,workspace_id,project_id,user_id,capability,tools,model_requests,input,
        background,policy_version,status,idempotency_key,request_hash,created_at,updated_at)
        VALUES ('task','b',`+moving+`,'user','test','{}',0,'','',1,'queued','key','hash',now(),now())`)
	move("a", 3)
	run(check, mapping, "a", 2, "local")
	run(check, `DELETE FROM gateway_subproject_mappings`)
	assert(`SELECT array_agg(workspace_id ORDER BY epoch)=ARRAY['a','b','a'] AND count(ended_at)=2
        AND max(epoch) FILTER (WHERE ended_at IS NULL)=3 FROM gateway_subproject_epochs WHERE project_id=` + moving)
}
