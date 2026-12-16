package integration

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/testdb"
)

// SP0 AC01. Only the proposed relationship, epoch and access pins are
// query-local. All project, grant, requirement and task FKs are Flyway's.
func TestSubprojectAC01Storage(t *testing.T) {
	db, err := sql.Open("postgres", testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(t *testing.T, query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	reject := func(t *testing.T, code pq.ErrorCode, query string, args ...any) {
		t.Helper()
		_, err := db.Exec(query, args...)
		var pg *pq.Error
		if !errors.As(err, &pg) || pg.Code != code {
			t.Fatalf("%s: want SQLSTATE %s, got %v", query, code, err)
		}
	}
	expect := func(t *testing.T, want string, query string, args ...any) {
		t.Helper()
		var got string
		if err := db.QueryRow(query, args...).Scan(&got); err != nil || got != want {
			t.Fatalf("%s %v: want %q, got %q (%v)", query, args, want, got, err)
		}
	}

	const child = "prj_00000000-0000-4000-8000-000000000001"
	exec(t, `INSERT INTO gateway_workspaces(id,name) VALUES ('a','A'),('b','B');
		INSERT INTO gateway_projects(workspace_id,slug,name,background,policy,policy_version,limits)
		VALUES ('a','parent','Parent','','{}',1,'{}'),('b','other','Other','','{}',1,'{}')`)
	exec(t, `INSERT INTO gateway_projects(workspace_id,id,slug,name,background,policy,policy_version,limits)
		SELECT id,$1,'child','Child','','{}',1,'{}' FROM gateway_workspaces`, child)
	exec(t, `INSERT INTO gateway_policy_versions SELECT workspace_id,id,1,'{}','{}' FROM gateway_projects;
		INSERT INTO gateway_access_clients(workspace_id,id,enabled,name)
		VALUES ('a','ac_app',true,'App'),('b','ac_app',true,'App'),('a','ac_peer',true,'Peer');
		INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
		SELECT p.workspace_id,c.id,p.id,true,'{read,invoke}','{*}'
		FROM gateway_projects p JOIN gateway_access_clients c USING(workspace_id)
		WHERE c.id='ac_app' OR p.slug='parent';
		INSERT INTO gateway_key_lineages(workspace_id,access_client_id,lineage_id,name,environment,owner_actor_id,owning_team)
		SELECT id,'ac_app','family','App','non_prod','owner','team' FROM gateway_workspaces;
		INSERT INTO gateway_consumers(workspace_id,access_client_id,id,project_id,lineage_id,enabled,actions,targets)
		SELECT workspace_id,'ac_app',workspace_id||slug,id,'family',true,'{read,invoke}','{*}' FROM gateway_projects;
		INSERT INTO gateway_keys(workspace_id,expires_at,token_mask,lineage_id,id,token_hash)
		SELECT id,now()+interval '1 day','masked','family','key-'||id,convert_to('hash-'||id,'UTF8') FROM gateway_workspaces`)

	t.Run("CreatorRequirements", func(t *testing.T) {
		exec(t, `INSERT INTO gateway_agent_requirements(workspace_id,project_id,access_client_id,id,name)
			SELECT p.workspace_id,p.id,g.access_client_id,'req',CASE g.access_client_id WHEN 'ac_app' THEN 'writer' ELSE 'reviewer' END
			FROM gateway_projects p JOIN gateway_access_client_projects g
			ON (p.workspace_id,p.id)=(g.workspace_id,g.project_id) WHERE p.slug='parent';
			INSERT INTO gateway_registration_candidates(workspace_id,project_id,access_client_id,id,kind,full_name,behavior_hash,declaration,status)
			SELECT workspace_id,project_id,access_client_id,'candidate','agent',name,'sha256:'||repeat('a',64),'{}','approved'
			FROM gateway_agent_requirements;
			INSERT INTO gateway_requirement_revisions(workspace_id,project_id,access_client_id,requirement_id,candidate_id,requirement_hash)
			SELECT workspace_id,project_id,access_client_id,'req',id,behavior_hash FROM gateway_registration_candidates`)
		const approved = `SELECT string_agg(r.name,',' ORDER BY r.name)
			FROM gateway_agent_requirements r JOIN gateway_requirement_revisions v
			ON (v.workspace_id,v.project_id,v.access_client_id,v.requirement_id)=(r.workspace_id,r.project_id,r.access_client_id,r.id)
			JOIN gateway_registration_candidates c ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=
			(v.workspace_id,v.project_id,v.access_client_id,v.candidate_id)
			JOIN gateway_projects p ON (p.workspace_id,p.id)=(r.workspace_id,r.project_id)
			WHERE p.workspace_id='a' AND p.slug='parent' AND c.status='approved' AND r.access_client_id=$1`
		expect(t, "writer", approved, "ac_app")
		expect(t, "reviewer", approved, "ac_peer")
	})

	// One stable child, two physical projections. Ordinality gives each
	// visit a fresh epoch even when the same projection is reused.
	const history = `WITH visits AS (
		SELECT p.workspace_id,p.id,v.epoch FROM unnest($1::text[]) WITH ORDINALITY v(ws,epoch)
		JOIN gateway_projects p ON p.workspace_id=v.ws AND p.id=$2
	), current_visit AS (SELECT * FROM visits WHERE epoch=cardinality($1::text[])) `
	t.Run("SourceAndEpoch", func(t *testing.T) {
		const resolve = history + `, mapping(source_ws,client,parent_id,child_id) AS (
			SELECT workspace_id,'ac_app',id,$2 FROM gateway_projects WHERE workspace_id='a' AND slug='parent'
		)
		SELECT coalesce(string_agg(v.workspace_id||':'||v.epoch,','),'')
		FROM gateway_keys k JOIN gateway_consumers c USING(workspace_id,lineage_id)
		JOIN mapping m ON (m.source_ws,m.client,m.parent_id)=(c.workspace_id,c.access_client_id,c.project_id)
		JOIN current_visit v ON v.id=m.child_id
		WHERE k.id=$3 AND c.enabled AND v.id=$4`
		expect(t, "a:1", resolve, "{a}", child, "key-a", child)
		expect(t, "b:2", resolve, "{a,b}", child, "key-a", child)
		expect(t, "", resolve, "{a,b}", child, "key-b", child)
		var other string
		if err := db.QueryRow(`SELECT id FROM gateway_projects WHERE workspace_id='b' AND slug='other'`).Scan(&other); err != nil {
			t.Fatal(err)
		}
		expect(t, "", resolve, "{a,b}", child, "key-a", other)
		expect(t, "a:3", resolve, "{a,b,a}", child, "key-a", child)
		const local = history + `SELECT count(*) FROM current_visit v
			JOIN gateway_consumers c ON (c.workspace_id,c.project_id)=(v.workspace_id,v.id)
			WHERE c.id='achild' AND c.enabled AND v.epoch=$3`
		expect(t, "1", local, "{a}", child, 1)
		expect(t, "0", local, "{a,b,a}", child, 1)
		exec(t, `UPDATE gateway_consumers SET enabled=false WHERE id='aparent'`)
		expect(t, "", resolve, "{a,b}", child, "key-a", child)
	})

	t.Run("TaskAndArtifactFK", func(t *testing.T) {
		const insert = `INSERT INTO gateway_tasks(id,workspace_id,project_id,key_id,key_lineage_id,user_id,capability,
			tools,model_requests,input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at)
			VALUES ($1,$2,$3,$4,'family','actor','writer','{}',0,'','',1,'queued',$1,'hash',now(),now())`
		exec(t, insert, "first", "a", child, "key-a")
		reject(t, "23514", `UPDATE gateway_projects SET workspace_id='b' WHERE workspace_id='a' AND id=$1`, child)
		reject(t, "23514", `UPDATE gateway_tasks SET workspace_id='b' WHERE id='first'`)
		reject(t, "23503", insert, "foreign", "b", child, "key-a")
		exec(t, insert, "second", "b", child, "key-b")
		const object = `INSERT INTO gateway_artifact_objects(id,task_id,workspace_id,project_id,backend,state)
			VALUES (repeat('a',64),'first',$1,$2,'local','ready')`
		reject(t, "23503", object, "b", child)
		exec(t, object, "a", child)
		exec(t, `UPDATE gateway_tasks SET status='succeeded',result_ref='original' WHERE id='first'`)
		exec(t, insert, "third", "a", child, "key-a")
		expect(t, "a:1:first,b:2:second,a:3:third", history+`,
			pins(task_id,epoch) AS (VALUES ('first',1),('second',2),('third',3))
			SELECT string_agg(t.workspace_id||':'||v.epoch||':'||t.id,',' ORDER BY v.epoch)
			FROM gateway_tasks t JOIN pins ON pins.task_id=t.id
			JOIN visits v ON (v.workspace_id,v.id,v.epoch)=(t.workspace_id,t.project_id,pins.epoch)`, "{a,b,a}", child)
		expect(t, "a:original", `SELECT o.workspace_id||':'||t.result_ref FROM gateway_tasks t
			JOIN gateway_artifact_objects o ON o.task_id=t.id
			JOIN gateway_task_events e ON e.task_id=t.id AND e.kind='artifact'
			WHERE t.id='first' AND t.status='succeeded'`)
	})
}
