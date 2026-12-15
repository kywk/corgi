package testdb

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/lib/pq"
	schema "github.com/whippet/corgi/db"
)

func TestAvailabilityTransactions(t *testing.T) {
	db, err := sql.Open("postgres", New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	version, err := schema.ExpectedVersion()
	if err != nil {
		t.Fatal(err)
	}
	var actual int
	var clone string
	if err := db.QueryRow(`SELECT current_database(),max(version::int) FROM flyway_schema_history WHERE success`).Scan(&clone, &actual); err != nil || version != actual || !strings.HasPrefix(clone, "corgi_test_") {
		t.Fatalf("clone %q version=%d want %d err=%v", clone, actual, version, err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	reject := func(code pq.ErrorCode, query string, args ...any) {
		t.Helper()
		_, err := db.Exec(query, args...)
		var pg *pq.Error
		if !errors.As(err, &pg) || pg.Code != code {
			t.Fatalf("%s: want %s got %v", query, code, err)
		}
	}
	exec(`INSERT INTO gateway_workspaces(id,name) VALUES ('w','W'),('other','Other');
        INSERT INTO gateway_projects(workspace_id,name,slug,background,policy,policy_version,limits)
            VALUES ('w','A','one-1','','{}',1,'{}'),('other','A','one-1','','{}',1,'{}');
        INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits)
            VALUES ('w',` + projectA + `,'B','','{}',1,'{}'),('w',` + projectB + `,'C','','{}',1,'{}');`)
	const resolve = `SELECT id FROM gateway_projects WHERE workspace_id='w' AND (slug=$1 OR id=$1)`
	var id, got string
	if err := db.QueryRow(resolve, "one-1").Scan(&id); err != nil || !strings.HasPrefix(id, "prj_") {
		t.Fatalf("generated id %q: %v", id, err)
	}
	const rename = `UPDATE gateway_projects SET slug=$1 WHERE workspace_id='w' AND id=` + projectA
	reject("23505", rename, "one-1")
	for _, bad := range []string{"", "ab", "abc-", "-abc", "a--b", "Upper", "a_b", strings.Repeat("a", 64), id} {
		reject("23514", rename, bad)
	}
	exec(rename, strings.Repeat("a", 63))
	exec(`UPDATE gateway_projects SET slug='new' WHERE workspace_id='w' AND id=$1`, id)
	if err := db.QueryRow(resolve, "one-1").Scan(&got); err != sql.ErrNoRows {
		t.Fatalf("old slug: %v", err)
	}
	for _, ref := range []string{id, "new"} {
		if err := db.QueryRow(resolve, ref).Scan(&got); err != nil || got != id {
			t.Fatalf("resolve %q: %q %v", ref, got, err)
		}
	}
	reject("23514", `UPDATE gateway_projects SET id=DEFAULT WHERE id=$1`, id)
	exec(`UPDATE gateway_projects SET status='archived' WHERE id=$1`, id)
	reject("23514", `UPDATE gateway_projects SET status='active' WHERE id=$1`, id)

	exec(`INSERT INTO gateway_target_availability VALUES
        ('w',` + projectA + `,'agent','x',true),('w',` + projectA + `,'group','x',true),('w',` + projectB + `,'agent','x',true)`)
	const lock = `SELECT availability_revision FROM gateway_workspaces WHERE id='w' FOR UPDATE`
	const change = `UPDATE gateway_target_availability SET enabled=false WHERE workspace_id='w' AND project_id=` + projectA + ` AND target_kind='agent' AND target_id='x';
        UPDATE gateway_workspaces SET availability_revision=availability_revision+1 WHERE id='w';
        INSERT INTO gateway_audit(at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version,actor_id,lifecycle_change)
            VALUES (now(),'disable','success',` + projectA + `,'w','','','','','',1,'admin','{"before":true,"after":false}')`
	assertState := func(n int) {
		t.Helper()
		var revision, disabled, audits int
		err := db.QueryRow(`SELECT availability_revision,(SELECT count(*) FROM gateway_target_availability WHERE NOT enabled),
            (SELECT count(*) FROM gateway_audit WHERE actor_id='admin') FROM gateway_workspaces WHERE id='w'`).Scan(&revision, &disabled, &audits)
		if err != nil || revision != n || disabled != n || audits != n {
			t.Fatalf("revision=%d disabled=%d audits=%d want %d err=%v", revision, disabled, audits, n, err)
		}
	}
	reject("23514", change+`;UPDATE gateway_workspaces SET availability_revision=-1 WHERE id='w'`)
	assertState(0)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var rev int
	if err := tx.QueryRow(lock).Scan(&rev); err != nil || rev != 0 {
		t.Fatalf("revision=%d err=%v", rev, err)
	}
	reject("55P03", lock+" NOWAIT")
	if _, err := tx.Exec(change); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	result, err := db.Exec(`UPDATE gateway_workspaces SET availability_revision=availability_revision+1 WHERE id='w' AND availability_revision=$1`, rev)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 0 {
		t.Fatalf("stale write affected %d: %v", n, err)
	}
	reject("23514", `UPDATE gateway_workspaces SET availability_revision=0 WHERE id='w'`)
	assertState(1)
}
