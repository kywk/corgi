package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const legacyVisibilityPath = "/admin/projects/alpha/legacy-visibility"

func startConsumerLineageFixture(f fixture, admin AdminConfig, clock func() time.Time) (fixture, *Gateway) {
	f.t.Helper()
	app, err := open(context.Background(), f.config, admin, false, clock)
	if err != nil {
		f.t.Fatalf("open lineage fixture: %v", err)
	}
	server := httptest.NewServer(app.Handler())
	f.t.Cleanup(func() {
		server.Close()
		app.Close()
	})
	f.base = server.URL
	return f, app
}

func lineageFixture(t *testing.T) (fixture, *Gateway, *atomic.Int64, time.Time) {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.LeaseTTL = 10 * time.Minute
	f.config.A2A = &A2AConfig{PublicURL: "https://agent.example.test/a2a", ProjectID: "alpha", WorkspaceID: "qa",
		AgentID: testAgent, Description: "Consumer lineage fixture"}
	start := time.Now().UTC().Truncate(time.Second)
	clock := new(atomic.Int64)
	clock.Store(start.Unix())
	f, app := startConsumerLineageFixture(f, AdminConfig{}, func() time.Time { return time.Unix(clock.Load(), 0) })
	p := basicPolicy("qa", "ops")
	f.project("alpha", p, p)
	f.addAgent(testAgent, "work", routeNone, 0)
	f.assignAgent("alpha", "qa", testAgent)
	return f, app, clock, start
}

type lineageFixtureFailure struct {
	Status int
	Error  apiError
}

func governanceLineageFixture(t *testing.T) map[string]lineageFixtureFailure {
	t.Helper()
	data, err := os.ReadFile("../../contracts/fixtures/consumer-governance/http.json")
	if err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		Endpoints []struct {
			Route         string
			Action        string
			SuccessStatus int `json:"success_status"`
		}
		Errors []struct {
			Case string
			lineageFixtureFailure
		}
	}
	if err := json.Unmarshal(data, &frozen); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, endpoint := range frozen.Endpoints {
		if endpoint.Route == "PUT /v1/admin/projects/{project_id}/legacy-visibility" {
			found = endpoint.Action == "platform_admin" && endpoint.SuccessStatus == 200
		}
	}
	if !found {
		t.Fatal("frozen legacy visibility operation is missing or has an unexpected gate")
	}
	failures := make(map[string]lineageFixtureFailure)
	for _, example := range frozen.Errors {
		failures[example.Case] = example.lineageFixtureFailure
	}
	return failures
}

