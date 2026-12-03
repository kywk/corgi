package gateway

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAdminTaskQuery(t *testing.T) {
	for _, test := range []struct {
		query, status, keyword string
		limit                  int
		matchQueueReason       bool
	}{
		{query: "project_id=alpha"},
		{query: "limit=200&status=queued&q=%20CAPACITY%20", status: "queued", keyword: "capacity", limit: 200, matchQueueReason: true},
		{query: "status=failed&q=CAPACITY", status: "failed", keyword: "capacity", limit: 50},
		{query: "q=%EF%BB%BFWork%E2%80%83", keyword: "work", limit: 50},
		{query: "q=%C4%B0", keyword: "i\u0307", limit: 50},
		{query: "q=%25_%5C", keyword: `%_\`, limit: 50},
	} {
		t.Run(test.query, func(t *testing.T) {
			query, err := url.ParseQuery(test.query)
			if err != nil {
				t.Fatal(err)
			}
			got, err := parseAdminTaskQuery(query)
			if err != nil || got.limit != test.limit || got.status != test.status || got.keyword != test.keyword ||
				got.canMatchQueueReason != test.matchQueueReason {
				t.Fatalf("got %+v (%v) for %s", got, err, test.query)
			}
		})
	}
	for _, raw := range []string{"limit=", "limit=0", "limit=201", "limit=abc", "status=unknown", "cursor=broken!", "q=%00"} {
		t.Run(raw, func(t *testing.T) {
			query, err := url.ParseQuery(raw)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := parseAdminTaskQuery(query); err == nil {
				t.Fatalf("accepted invalid query %s", raw)
			}
		})
	}
}

func TestAdminTaskCursor(t *testing.T) {
	task := Task{ID: "task-" + strings.Repeat("x", 123), CreatedAt: time.Date(2025, 1, 2, 3, 4, 5, 123456000, time.UTC)}
	opts, err := parseAdminTaskQuery(url.Values{"cursor": {encodeTaskCursor(task)}})
	if err != nil || opts.limit != 50 || opts.position == nil || opts.position.id != task.ID || !opts.position.createdAt.Equal(task.CreatedAt) {
		t.Fatalf("cursor did not round-trip: %+v (%v)", opts, err)
	}
	for _, token := range []string{
		encodeTaskCursor(Task{ID: "task/invalid", CreatedAt: task.CreatedAt}), strings.Repeat("A", 257),
	} {
		if _, err := decodeTaskCursor(token); err == nil {
			t.Fatalf("accepted invalid cursor %q", token)
		}
	}
}

func adminTaskFixtureDB(t *testing.T, f fixture) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func seedAdminTask(t *testing.T, db *sql.DB, task Task, model string, requests int64) {
	t.Helper()
	if task.Capability == "" {
		task.Capability = "work"
	}
	if task.WorkspaceID == "" {
		task.WorkspaceID = "qa"
	}
	_, err := db.Exec(`INSERT INTO gateway_tasks (id,project_id,workspace_id,user_id,capability,tools,model_id,model_requests,
		input,resume_input,background,policy_version,status,reason_code,result_ref,prior_result_ref,idempotency_key,request_hash,created_at,updated_at)
		VALUES ($1,$2,$3,'fixture-user',$4,ARRAY[]::text[],$5,$6,$7,$7,'private-context',1,$8,$9,$10,'private-prior',$1,$7,$11,$11)`,
		task.ID, task.ProjectID, task.WorkspaceID, task.Capability, model, requests, []byte(`"private-input"`), task.Status, task.ReasonCode, task.ResultRef, task.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
}

func wantAdminTaskIDs(t *testing.T, tasks []adminTask, ids ...string) {
	t.Helper()
	got := make([]string, 0, len(tasks))
	for _, task := range tasks {
		got = append(got, task.ID)
	}
	if !slices.Equal(got, ids) {
		t.Fatalf("got tasks %v, want %v", got, ids)
	}
}

func TestPostgresAdminTaskPagination(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy("qa")
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	admin := f.key("alpha", RoleProjectAdmin).Token
	db := adminTaskFixtureDB(t, f)
	at := time.Date(2025, 1, 2, 3, 4, 5, 123456000, time.UTC)
	for _, task := range []Task{
		{ID: "task-09", ProjectID: "alpha", Status: "succeeded", CreatedAt: at.Add(time.Second)},
		{ID: "task-10", ProjectID: "alpha", Status: "queued", CreatedAt: at},
		{ID: "task-11", ProjectID: "beta", Status: "failed", ReasonCode: "execution_failed", CreatedAt: at},
		{ID: "task-12", ProjectID: "alpha", Status: "cancelled", ReasonCode: "cancelled", CreatedAt: at},
		{ID: "task-13", ProjectID: "alpha", Status: "succeeded", ResultRef: "private-result", CreatedAt: at.Add(-time.Second)},
	} {
		seedAdminTask(t, db, task, "", 0)
	}
	read := func(query, token string) adminTaskPage {
		return unpack[adminTaskPage](t, f.want(200, "GET", "/admin/tasks?"+query, token, "", nil))
	}
	first := read("limit=2", testAdmin)
	wantAdminTaskIDs(t, first.Tasks, "task-09", "task-10")
	if first.NextCursor == "" {
		t.Fatal("first page did not return a cursor")
	}
	seedAdminTask(t, db, Task{ID: "task-00", ProjectID: "beta", Status: "succeeded", CreatedAt: at.Add(2 * time.Second)}, "", 0)
	second := read("limit=2&cursor="+url.QueryEscape(first.NextCursor), testAdmin)
	wantAdminTaskIDs(t, second.Tasks, "task-11", "task-12")
	if second.NextCursor == "" {
		t.Fatal("second page did not return a cursor")
	}
	last := read("limit=2&cursor="+url.QueryEscape(second.NextCursor), testAdmin)
	wantAdminTaskIDs(t, last.Tasks, "task-13")
	if last.NextCursor != "" || last.Tasks[0].ResultRef != "" {
		t.Fatalf("unexpected final page %+v", last)
	}

	const scoped = "status=succeeded&limit=1"
	filtered := read(scoped, admin)
	wantAdminTaskIDs(t, filtered.Tasks, "task-09")
	filteredLast := read(scoped+"&cursor="+url.QueryEscape(filtered.NextCursor), admin)
	wantAdminTaskIDs(t, filteredLast.Tasks, "task-13")
	if filteredLast.NextCursor != "" {
		t.Fatal("there is no next page after an exact-size final page")
	}

	legacy := f.want(200, "GET", "/admin/tasks?project_id=alpha", admin, "", nil)
	wantAdminTaskIDs(t, unpack[adminTaskPage](t, legacy).Tasks, "task-09", "task-10", "task-12", "task-13")
	if fields := unpack[map[string]json.RawMessage](t, legacy); len(fields) != 1 || fields["tasks"] == nil {
		t.Fatalf("legacy envelope changed: %s", legacy.body)
	}
	detail := f.want(200, "GET", "/admin/tasks/task-13", admin, "", nil)
	if got := unpack[Task](t, detail); got.ID != "task-13" || got.Status != "succeeded" || got.UserID != "fixture-user" {
		t.Fatalf("wrong exact task: %+v", got)
	}
	for _, response := range []wireResponse{legacy, detail} {
		if strings.Contains(string(response.body), "private-") || strings.Contains(string(response.body), "result_ref") {
			t.Fatalf("Admin response exposed private task fields: %s", response.body)
		}
	}
	checkFault(t, f.want(404, "GET", "/admin/tasks/task-11", admin, "", nil), "not_found")
	checkFault(t, f.want(404, "GET", "/admin/tasks/task-13-other", admin, "", nil), "not_found")
	checkFault(t, f.want(404, "GET", "/admin/tasks?project_id=beta&limit=1", admin, "", nil), "not_found")
	checkFault(t, f.want(400, "GET", "/admin/tasks?limit=201", testAdmin, "", nil), "invalid_request")
}

func TestPostgresAdminTaskSearch(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy("qa")
	policy.ModelRequestBudget = 10
	policy.Capabilities = append(policy.Capabilities, "Review_Doc")
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	paused := policy
	paused.MaxConcurrency = 0
	f.project("paused", paused, paused)
	db := adminTaskFixtureDB(t, f)
	at := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	for i := 0; i < defaultTaskPageLimit+5; i++ {
		seedAdminTask(t, db, Task{ID: fmt.Sprintf("task-new-%02d", i), ProjectID: "alpha", Status: "queued", CreatedAt: at}, "", 0)
	}
	for _, id := range []string{"task-paused-1", "task-paused-2"} {
		seedAdminTask(t, db, Task{ID: id, ProjectID: "paused", Status: "queued", CreatedAt: at.Add(-time.Second)}, "", 0)
	}
	read := func(query string) adminTaskPage {
		return unpack[adminTaskPage](t, f.want(200, "GET", "/admin/tasks?"+query, testAdmin, "", nil))
	}
	const reasonQuery = "status=queued&q=%20CONCURRENCY_EXHAUSTED%20&limit=1"
	first := read(reasonQuery)
	wantAdminTaskIDs(t, first.Tasks, "task-paused-1")
	if first.Tasks[0].ReasonCode != reasonProjectConcurrency || first.NextCursor == "" {
		t.Fatalf("live reason not applied before pagination: %+v", first)
	}
	last := read(reasonQuery + "&cursor=" + url.QueryEscape(first.NextCursor))
	wantAdminTaskIDs(t, last.Tasks, "task-paused-2")
	if last.NextCursor != "" {
		t.Fatalf("unexpected cursor on last matching task: %q", last.NextCursor)
	}

	seedAdminTask(t, db, Task{ID: "task-review", ProjectID: "beta", Capability: "Review_Doc", Status: "failed",
		ReasonCode: "execution_failed", CreatedAt: at}, "", 0)
	for _, query := range []string{"q=REVIEW_DOC", "q=EXECUTION_FAIL&status=failed", "q=Q%41&project_id=beta"} {
		wantAdminTaskIDs(t, read(query).Tasks, "task-review")
	}
	for _, query := range []string{"q=%25", "q=review%25doc", "q=fixture-user", "q=private-input", "q=REVIEW_DOC&status=queued"} {
		if page := read(query); page.Tasks == nil || len(page.Tasks) != 0 || page.NextCursor != "" {
			t.Fatalf("expected a non-null empty page for %s, got %+v", query, page)
		}
	}

	for i, project := range []string{"alpha", "beta", "alpha"} {
		seedAdminTask(t, db, Task{ID: fmt.Sprintf("task-model-%d", i), ProjectID: project, Status: "queued", CreatedAt: at}, "assist", 1)
	}
	model := map[string]any{"name": "Assist", "endpoint": "https://example.test/provider", "model": "assist", "enabled": true, "credential": "fixture-model"}
	f.want(200, "PUT", "/admin/projects/alpha/models/assist", testAdmin, "", model)
	node := f.node("Runner-Blue", "managed", "alpha", "beta")
	modelPage := read("q=TASK-MODEL")
	wantAdminTaskIDs(t, modelPage.Tasks, "task-model-0", "task-model-1", "task-model-2")
	if modelPage.Tasks[0].ReasonCode != "" || modelPage.Tasks[1].ReasonCode != reasonModelNotReady || modelPage.Tasks[2].ReasonCode != "" {
		t.Fatalf("model readiness crossed project scope or differed between tasks: %+v", modelPage.Tasks)
	}
	assignment := f.claim(200, "Runner-Blue", node, "admin-task-search")
	f.finish(200, "Runner-Blue", node, assignment, "failed", "")
	match := read("q=RUNNER-BLUE&status=failed")
	wantAdminTaskIDs(t, match.Tasks, assignment.TaskID)
	if attempt := match.Tasks[0].Attempt; attempt == nil || attempt.ID != assignment.AttemptID || attempt.LeaseVersion != assignment.LeaseVersion {
		t.Fatalf("attempt projection is incomplete: %+v", attempt)
	}
	f.want(200, "PUT", "/admin/projects/beta/models/assist", testAdmin, "", model)
	if got := read("q=TASK-MODEL-1").Tasks; len(got) != 1 || got[0].ReasonCode != "" {
		t.Fatalf("model readiness persisted across requests: %+v", got)
	}
}
