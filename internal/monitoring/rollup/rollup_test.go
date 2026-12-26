package rollup

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRollupReplayAndRebuild(t *testing.T) {
	dsn := os.Getenv("CORGI_ROLLUP_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("rollup_test_%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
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
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	for _, name := range []string{"V3__monitoring_facts.sql", "V4__monitoring_capacity.sql", "V5__monitoring_rollups.sql"} {
		migration, err := os.ReadFile("../../../db/migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		exec("BEGIN;" + string(migration) + "COMMIT;")
	}
	exec(`INSERT INTO monitoring_task_facts(workspace_id,project_id,source_project_id,task_id,accepted_at,completed_at,outcome,target,revision,status,reason,attribution,evidence)
 SELECT 'w','p','s',id,'2026-01-01 23:59+08','2026-01-02 00:03+08','success','old','v1','done','','','' FROM generate_series(1,2) id;
 INSERT INTO monitoring_attempt_facts(workspace_id,project_id,source_project_id,task_id,agent_id,dispatched_at,ended_at,outcome,attempt_id,reason,attribution,evidence,is_first,retry,reassigned)
 VALUES('w','p','s','1','a','2026-01-01 23:59+08','2026-01-02 00:03+08','unknown','a1','','','',true,false,false);
 INSERT INTO monitoring_capacity_intervals VALUES('w','s','a','2026-01-01 23:59+08','2026-01-02 00:00+08',true,2,1,true);`)
	drain := func() {
		t.Helper()
		for {
			n, err := ProcessBatch(ctx, db, 4)
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				return
			}
		}
	}
	check := func(query string, want int) {
		t.Helper()
		var got int
		if err := db.QueryRow(ctx, query).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s: got %d want %d", query, got, want)
		}
	}
	drain()
	check(`SELECT count(*) FROM monitoring_rollups WHERE basis='completed' AND samples=2 AND duration_us=240000000`, 3)
	check(`SELECT count(*) FROM monitoring_rollups WHERE basis='ended' AND dimensions->>'outcome'='unknown' AND duration_us=240000000`, 3)
	exec(`UPDATE monitoring_capacity_intervals SET ended_at='2026-01-02 00:03+08';
 UPDATE monitoring_task_facts SET completed_at='2026-01-02 01:00+08',target='new' WHERE task_id='1';
 DELETE FROM monitoring_task_facts WHERE task_id='2';`)
	drain()
	verify := func() {
		check(`SELECT sum(samples) FROM monitoring_rollups WHERE basis='completed'`, 3)
		check(`SELECT count(*) FROM monitoring_rollups WHERE basis='ended' AND dimensions->>'target'='new'`, 3)
		check(`SELECT count(*) FROM monitoring_rollups WHERE basis='completed' AND duration_us=3660000000`, 3)
		check(`SELECT occupied_slot_us FROM monitoring_rollups WHERE grain='day' AND basis='capacity'
 AND project_id IS NULL AND bucket='2026-01-02 00:00+08'`, 180000000)
		check(`SELECT sum(capacity_slot_us) FROM monitoring_rollups WHERE grain='day'`, 480000000)
	}
	verify()
	exec("DELETE FROM monitoring_rollups WHERE basis='ended'")
	start := time.Date(2026, 1, 1, 16, 3, 0, 0, time.UTC)
	for range 2 {
		if err := Rebuild(ctx, db, "w", start, start.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	exec("ALTER TABLE monitoring_rollups ADD CONSTRAINT interrupt_batch CHECK (basis <> 'ended')")
	if _, err := ProcessBatch(ctx, db, 4); err == nil {
		t.Fatal("expected failed replacement")
	}
	check("SELECT count(*) FROM monitoring_rollup_dirty", 2)
	exec("ALTER TABLE monitoring_rollups DROP CONSTRAINT interrupt_batch")
	drain()
	verify()
}