func TestPostgresConsumerLineageGA1GA2(t *testing.T) {
	f, app, clock, start := lineageFixture(t)
	frozen := governanceLineageFixture(t)
	root := f.key("alpha", RoleProject, "qa")
	other := f.key("alpha", RoleProject, "qa")
	otherWorkspace := f.key("alpha", RoleProject, "ops")
	if root.Key.LineageID != root.Key.ID || other.Key.LineageID != other.Key.ID {
		t.Fatal("newly issued keys must begin their own lineages")
	}
	rotate := "/admin/projects/alpha/keys/" + root.Key.ID + "/rotate"
	f.backfillKeyForRotation("/admin/projects/alpha/keys/" + root.Key.ID)
	request := taskInput("shared-request")
	id := f.submit(root.Token, request)
	worker := f.node("lineage-worker", "self_managed", "alpha")
	f.finish(200, "lineage-worker", worker, f.claim(200, "lineage-worker", worker, "first-attempt"), "succeeded", "result/first")
	reserve := map[string]any{"workspace_id": "qa", "node_id": "lineage-worker", "idempotency_key": "first-lease"}
	lease := unpack[ResourceLease](t, f.want(201, "POST", "/resources/leases", root.Token, "alice", reserve))
	leasePath := "/resources/leases/" + lease.ID
	rotated := unpack[issuedKey](t, f.want(201, "POST", rotate, testAdmin, "", nil))
	if rotated.Key.ID == root.Key.ID || rotated.Key.LineageID != root.Key.LineageID {
		t.Fatal("rotation must use a new key ID in the original lineage")
	}
	if replay := f.submit(rotated.Token, request); replay != id {
		t.Fatalf("same-lineage retry returned %q, want %q", replay, id)
	}
	if ref := f.task(rotated.Token, id).ResultRef; ref != "result/first" {
		t.Fatalf("rotated key returned result reference %q", ref)
	}
	for _, credential := range []string{rotated.Token, ""} {
		f.want(200, "GET", leasePath, credential, "alice", nil)
	}
	f.want(200, "POST", leasePath+"/renew", rotated.Token, "alice", map[string]int{"lease_version": 1})
	f.want(201, "POST", "/resources/leases", rotated.Token, "alice", reserve)
	if ref := f.task("", id).ResultRef; ref != "result/first" {
		t.Fatal("embedded owner could not read the task")
	}
	if replay := f.submit("", request); replay != id {
		t.Fatal("embedded owner lost its Project-scoped retry")
	}

	taskPath := "/tasks/" + id
	for _, scope := range []struct {
		name, key, user string
	}{
		{"same-user-other-lineage", other.Token, "alice"},
		{"other-user", rotated.Token, "bob"},
	} {
		expected := frozen[scope.name]
		got := f.want(expected.Status, "GET", taskPath, scope.key, scope.user, nil)
		if unpack[map[string]apiError](t, got)["error"] != expected.Error {
			t.Fatalf("task denial differs from frozen case %s", scope.name)
		}
		f.want(404, "GET", taskPath+"/result", scope.key, scope.user, nil)
		f.want(404, "POST", taskPath+"/cancel", scope.key, scope.user, nil)
		f.want(404, "POST", taskPath+"/resume", scope.key, scope.user,
			map[string]any{"input": map[string]string{"reply": "ready"}, "idempotency_key": "resume"})
		f.want(404, "GET", leasePath, scope.key, scope.user, nil)
		f.want(404, "POST", leasePath+"/renew", scope.key, scope.user, map[string]int{"lease_version": 1})
		f.want(404, "POST", leasePath+"/release", scope.key, scope.user, map[string]any{"lease_version": 1, "reclaimed": true})
	}
	f.want(404, "POST", "/resources/leases", other.Token, "alice", reserve)
	otherID := f.submit(other.Token, request)
	if otherID == id || f.submit(other.Token, request) != otherID {
		t.Fatal("different lineages must have independent task receipts")
	}
	f.want(409, "POST", "/tasks", rotated.Token, "bob", request)

	t.Run("A2A", func(t *testing.T) {
		f := f
		f.t = t
		message := a2aTestMessage("lineage-message", "", "", `[{"text":"fixture"}]`)
		type result struct{ Task a2aTask }
		task := unpack[result](t, f.a2aResult(200, 0, root.Token, "alice", "SendMessage", message)).Task
		get := map[string]string{"id": task.ID}
		f.a2aResult(200, 0, rotated.Token, "alice", "GetTask", get)
		f.a2aResult(200, 0, "", "", "GetTask", get)
		f.a2aResult(200, -32001, other.Token, "alice", "GetTask", get)
		f.a2aResult(200, -32001, other.Token, "alice", "CancelTask", get)
		resume := a2aTestMessage("lineage-resume", task.ID, "", `[{"text":"fixture"}]`)
		f.a2aResult(200, -32001, other.Token, "alice", "SendMessage", resume)
		list := unpack[a2aListResponse](t, f.a2aResult(200, 0, other.Token, "alice", "ListTasks", struct{}{}))
		if list.TotalSize != 0 || len(list.Tasks) != 0 {
			t.Fatal("A2A listed a task in another lineage")
		}
	})

	until := start.Add(time.Minute)
	p := unpack[Project](t, f.want(200, "PUT", legacyVisibilityPath, testAdmin, "", map[string]any{"until": until}))
	if p.LegacyVisibilityUntil == nil || !p.LegacyVisibilityUntil.Equal(until) {
		t.Fatal("Project did not return the requested transition period")
	}
	f.want(200, "GET", taskPath, other.Token, "alice", nil)
	f.want(200, "GET", leasePath, other.Token, "alice", nil)
	f.want(404, "GET", taskPath, otherWorkspace.Token, "alice", nil)
	f.want(404, "GET", taskPath, other.Token, "bob", nil)
	f.want(404, "GET", leasePath, other.Token, "bob", nil)
	if f.submit(rotated.Token, request) != id || f.submit(other.Token, request) != otherID {
		t.Fatal("enabling transition changed previously separate receipts")
	}
	transition := taskInput("transition-request")
	transitionID := f.submit(rotated.Token, transition)
	if f.submit(other.Token, transition) != transitionID {
		t.Fatal("transition did not restore Project-wide replay")
	}
	for _, entry := range []struct{ action, column, id string }{
		{"task.read", "task_id", id}, {"resource.read", "request_id", lease.ID},
	} {
		var found bool
		query := `SELECT EXISTS (SELECT 1 FROM gateway_audit WHERE project_id='alpha' AND workspace_id='qa'
			AND user_id='alice' AND credential_id=$1 AND action=$2 AND reason_code='legacy_visibility' AND ` + entry.column + `=$3)`
		if err := app.db.QueryRow(query, other.Key.ID, entry.action, entry.id).Scan(&found); err != nil || !found {
			t.Fatalf("missing %s transition audit: %v", entry.action, err)
		}
	}
	clock.Store(until.Unix())
	f.want(404, "GET", taskPath, other.Token, "alice", nil)
	f.want(404, "GET", leasePath, other.Token, "alice", nil)
	if f.submit(other.Token, transition) == transitionID {
		t.Fatal("expired transition still has Project-wide replay")
	}
	f.want(200, "PUT", legacyVisibilityPath, testAdmin, "", map[string]any{"until": until.Add(time.Minute)})
	p = unpack[Project](t, f.want(200, "PUT", legacyVisibilityPath, testAdmin, "", map[string]any{"until": nil}))
	if p.LegacyVisibilityUntil != nil {
		t.Fatal("cleared transition must be null")
	}
	f.want(404, "GET", taskPath, other.Token, "alice", nil)
	f.want(200, "POST", leasePath+"/release", rotated.Token, "alice", map[string]any{"lease_version": 1, "reclaimed": true})

	keys := unpack[map[string][]ProjectKey](t, f.want(200, "GET", "/admin/projects/alpha/keys", testAdmin, "", nil))["keys"]
	for _, key := range keys {
		if key.ID == rotated.Key.ID {
			if key.LineageID != root.Key.ID || key.ExpiresAt == nil || key.LastUsedAt == nil {
				t.Fatal("rotated key list entry is missing lineage or timestamps")
			}
			return
		}
	}
	t.Fatal("rotated key missing from Key list")
}

