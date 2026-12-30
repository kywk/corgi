package projector

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/testdb"
)

func TestProjection(t *testing.T) {
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	check := func(sql string) {
		t.Helper()
		var ok bool
		if err := db.QueryRow(ctx, sql).Scan(&ok); err != nil || !ok {
			t.Fatalf("%s: %v, %v", sql, ok, err)
		}
	}
	const insert = `INSERT INTO monitoring_events
 (workspace_id,project_id,task_id,publication_project_id,alias,revision,accepted_at,evidence,
 source_seq,event_kind,status,occurred_at,attempt_id,agent_id,dispatched_at,finished_at,attribution,reason)
 SELECT 'w','p','t','source','target',1,'2026-01-01 UTC','agent',
 seq,kind,status,'2026-01-01 UTC'::timestamptz + sec*interval '1 second',attempt,agent,
 '2026-01-01 UTC'::timestamptz + sent*interval '1 second',
 '2026-01-01 UTC'::timestamptz + ended*interval '1 second',attr,attr FROM (VALUES `
	const suffix = `) v(seq,kind,status,sec,attempt,agent,sent,ended,attr)`
	exec(insert + `(6,'terminal','completed',12,'b','y',9,12,'success')` + suffix)
	exec(`ALTER TABLE monitoring_task_facts ADD CONSTRAINT fail CHECK (false)`)
	if _, err := ProcessBatch(ctx, db, 1); err == nil {
		t.Fatal("expected projection error")
	}
	check(`SELECT processed_at IS NULL FROM monitoring_events`)
	exec(`ALTER TABLE monitoring_task_facts DROP CONSTRAINT fail`)
	drain := func(want int) {
		t.Helper()
		n, err := ProcessBatch(ctx, db, 10)
		if err != nil || n != want {
			t.Fatalf("processed %d, want %d: %v", n, want, err)
		}
	}
	drain(1)
	check(`SELECT queue_ms IS NULL AND outcome='success' FROM monitoring_task_facts`)
	exec(insert + `(4,'resumed','submitted',7,NULL,NULL,NULL,NULL,'none'),
 (1,'accepted','submitted',0,NULL,NULL,NULL,NULL,'none'),
 (2,'dispatched','working',2,'a','x',2,NULL,'none'),
 (5,'dispatched','working',9,'b','y',9,NULL,'none'),
 (3,'waiting','input-required',3,'a','x',2,3,'waiting')` + suffix)
	drain(5)
	exec(`UPDATE monitoring_events SET processed_at=NULL`)
	drain(6)
	check(`SELECT queue_ms=4000 AND waiting_ms=4000 AND source_project_id='source'
 AND outcome='success' FROM monitoring_task_facts`)
	check(`SELECT count(*)=2 AND bool_and(CASE attempt_id WHEN 'a' THEN is_first AND outcome='awaiting_input'
 ELSE retry AND reassigned AND outcome='success' END) FROM monitoring_attempt_facts`)

	// Shadow the legacy tables on this connection to avoid unrelated identity
	// and publication fixtures while retaining the actual V1 column types.
	exec(`CREATE TEMP TABLE scheduler_tasks (LIKE public.scheduler_tasks INCLUDING DEFAULTS);
 CREATE TEMP TABLE scheduler_task_attempts (LIKE public.scheduler_task_attempts INCLUDING DEFAULTS);
 CREATE TEMP TABLE scheduler_task_resources (LIKE public.scheduler_task_resources);
 CREATE TEMP TABLE catalog_resources AS SELECT workspace_id,project_id,resource_id,kind FROM public.catalog_resources;
 INSERT INTO catalog_resources VALUES ('w','source','s','skill'),('w','source','h','harness');
 INSERT INTO scheduler_task_resources VALUES
 ('w','p','old','2',1,'source','s',7,'digest','x',now(),now()),
 ('w','p','old','2',2,'source','h',4,'digest','x',now(),NULL);
 CREATE TEMP TABLE scheduler_execution_receipts (LIKE public.scheduler_execution_receipts);
 INSERT INTO scheduler_tasks (workspace_id,project_id,task_id,publication_project_id,client_id,tenant,
 context_id,alias,revision,status,created_at)
 VALUES ('w','p','old','source','c','tenant','ctx','target',1,'completed','2026-01-01 UTC'),
 ('w','p','outside','source','c','tenant','ctx','target',1,'failed','2026-01-02 UTC');
 INSERT INTO scheduler_task_attempts (workspace_id,project_id,task_id,publication_project_id,attempt_id,
 agent_id,lease_expires_at,created_at,finished_at)
 SELECT 'w','p','old','source',id,'x',now(),now()-age*interval '1 second',now()
 FROM (VALUES ('1',3),('2',1)) v(id,age);
 INSERT INTO scheduler_execution_receipts VALUES ('r','w','p','old','2','x','digest',now(),'fixture')`)
	if n, err := backfill(ctx, db, 10); err != nil || n != 2 {
		t.Fatalf("backfill %d: %v", n, err)
	}
	check(`SELECT completed_at IS NULL AND outcome='unknown' FROM monitoring_task_facts WHERE task_id='outside'`)
	exec(`UPDATE monitoring_task_facts SET reason='stale';
 DELETE FROM monitoring_attempt_facts`)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var cursor Cursor
	for _, want := range []int{1, 1, 0} {
		next, n, err := RebuildBatch(ctx, db, start, start.Add(24*time.Hour), cursor, 1)
		if err != nil || n != want {
			t.Fatalf("rebuild %d: %v", n, err)
		}
		cursor = next
	}
	check(`SELECT count(*)=3 AND bool_and((reason='stale')=(task_id='outside')) FROM monitoring_task_facts`)
	check(`SELECT count(*)=2 AND bool_and(started_at IS NULL AND ended_at IS NOT NULL AND
 CASE attempt_id WHEN '1' THEN outcome='unknown' ELSE outcome='success' AND evidence='receipt'
 AND skill_version IS NOT DISTINCT FROM 's@7' AND harness_version IS NULL END)
 FROM monitoring_attempt_facts WHERE task_id='old'`)

	// A new writer accepts a task, then an old writer finishes it and
	// inserts another task behind the cursor without emitting events.
	exec(`INSERT INTO scheduler_tasks (workspace_id,project_id,task_id,publication_project_id,client_id,tenant,
 context_id,alias,revision,created_at)
 VALUES ('w','p','mixed','source','c','tenant','ctx','target',1,'2026-01-01 UTC');
 INSERT INTO monitoring_events (workspace_id,project_id,task_id,publication_project_id,alias,revision,
 accepted_at,evidence,source_seq,event_kind,status,occurred_at,attribution,reason)
 SELECT workspace_id,project_id,task_id,publication_project_id,alias,revision,created_at,'gateway',
 version,'accepted',status,created_at,'none','accepted' FROM scheduler_tasks WHERE task_id='mixed'`)
	drain(1)
	var sweep legacySweep
	poll := func(now time.Time, limit int) {
		t.Helper()
		if err := sweep.poll(ctx, db, limit, now); err != nil {
			t.Fatal(err)
		}
	}
	poll(start, 10)
	exec(`UPDATE scheduler_tasks SET status='completed',version=2 WHERE task_id='mixed';
 INSERT INTO scheduler_tasks (workspace_id,project_id,task_id,publication_project_id,client_id,tenant,
 context_id,alias,revision) VALUES ('w','p','late','source','c','tenant','ctx','target',1)`)
	poll(start.Add(time.Second), 1)
	check(`SELECT count(*)=0 FROM monitoring_task_facts WHERE task_id='late'`)
	poll(sweep.due, 1)
	check(`SELECT status='submitted' FROM monitoring_task_facts WHERE task_id='late'`)
	check(`SELECT status='submitted' FROM monitoring_task_facts WHERE task_id='mixed'`)
	poll(sweep.due, 1)
	const corrected = `SELECT status='completed' AND outcome='success' AND evidence='scheduler_status'
 AND completed_at IS NULL AND queued_at IS NULL AND queue_ms IS NULL AND waiting_ms IS NULL
 FROM monitoring_task_facts WHERE task_id='mixed'`
	check(corrected)
	exec(`UPDATE monitoring_events SET processed_at=NULL WHERE task_id='mixed'`)
	drain(1)
	check(corrected)
}

// backfill projects every task whose facts are missing or stale.
func backfill(ctx context.Context, db *pgxpool.Pool, limit int) (int, error) {
	_, n, err := batch(ctx, db, limit, `SELECT workspace_id,project_id,task_id,true
 FROM scheduler_tasks t WHERE `+needsProjection+`
 ORDER BY workspace_id,project_id,task_id LIMIT $1`)
	return n, err
}
