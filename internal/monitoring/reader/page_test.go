package reader

import (
	"cmp"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	m "github.com/whippet/corgi/internal/monitoring"
	"github.com/whippet/corgi/internal/testdb"
)

// The page must equal the head of a full read, including ties on the clock.
func TestPageMatchesFullRead(t *testing.T) {
	ctx := t.Context()
	db, err := pgxpool.New(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(ctx, `
 INSERT INTO identity_workspaces(workspace_id,name) VALUES ('w','W');
 INSERT INTO catalog_projects(workspace_id,project_id,slug,name) VALUES ('w','a','a','A'),('w','b','b','B');
 INSERT INTO monitoring_task_facts(workspace_id,project_id,task_id,source_project_id,target,revision,status,
 accepted_at,completed_at,outcome,reason,attribution,evidence,updated_at)
 SELECT 'w',p,CASE n%2 WHEN 0 THEN 'T' ELSE 't' END||n,p,'x'||n%3,'1','completed',to_timestamp(100+n/4),to_timestamp(200-n/4),
 CASE n%2 WHEN 0 THEN 'success' ELSE 'failure' END,'','','',to_timestamp(1000+n)
 FROM generate_series(1,40) n CROSS JOIN (VALUES ('a'),('b')) v(p);
 INSERT INTO monitoring_attempt_facts(workspace_id,project_id,task_id,source_project_id,attempt_id,agent_id,
 dispatched_at,ended_at,outcome,reason,attribution,evidence,is_first,retry,reassigned,updated_at)
 SELECT workspace_id,project_id,task_id,source_project_id,'1','agent',accepted_at,completed_at,outcome,'','','',true,false,false,to_timestamp(5000)
 FROM monitoring_task_facts WHERE task_id='T2'`); err != nil {
		t.Fatal(err)
	}
	q := Query{WorkspaceID: "w", Range: m.Window{Start: time.Unix(100, 0), End: time.Unix(300, 0)}}
	full, err := Read(ctx, db, []Scope{{"w", ""}}, q)
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range []Page{{Limit: 7}, {Limit: 7, Descending: true}, {Limit: 9, Completed: true}, {Limit: 9, Completed: true, Descending: true},
		{Limit: 5, Target: "x1"}, {Limit: 5, Outcome: "failure", Descending: true}, {Limit: 500}} {
		q.Page = &page
		got, err := Read(ctx, db, []Scope{{"w", ""}}, q)
		if err != nil {
			t.Fatal(err)
		}
		if !got.Facts.UpdatedAt.Equal(full.Facts.UpdatedAt) || got.Facts.UpdatedAt.Unix() != 5000 {
			t.Errorf("%+v: freshness %v", page, got.Facts.UpdatedAt)
		}
		if a, b := head(page, got.Facts.Tasks), head(page, full.Facts.Tasks); !slices.Equal(a, b) || len(a) == 0 {
			t.Errorf("%+v:\n got %v\nwant %v", page, a, b)
		}
		if len(got.Facts.Tasks) > 2*page.Limit {
			t.Errorf("%+v read %d tasks", page, len(got.Facts.Tasks))
		}
	}
}

func head(p Page, tasks []m.TaskFact) []string {
	at := func(t m.TaskFact) time.Time {
		if p.Completed {
			return t.CompletedAt
		}
		return t.AcceptedAt
	}
	tasks = slices.DeleteFunc(slices.Clone(tasks), func(t m.TaskFact) bool {
		return p.Target != "" && t.Target != p.Target || p.Outcome != "" && string(t.Outcome) != p.Outcome
	})
	slices.SortFunc(tasks, func(a, b m.TaskFact) int {
		n := at(a).Compare(at(b))
		if p.Descending {
			n = -n
		}
		return cmp.Or(n, cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.TaskID, b.TaskID))
	})
	var ids []string
	for _, t := range tasks[:min(p.Limit, len(tasks))] {
		ids = append(ids, t.ProjectID+"/"+t.TaskID)
	}
	return ids
}