func TestPostgresConsumerLineageLegacyVisibilityRoute(t *testing.T) {
	f := newPostgresFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	admin := releaseTestAdmin(map[string][]Grant{
		"other-platform-manager": {{Role: RolePlatformAdmin, Scope: Scope{ProjectID: "beta"}}},
	})
	f, app := startConsumerLineageFixture(f, admin, func() time.Time { return now })
	policy := basicPolicy("qa")
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	projectAdmin := f.key("alpha", RoleProjectAdmin)
	consumer := f.key("alpha", RoleProject, "qa")

	until := now.Add(180 * 24 * time.Hour)
	body := map[string]any{"until": until}
	checkFault(t, f.want(403, "PUT", legacyVisibilityPath, projectAdmin.Token, "", body), "forbidden")
	checkFault(t, f.want(403, "PUT", legacyVisibilityPath, consumer.Token, "alice", body), "forbidden")
	checkFault(t, f.releaseWant(404, "PUT", legacyVisibilityPath, "other-platform-manager", body), "not_found")
	missing := strings.Replace(legacyVisibilityPath, "/alpha/", "/missing/", 1)
	checkFault(t, f.want(404, "PUT", missing, testAdmin, "", body), "not_found")
	for _, invalidBody := range []map[string]any{
		{}, {"until": "invalid"}, {"until": now}, {"until": until.Add(time.Second)},
	} {
		checkFault(t, f.want(400, "PUT", legacyVisibilityPath, testAdmin, "", invalidBody), "invalid_request")
	}

	project := unpack[Project](t, f.want(200, "PUT", legacyVisibilityPath, testAdmin, "", body))
	stored := unpack[Project](t, f.want(200, "GET", "/admin/projects/alpha", projectAdmin.Token, "", nil))
	if project.ID != "alpha" || project.LegacyVisibilityUntil == nil || !project.LegacyVisibilityUntil.Equal(until) ||
		stored.LegacyVisibilityUntil == nil || !stored.LegacyVisibilityUntil.Equal(until) {
		t.Fatal("legacy visibility was not saved to the requested Project")
	}
	var audited bool
	err := app.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM gateway_audit WHERE project_id='alpha'
		AND action='project.legacy_visibility' AND reason_code='legacy_visibility_enabled' AND outcome='ok')`).Scan(&audited)
	if err != nil || !audited {
		t.Fatalf("missing successful legacy visibility update audit: %v", err)
	}
}

func TestPostgresConsumerLineageMigration045(t *testing.T) {
	f := newPostgresFixture(t)
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE gateway_schema_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`)
	files, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		version, err := strconv.Atoi(strings.TrimSuffix(file.Name(), ".sql"))
		if err != nil {
			t.Fatal(err)
		}
		if version >= 45 {
			break
		}
		body, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
		exec("INSERT INTO gateway_schema_migrations(version) VALUES ($1)", version)
	}
	policy, err := json.Marshal(basicPolicy("qa"))
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO gateway_projects(id,name,background,policy_version,limits,policy)
		VALUES ('alpha','Fixture','',1,$1,$1)`, string(policy))
	exec(`INSERT INTO gateway_policy_versions(project_id,version,limits,policy) VALUES ('alpha',1,$1,$1)`, string(policy))
	exec(`INSERT INTO gateway_workspaces(project_id,id,name,enabled) VALUES ('alpha','qa','Fixture',true)`)
	makeLegacyKey := func(id string) string {
		t.Helper()
		credential, err := randomID("gw_project_")
		if err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO gateway_keys(id,project_id,name,role,workspace_ids,token_hash,created_at)
			VALUES ($1,'alpha','Fixture','project','{qa}',$2,now())`, id, tokenHash(credential))
		return credential
	}
	legacy := makeLegacyKey("original-key")
	exec(`INSERT INTO gateway_tasks(id,project_id,workspace_id,user_id,key_id,capability,tools,model_id,model_requests,
		input,background,policy_version,status,result_ref,idempotency_key,request_hash,created_at,updated_at)
		VALUES ('original-task','alpha','qa','alice','original-key','work','{}','',0,'{}','',1,'succeeded',
			'result/original','original-request',$1,now(),now())`, taskSubmissionHash("alice", taskInput("original-request"), nil))
	exec(`INSERT INTO gateway_nodes(id,name,kind,mode,pool_id,capacity,project_ids,token_hash,model_route)
		VALUES ('original-node','Fixture','worker','self_managed','shared',1,'{alpha}',$1,'none')`, []byte{42})
	exec(`INSERT INTO gateway_resource_leases(id,project_id,workspace_id,user_id,key_id,node_id,pool_id,status,expires_at,
		idempotency_key,request_hash) VALUES ('original-lease','alpha','qa','alice','original-key','original-node','shared',
		'released',now(),'original-lease-request',$1)`, []byte{1})

	f.base = f.start()
	f.addAgent(testAgent, "work", routeNone, 0)
	f.assignAgent("alpha", "qa", testAgent)
	f.want(200, "GET", "/tasks/original-task", legacy, "alice", nil)
	later := makeLegacyKey("late-key")
	f.want(200, "GET", "/tasks/original-task", later, "alice", nil)
	f.want(200, "GET", "/resources/leases/original-lease", later, "alice", nil)
	f.want(404, "GET", "/tasks/original-task", later, "bob", nil)
	f.want(404, "GET", "/resources/leases/original-lease", later, "bob", nil)
	if f.submit(later, taskInput("original-request")) != "original-task" {
		t.Fatal("a legacy submission lost its original receipt")
	}
	f.backfillKeyForRotation("/admin/projects/alpha/keys/late-key")
	rotated := unpack[issuedKey](t, f.want(201, "POST", "/admin/projects/alpha/keys/late-key/rotate", testAdmin, "", nil))
	if rotated.Key.LineageID != "late-key" {
		t.Fatal("key created by an old writer did not start its own lineage")
	}
	newTask := f.submit(rotated.Token, taskInput("post-upgrade-request"))
	f.want(404, "GET", "/tasks/"+newTask, legacy, "alice", nil)

	migration, err := migrations.ReadFile("migrations/045.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(migration))
	var originalKey, lateKey, rotatedKey, taskLineage string
	var legacyTask, legacyLease *string
	err = db.QueryRow(`SELECT (SELECT lineage_id FROM gateway_keys WHERE id='original-key'),
		(SELECT lineage_id FROM gateway_keys WHERE id='late-key'), (SELECT lineage_id FROM gateway_keys WHERE id=$1),
		(SELECT key_lineage_id FROM gateway_tasks WHERE id=$2),
		(SELECT key_lineage_id FROM gateway_tasks WHERE id='original-task'),
		(SELECT key_lineage_id FROM gateway_resource_leases WHERE id='original-lease')`, rotated.Key.ID, newTask).
		Scan(&originalKey, &lateKey, &rotatedKey, &taskLineage, &legacyTask, &legacyLease)
	if err != nil {
		t.Fatal(err)
	}
	if originalKey != "original-key" || lateKey != "late-key" || rotatedKey != lateKey || taskLineage != lateKey ||
		legacyTask != nil || legacyLease != nil {
		t.Fatal("migration replay altered existing lineage or historical visibility")
	}
}

