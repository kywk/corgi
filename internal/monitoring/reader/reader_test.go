package reader

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	m "github.com/whippet/corgi/internal/monitoring"
	"github.com/whippet/corgi/internal/testdb"
)

func TestRejectBeforeDatabaseAccess(t *testing.T) {
	q := Query{WorkspaceID: "w", ProjectID: "child", TaskID: "id"}
	for _, scopes := range [][]Scope{nil, {{}}, {{"other", ""}, {"w", "parent"}}} {
		if _, err := Read(t.Context(), nil, scopes, q); !errors.Is(err, ErrForbidden) {
			t.Fatalf("%v: %v", scopes, err)
		}
	}
}

func TestRead(t *testing.T) {
	ctx := t.Context()
	db, err := pgxpool.New(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(ctx, `
 INSERT INTO identity_workspaces(workspace_id,name) VALUES ('w','W'),('other','Other');
 INSERT INTO catalog_projects(workspace_id,project_id,slug,name,parent_project_id) VALUES
 ('w','p','p','Publisher',null),('w','c','c','Consumer','p'),('other','x','x','External',null);
 INSERT INTO catalog_upstream_agents(workspace_id,project_id,agent_id,alias,name,connection_mode,role)
 VALUES ('w','p','a','a','Alpha','outbound','manager'),('other','x','a','a','External','outbound','worker');
 INSERT INTO catalog_agent_groups(workspace_id,project_id,group_id,name) VALUES ('w','p','g','Group');
 INSERT INTO catalog_agent_group_members(workspace_id,project_id,group_id,agent_id) VALUES ('w','p','g','a');
 INSERT INTO catalog_published_targets(workspace_id,project_id,alias,agent_id) VALUES ('w','p','alias','a');
 INSERT INTO catalog_publication_versions(workspace_id,project_id,alias,revision,agent_card) VALUES ('w','p','alias',2,'{}');
 INSERT INTO identity_access_clients(workspace_id,client_id,name) VALUES ('w','c','client');
 INSERT INTO identity_project_grants(workspace_id,client_id,project_id) VALUES ('w','c','c');
 INSERT INTO scheduler_contexts(workspace_id,project_id,client_id,tenant,context_id) VALUES ('w','c','c','t','ctx');
 INSERT INTO scheduler_tasks(publication_project_id,workspace_id,project_id,task_id,client_id,tenant,context_id,alias,revision,status,created_at)
 VALUES ('p','w','c','child','c','t','ctx','alias',2,'working',to_timestamp(3));
 INSERT INTO monitoring_task_facts(workspace_id,project_id,task_id,source_project_id,parent_task_id,
 target,revision,group_id,status,accepted_at,completed_at,outcome,reason,attribution,evidence)
 SELECT w,p,id,src,parent,'alias','2',CASE WHEN id<>'parent' THEN 'g' END,status,to_timestamp(atime),to_timestamp(ctime),'unknown','','',''
 FROM (VALUES
 ('w','c','root','p','parent','completed',1,30),
 ('w','c','parent','p',null,'completed',1,2),
 ('w','c','child','p','root','working',1,null),
 ('w','c','grandchild','p','child','completed',1,10),
 ('w','c','dispatch','p',null,'completed',1,30),
 ('w','c','accepted','p',null,'submitted',10,null),
 ('w','c','excluded','p',null,'submitted',20,null),
 ('w','p','root','p',null,'completed',10,null),
 ('w','p','private','p','root','completed',10,11),
 ('other','x','root','x',null,'completed',10,11)
 ) v(w,p,id,src,parent,status,atime,ctime);
 INSERT INTO monitoring_attempt_facts(workspace_id,project_id,task_id,source_project_id,attempt_id,
 agent_id,agent_version,dispatched_at,ended_at,outcome,reason,attribution,evidence,is_first,retry,reassigned)
 SELECT 'w',p,id,'p',aid,'a','v1',to_timestamp(d),to_timestamp(e),'failure','timeout','','',d=1,d>1,d>1
 FROM (VALUES ('c','root','a1',1,2),('c','root','a2',3,10),('c','root','a3',21,29),
 ('c','dispatch','sent',10,29),('c','child','open',1,null),('p','root','private',10,null)) v(p,id,aid,d,e);
 UPDATE monitoring_task_facts SET queued_at=accepted_at, deadline=accepted_at
 WHERE project_id='p' AND task_id='root'`)
	if err != nil {
		t.Fatal(err)
	}
	read := func(q Query, scopes ...Scope) Result {
		t.Helper()
		r, err := Read(ctx, db, scopes, q)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	c, p, w := Scope{"w", "c"}, Scope{"w", "p"}, Scope{"w", ""}
	q := Query{Range: m.Window{Start: time.Unix(10, 0), End: time.Unix(20, 0)}}
	r := read(q, c, c)
	f := r.Facts
	if len(f.Tasks) != 4 || f.Tasks[0].TaskID != "accepted" || f.Tasks[1].TaskID != "dispatch" ||
		f.Tasks[2].TaskID != "grandchild" || f.Tasks[3].TaskID != "root" ||
		len(f.Attempts) != 4 || !f.Attempts[1].First || !f.Attempts[2].Retry || !f.Attempts[3].Reassigned ||
		!f.Attempts[0].StartedAt.IsZero() || f.Attempts[0].Agent.SourceProjectID != "p" || f.UpdatedAt.IsZero() ||
		len(r.Agents)+len(r.AgentNames) != 0 || len(r.ProjectNames) != 1 {
		t.Fatalf("consumer: %+v", r)
	}
	q.Active = true
	r = read(q, c)
	if len(r.Facts.Tasks) != 5 || len(r.Facts.Attempts) != 5 || r.Facts.Attempts[0].AttemptID != "open" {
		t.Fatalf("active: %+v", r.Facts)
	}
	if !r.Facts.Tasks[1].Deadline.IsZero() {
		t.Fatal("deadline without reaper timeout")
	}
	q.TaskTimeout = 77*time.Second + time.Nanosecond
	current := m.Current(q.Range.End, time.Minute, nil, read(q, c).Facts)
	if len(current.ActiveTasks) != 2 || !current.ActiveTasks[0].Deadline.IsZero() ||
		!current.ActiveTasks[1].Deadline.Equal(time.Unix(80, 0)) ||
		len(current.TimeoutRisk) != 1 || current.TimeoutRisk[0].TaskID != "child" ||
		len(current.Running) != 0 || len(current.Dispatched) != 1 {
		t.Fatalf("live evidence: %+v", current)
	}
	q.GroupID = "unrelated"
	if r := read(q, w); len(r.Facts.Tasks)+len(r.Members)+len(r.Agents) != 0 {
		t.Fatalf("unrelated group: %+v", r)
	}
	q.GroupID = "g"
	r = read(q, p)
	if len(r.Agents) != 0 || len(r.Facts.Tasks) != 2 {
		t.Fatalf("partial grants: %+v", r)
	}
	// Recent acceptance is still counted, but missing end times cannot reopen terminal work.
	live := m.Current(q.Range.End, time.Minute, nil, r.Facts)
	if live.Recent[0].ExternalCalls != 1 || live.Recent[0].Completed != 1 ||
		len(live.ActiveTasks)+live.Queued+len(live.TimeoutRisk)+len(live.Dispatched) != 0 {
		t.Fatalf("terminal task: %+v", live)
	}
	k := m.AgentKey{WorkspaceID: "w", SourceProjectID: "p", AgentID: "a"}
	for _, scopes := range [][]Scope{{w, p}, {c, p}} {
		r = read(q, scopes...)
		if !slices.Equal(r.Agents, []m.AgentKey{k}) || !slices.Equal(r.Members, r.Agents) || r.AgentTypes[k] != "manager" ||
			r.AgentNames[k] != "Alpha" || r.GroupNames[GroupKey{"w", "p", "g"}] != "Group" || r.ProjectNames[c] != "Consumer" ||
			len(r.Facts.Tasks) != 7 {
			t.Fatalf("catalog: %+v", r)
		}
	}
	// Selecting one child must not hide an ungranted sibling from the capacity check.
	_, err = db.Exec(ctx, `INSERT INTO catalog_projects(workspace_id,project_id,slug,name,parent_project_id)
 VALUES ('w','s','s','Sibling','p')`)
	if err != nil {
		t.Fatal(err)
	}
	q.WorkspaceID, q.ProjectID, q.SourceProjectID = "w", "c", "p"
	if r := read(q, c, p); len(r.Agents) != 0 || len(r.Facts.Tasks) != 5 {
		t.Fatalf("shared capacity: %+v", r)
	}
	r = read(Query{WorkspaceID: "w", ProjectID: "c", TaskID: "root"}, w)
	if len(r.Facts.Tasks) != 3 || r.Facts.Tasks[0].TaskID != "child" || r.Facts.Tasks[1].TaskID != "parent" ||
		r.Facts.Tasks[1].GroupID != "" || r.Facts.Tasks[2].GroupID != "g" || r.Facts.Tasks[2].TaskID != "root" || len(r.Facts.Attempts) != 4 {
		t.Fatalf("history: %+v", r.Facts)
	}
}
