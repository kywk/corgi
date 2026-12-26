package capacity

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/scheduler/outbound"
	"github.com/whippet/corgi/internal/testdb"
)

func TestOutboundEvidence(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		enabled, found, failed bool
		available              int
		complete, ready        bool
	}{
		{"partial read", true, true, true, 1, true, true},
		{"unknown", true, false, true, 0, false, false},
		{"offline", true, false, false, 0, true, false},
		{"disabled session", false, true, false, 2, true, false},
		{"full", true, true, false, 0, true, false},
		{"invalid", true, true, false, 3, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := sample{enabled: tc.enabled, mode: "outbound", Snapshot: Snapshot{Slots: 4}}
			r.resolve(outbound.RuntimeState{MaxSlots: 2, AvailableSlots: tc.available}, tc.found, !tc.failed)
			if r.Complete != tc.complete || r.Connected != tc.found || r.Dispatchable != tc.ready {
				t.Fatal(r)
			}
			if tc.found && tc.complete && tc.enabled {
				if r.Slots != 2 || r.Utilization == nil || *r.Utilization != float64(2-tc.available)/2 {
					t.Fatal(r)
				}
			} else if r.Utilization != nil {
				t.Fatal(r)
			}
		})
	}
}

func TestCapacity(t *testing.T) {
	ctx := t.Context()
	db, err := pgxpool.New(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Store{DB: db}
	_, err = db.Exec(ctx, `
 INSERT INTO identity_workspaces(workspace_id,name) VALUES ('w','workspace');
 INSERT INTO catalog_projects(workspace_id,project_id,slug,name) SELECT 'w',id,id,id FROM unnest(ARRAY['p','q']) id;
 INSERT INTO catalog_upstream_agents(workspace_id,project_id,agent_id,alias,name,connection_mode,endpoint,capacity)
 SELECT 'w',project_id,'a','a','agent','direct','https://example.invalid',2 FROM catalog_projects;
 INSERT INTO catalog_published_targets(workspace_id,project_id,alias,agent_id) VALUES ('w','p','a','a');
 INSERT INTO catalog_publication_versions(workspace_id,project_id,alias,revision,agent_card) VALUES ('w','p','a',1,'{}');
 INSERT INTO identity_access_clients(workspace_id,client_id,name) VALUES ('w','c','client');
 INSERT INTO identity_project_grants(workspace_id,client_id,project_id) SELECT 'w','c',project_id FROM catalog_projects;
 INSERT INTO scheduler_contexts(workspace_id,project_id,client_id,tenant,context_id) SELECT 'w',project_id,'c','t','ctx' FROM catalog_projects;
 INSERT INTO scheduler_tasks(publication_project_id,workspace_id,project_id,task_id,client_id,tenant,context_id,alias,revision,status)
 SELECT 'p','w',project_id,project_id,'c','t','ctx','a',1,'working' FROM catalog_projects;
 INSERT INTO scheduler_task_attempts(publication_project_id,workspace_id,project_id,task_id,attempt_id,agent_id,lease_expires_at)
 SELECT 'p','w',project_id,task_id,'attempt','a',now()+interval '1 minute' FROM scheduler_tasks;`)
	if err != nil {
		t.Fatal(err)
	}
	key := AgentKey{"w", "p", "a"}
	keys := []AgentKey{key, key}
	live, err := s.Live(ctx, keys)
	if err != nil || len(live) != 1 || live[0].Occupied != 2 || live[0].Dispatchable || !live[0].Connected {
		t.Fatal(live, err)
	}
	base := time.Unix(100, 0).UTC()
	at := func(n int) time.Time { return base.Add(time.Duration(n) * time.Second) }
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('monitoring_capacity_intervals',0))`); err != nil {
			return err
		}
		if err := s.Observe(ctx); err != nil {
			return err
		}
		r := sample{Snapshot: live[0], enabled: true}
		for _, n := range []int{0, 5, 5, 4, 10, 15, 30, 35, 40, 45, 50} {
			r.Occupied = 2
			if n >= 10 {
				r.Occupied = 1
			}
			r.Complete = n != 40
			if err := record(ctx, tx, at(n), []sample{r}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Intervals(ctx, keys, at(2), at(55))
	if err != nil {
		t.Fatal(err)
	}
	want := [][3]int{{2, 10, 2}, {10, 15, 1}, {15, 30, -1}, {30, 35, 1}, {35, 45, -1}, {45, 50, 1}, {50, 55, -1}}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for j, w := range want {
		i := got[j]
		if i.Agent != key || !i.Start.Equal(at(w[0])) || !i.End.Equal(at(w[1])) || i.Complete != (w[2] >= 0) || i.Complete && (!i.Online || i.Occupied != w[2]) {
			t.Fatal(i, w)
		}
	}
	if err := s.Observe(ctx); err != nil {
		t.Fatal(err)
	}
}