func TestPostgresConsumerLineageD7(t *testing.T) {
	f, _, clock, start := lineageFixture(t)
	key := unpack[issuedKey](t, f.want(201, "POST", "/admin/projects/alpha/keys", testAdmin, "",
		map[string]any{"name": "Short expiry", "workspace_ids": []string{"qa"}, "expires_at": start.Add(time.Second)}))
	const workerID = "lineage-worker"
	worker := f.node(workerID, "self_managed", "alpha")
	id := f.submit(key.Token, taskInput("in-flight-at-expiry"))
	attempt := f.claim(200, workerID, worker, "expire-claim")
	clock.Store(start.Add(time.Second).Unix())
	f.want(401, "POST", "/tasks", key.Token, "alice", taskInput("after-expiry"))
	f.finish(200, workerID, worker, attempt, "succeeded", "result/finished")
	if task := f.task("", id); task.Status != "succeeded" || task.ResultRef != "result/finished" {
		t.Fatal("credential expiry interrupted an active attempt")
	}
	key = f.key("alpha", RoleProject, "qa")
	id = f.submit(key.Token, taskInput("in-flight-at-revoke"))
	attempt = f.claim(200, workerID, worker, "revoke-claim")
	f.want(204, "DELETE", "/admin/projects/alpha/keys/"+key.Key.ID, testAdmin, "", nil)
	task := f.task("", id)
	if task.Status != "cancelling" || task.ReasonCode != "policy_revoked" {
		t.Fatal("credential revocation did not stop the active attempt")
	}
	checkFault(t, f.finish(409, workerID, worker, attempt, "succeeded", "result/late"), "stale_lease")
}
