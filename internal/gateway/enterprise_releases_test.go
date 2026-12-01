package gateway

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"
)

type ea2Case struct {
	ReleaseFlow struct {
		Target    ReleaseTarget `json:"target"`
		Revisions []struct {
			Revision         int64              `json:"revision"`
			ChangeReasonCode string             `json:"change_reason_code"`
			Settings         companyAgentConfig `json:"settings"`
		} `json:"revisions"`
		Tasks []struct {
			Scope    Scope                `json:"scope"`
			Snapshot CompanyAgentSnapshot `json:"snapshot"`
			Charge   struct {
				Count       int    `json:"count"`
				AmountMinor int64  `json:"amount_minor"`
				Currency    string `json:"currency"`
			} `json:"charge"`
		} `json:"tasks"`
	} `json:"release_flow"`
	Failures []struct {
		ID     string `json:"id"`
		Expect struct {
			Status int                 `json:"status"`
			Body   map[string]apiError `json:"body"`
		} `json:"expect"`
	} `json:"failures"`
}

func readEA2(t *testing.T) ea2Case {
	t.Helper()
	raw, err := os.ReadFile("../../contracts/fixtures/enterprise-e0/versions.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases ea2Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func releaseTestAdmin(grants map[string][]Grant) AdminConfig {
	return AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		id := r.Header.Get("X-Test-Release-Actor")
		if roles := grants[id]; roles != nil {
			return AdminIdentity{Actor: Actor{Kind: "human", ID: id}, Grants: roles}, nil
		}
		return AdminIdentity{}, nil
	}}
}

func (f fixture) withReleaseAdmin(admin AdminConfig) fixture {
	f.t.Helper()
	server := httptest.NewServer(openEnterprise(f.t, f.config, admin).Handler())
	f.t.Cleanup(server.Close)
	f.base = server.URL
	return f
}

func releaseTestActor(id string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("X-Test-Release-Actor", id) }
}

func (f fixture) releaseWant(code int, method, path, actor string, body any) wireResponse {
	f.t.Helper()
	out, err := f.exchange(method, path, "", "", body, releaseTestActor(actor))
	if err != nil || out.code != code {
		f.t.Fatalf("%s %s as %s got %d %s (%v), want %d", method, path, actor, out.code, out.body, err, code)
	}
	return out
}

func (f fixture) releaseDB() *sql.DB {
	f.t.Helper()
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = db.Close() })
	return db
}

func (f fixture) seedPreReleaseSchema(db *sql.DB) {
	f.t.Helper()
	if _, err := db.Exec(`CREATE TABLE gateway_schema_migrations (version integer PRIMARY KEY,
		applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		f.t.Fatal(err)
	}
	for n := 1; n <= 9; n++ {
		tx, err := db.Begin()
		if err != nil {
			f.t.Fatal(err)
		}
		migration, err := migrations.ReadFile(fmt.Sprintf("migrations/%03d.sql", n))
		if err == nil {
			_, err = tx.Exec(string(migration))
		}
		if err == nil {
			_, err = tx.Exec("INSERT INTO gateway_schema_migrations(version) VALUES ($1)", n)
		}
		if err != nil {
			_ = tx.Rollback()
			f.t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			f.t.Fatal(err)
		}
	}
}

func releaseExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func releaseExpected(version int64) map[string]int64 {
	return map[string]int64{"expected_draft_version": version}
}

func releaseBody(base int64, reason string, settings any) map[string]any {
	return map[string]any{"base_revision": base, "change_reason_code": reason, "settings": settings}
}

func TestPostgresEA2ReleaseLifecycle(t *testing.T) {
	cases := readEA2(t)
	flow := cases.ReleaseFlow
	const author, reviewer, editor, auditor = "actor-admin-a", "actor-admin-b", "actor-editor-c", "actor-audit"
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = 10*time.Second, 30*time.Second
	scope := flow.Tasks[0].Scope
	agentID := flow.Target.AgentID
	f.config.Identity = func(r *http.Request) (Identity, error) {
		if r.Header.Get("X-Test-Host-Session") == "verified-project-session" {
			return Identity{Role: RoleProject, UserID: "alice", ProjectID: scope.ProjectID, WorkspaceIDs: []string{scope.WorkspaceID}}, nil
		}
		return Identity{}, nil
	}
	db := f.releaseDB()
	f.seedPreReleaseSchema(db)
	policy := basicPolicy(scope.WorkspaceID)
	policy.Tools = flow.Revisions[1].Settings.Tools
	policy.ModelIDs = []string{flow.Revisions[0].Settings.ModelID, flow.Revisions[1].Settings.ModelID}
	policy.MaxConcurrency, policy.ModelRequestBudget = 4, 30
	rawPolicy, _ := json.Marshal(policy)
	original := CompanyAgent{ID: agentID, companyAgentConfig: flow.Revisions[0].Settings}
	original.Enabled, original.Name, original.Capability = true, "Notes", "work"
	original.ModelRequests, original.Harness = 2, "fixture-original-harness"
	original.Skills = []string{"notes.format", "notes.review"}
	policyVersion := flow.Tasks[0].Snapshot.PolicyVersion
	releaseExec(t, db, `INSERT INTO gateway_projects (id,name,background,policy_version,limits,policy)
		VALUES ($1,$1,'original background',$2,$3,$3)`, scope.ProjectID, policyVersion, rawPolicy)
	releaseExec(t, db, `INSERT INTO gateway_policy_versions (project_id,version,limits,policy)
		VALUES ($1,$2,$3,$3)`, scope.ProjectID, policyVersion, rawPolicy)
	releaseExec(t, db, `INSERT INTO gateway_workspaces (project_id,id,name,enabled) VALUES ($1,$2,$2,true)`, scope.ProjectID, scope.WorkspaceID)
	releaseExec(t, db, `INSERT INTO gateway_company_agents
		(id,name,enabled,capability,model_id,model_route,model_requests,tools,harness,skills,pricing_kind,price_amount_minor,price_currency)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, original.values()[:13]...)
	releaseExec(t, db, `INSERT INTO gateway_workspace_agents
		(project_id,workspace_id,agent_id,allow_project_customization,domain_instructions,skills)
		VALUES ($1,$2,$3,true,'fixture-domain-instructions',ARRAY['notes.format'])`, scope.ProjectID, scope.WorkspaceID, agentID)
	const oldID = "legacy-charged-task"
	oldSnapshot := flow.Tasks[0].Snapshot
	oldSnapshot.AgentRevision, oldSnapshot.AssignmentRevision, oldSnapshot.PolicyVersion = 0, 0, 0
	oldJSON, _ := json.Marshal(oldSnapshot)
	releaseExec(t, db, `INSERT INTO gateway_tasks
		(id,project_id,workspace_id,user_id,capability,tools,model_id,model_requests,input,background,policy_version,status,
		idempotency_key,request_hash,created_at,updated_at,agent_id,agent_snapshot)
		VALUES ($1,$2,$3,'alice','work',$4,$5,2,'{}','original background',$6,'succeeded',$1,'old',now(),now(),$7,$8)`,
		oldID, scope.ProjectID, scope.WorkspaceID, pq.Array(original.Tools), original.ModelID, policyVersion, agentID, oldJSON)
	releaseExec(t, db, `INSERT INTO gateway_task_charges VALUES ($1,125,'TWD',now())`, oldID)
	var oldSnapshotText string
	if err := db.QueryRow("SELECT agent_snapshot::text FROM gateway_tasks WHERE id=$1", oldID).Scan(&oldSnapshotText); err != nil {
		t.Fatal(err)
	}
	platform := []Grant{{Role: RolePlatformAdmin}}
	admin := releaseTestAdmin(map[string][]Grant{
		author: platform, reviewer: platform, editor: platform, auditor: {{Role: RoleAuditor, Scope: scope}},
	})
	f = f.withReleaseAdmin(admin)
	other := f.withReleaseAdmin(admin)
	b := companyAgentCatalogPath + "/" + agentID
	project := "/admin/projects/" + scope.ProjectID
	assignmentPath := project + "/workspaces/" + scope.WorkspaceID + "/agents/" + agentID
	if got := unpack[CompanyAgent](t, f.want(200, "GET", b, testAdmin, "", nil)); got.Revision != 1 || got.Pricing != original.Pricing {
		t.Fatalf("010 catalog backfill: %+v", got)
	}
	if got := unpack[WorkspaceAgentAssignment](t, f.want(200, "GET", assignmentPath, testAdmin, "", nil)); got.Revision != 1 ||
		got.Customization.DomainInstructions != "fixture-domain-instructions" || !slices.Equal(got.Customization.Skills, []string{"notes.format"}) {
		t.Fatalf("010 assignment backfill: %+v", got)
	}
	releaseExec(t, db, `INSERT INTO gateway_tasks
		(id,project_id,workspace_id,user_id,capability,tools,model_id,model_requests,input,background,policy_version,status,
		idempotency_key,request_hash,created_at,updated_at,agent_id,agent_snapshot)
		SELECT 'rolling-writer-task',project_id,workspace_id,user_id,capability,tools,model_id,model_requests,input,background,
			policy_version,status,'rolling-writer-task',request_hash,created_at,updated_at,agent_id,agent_snapshot
		FROM gateway_tasks WHERE id=$1`, oldID)
	var rolling []byte
	if err := db.QueryRow("SELECT agent_snapshot FROM gateway_tasks WHERE id='rolling-writer-task'").Scan(&rolling); err != nil {
		t.Fatal(err)
	}
	if got := unpack[CompanyAgentSnapshot](t, wireResponse{body: rolling}); got.AgentRevision != 1 ||
		got.AssignmentRevision != 1 || got.PolicyVersion != policyVersion || got.Pricing != oldSnapshot.Pricing {
		t.Fatalf("rolling writer got wrong versioned snapshot: %+v", got)
	}
	f.releaseWant(200, "PUT", project+"/release-governance", author, map[string]bool{"enabled": true})
	checkFault(t, f.want(409, "PATCH", b, testAdmin, "", map[string]bool{"enabled": false}), "invalid_state")
	f.want(200, "PUT", project+"/models/"+original.ModelID, testAdmin, "", map[string]any{
		"name": "Fixture", "model": "fixture", "enabled": true, "credential": "fixture-key",
		"endpoint": "https://example.invalid/chat/completions",
	})
	directPath := project + "/models/" + flow.Revisions[1].Settings.ModelID
	directModel := map[string]any{"name": "Fixture direct", "enabled": true, "routes": []string{routeNodeDirect}}
	f.want(200, "PUT", directPath, testAdmin, "", directModel)
	node := func(id, route, model string) string {
		t.Helper()
		out := unpack[struct {
			Token string `json:"token"`
		}](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
			"id": id, "name": id, "kind": "worker", "mode": "managed", "model_route": route,
			"pool_id": "shared", "capacity": 2, "project_ids": []string{scope.ProjectID},
		}))
		registration := map[string]any{"capabilities": []string{"work"}, "kind": "worker", "model_route": route}
		if route == routeGateway {
			registration["ready_model_ids"] = []string{model}
		} else {
			registration["ready_models"] = map[string][]string{scope.ProjectID: {model}}
		}
		f.want(200, "POST", "/nodes/"+id+"/register", out.Token, "", registration)
		return out.Token
	}
	const gatewayWorker, directWorker = "notes-gateway-worker", "notes-direct-worker"
	gatewayKey := node(gatewayWorker, routeGateway, original.ModelID)
	directKey := node(directWorker, routeNodeDirect, flow.Revisions[1].Settings.ModelID)
	input := submitTask{WorkspaceID: scope.WorkspaceID, AgentID: agentID, Input: json.RawMessage(`{"text":"fixture"}`), IdempotencyKey: "submit-a"}
	taskA := f.submit("", input)
	workA := f.claim(200, gatewayWorker, gatewayKey, "claim-a")
	if workA.TaskID != taskA || workA.Harness != original.Harness || workA.DomainInstructions != "fixture-domain-instructions" {
		t.Fatalf("migrated configuration did not resolve: %+v", workA)
	}

	revB := flow.Revisions[1]
	candidate := original.companyAgentConfig
	candidate.ModelRoute, candidate.ModelID = revB.Settings.ModelRoute, revB.Settings.ModelID
	candidate.Pricing, candidate.Tools, candidate.Harness = revB.Settings.Pricing, revB.Settings.Tools, "fixture-new-harness"
	checkFault(t, f.want(403, "POST", b+"/drafts", testAdmin, "", releaseBody(1, "anonymous_draft", candidate)), "forbidden")
	d := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", b+"/drafts", author, releaseBody(1, "initial_draft", candidate)))
	draftPath := b + "/drafts/" + d.DraftID
	start, results := make(chan struct{}), make(chan wireResponse, 2)
	for i, peer := range []fixture{f, other} {
		id := []string{author, editor}[i]
		go func() {
			<-start
			out, err := peer.exchange("PATCH", draftPath, "", "", map[string]any{
				"expected_draft_version": 1, "change_reason_code": revB.ChangeReasonCode,
			}, releaseTestActor(id))
			if err != nil {
				t.Error(err)
			}
			results <- out
		}()
	}
	close(start)
	checkCase := func(id string, got wireResponse) {
		t.Helper()
		for _, c := range cases.Failures {
			if c.ID == id {
				fault := unpack[map[string]apiError](t, got)["error"]
				want := c.Expect.Body["error"]
				if got.code != c.Expect.Status || fault.Code != want.Code || fault.Message != want.Message {
					t.Fatalf("%s got %d %s, want %d %+v", id, got.code, got.body, c.Expect.Status, want)
				}
				return
			}
		}
		t.Fatalf("missing E0 fixture case %s", id)
	}
	success, stale := <-results, <-results
	if stale.code == 200 {
		success, stale = stale, success
	}
	if success.code != 200 || unpack[ReleaseDraft](t, success).DraftVersion != 2 {
		t.Fatalf("expected one winning write at v2: %d %s", success.code, success.body)
	}
	checkCase("stale-draft-edit", stale)

	preflight := func(path string, version int64) ReleasePreflight {
		t.Helper()
		result := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", path+"/preflight", author, releaseExpected(version)))
		if result.Blocked || !result.ApprovalRequired || !slices.Equal(result.AffectedWorkspaces, []Scope{scope}) {
			t.Fatalf("unexpected preflight %+v", result)
		}
		return result
	}
	preview := preflight(draftPath, 2)
	for _, field := range []string{"model_id", "model_route", "tools", "pricing.amount_minor"} {
		if !slices.ContainsFunc(preview.Changes, func(c ReleaseChange) bool { return c.Field == field }) {
			t.Fatalf("missing %s diff: %+v", field, preview.Changes)
		}
	}
	checkCase("self-approval", f.releaseWant(403, "POST", draftPath+"/approve", author, releaseExpected(2)))
	checkFault(t, f.want(403, "POST", draftPath+"/approve", testAdmin, "", releaseExpected(2)), "forbidden")
	f.releaseWant(200, "POST", draftPath+"/approve", reviewer, releaseExpected(2))

	f.releaseWant(200, "PATCH", draftPath, author, map[string]any{"expected_draft_version": 2, "settings": candidate})
	checkCase("stale-draft-edit", f.releaseWant(409, "POST", draftPath+"/publish", author, releaseExpected(2)))
	preflight(draftPath, 3)
	checkCase("approval-for-previous-draft-version", f.releaseWant(409, "POST", draftPath+"/publish", author, releaseExpected(3)))
	f.releaseWant(200, "POST", draftPath+"/approve", reviewer, releaseExpected(3))
	f.want(200, "PUT", directPath, testAdmin, "", directModel)
	checkFault(t, f.releaseWant(409, "POST", draftPath+"/publish", author, releaseExpected(3)), "version_conflict")
	if next := preflight(draftPath, 3); next.DraftVersion != 4 || next.PreflightID == preview.PreflightID {
		t.Fatalf("dependency refresh retained the review version: %+v", next)
	}
	checkCase("stale-draft-edit", f.releaseWant(409, "POST", draftPath+"/approve", reviewer, releaseExpected(3)))
	checkCase("approval-for-previous-draft-version", f.releaseWant(409, "POST", draftPath+"/publish", author, releaseExpected(4)))
	f.releaseWant(200, "POST", draftPath+"/approve", reviewer, releaseExpected(4))
	staleDraft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", b+"/drafts", author, releaseBody(1, "competing", candidate)))
	stalePath := b + "/drafts/" + staleDraft.DraftID
	preflight(stalePath, 1)
	f.releaseWant(200, "POST", stalePath+"/approve", reviewer, releaseExpected(1))
	published := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", draftPath+"/publish", author, releaseExpected(4)))
	if published.Revision != 2 || published.PreviousRevision != 1 || published.Review == nil || published.Review.ActorID != reviewer {
		t.Fatalf("release B: %+v", published)
	}
	checkCase("stale-publish-base", f.releaseWant(409, "POST", stalePath+"/publish", author, releaseExpected(1)))
	if got := f.task("", taskA); got.Status != "running" {
		t.Fatalf("A changed after B: %+v", got)
	}
	inputB := input
	inputB.IdempotencyKey = "submit-b"
	taskB := f.submit("", inputB)
	workB := f.claim(200, directWorker, directKey, "claim-b")
	if workB.TaskID != taskB || workB.ModelRoute != routeNodeDirect || workB.Harness != candidate.Harness {
		t.Fatalf("wrong B work: %+v", workB)
	}
	f.finish(200, directWorker, directKey, workB, "succeeded", "ref:b")

	restore := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", b+"/revisions/1/restore", author, createReleaseRequest{
		BaseRevision: &published.Revision, ChangeReasonCode: flow.Revisions[2].ChangeReasonCode,
	}))
	restorePath := b + "/drafts/" + restore.DraftID
	if restore.RestoredFromRevision != 1 {
		t.Fatalf("restore draft source: %+v", restore)
	}
	preflight(restorePath, 1)
	f.releaseWant(200, "POST", restorePath+"/approve", reviewer, releaseExpected(1))
	restored := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", restorePath+"/publish", author, releaseExpected(1)))
	if restored.Revision != 3 || restored.PreviousRevision != 2 || restored.RestoredFromRevision != 1 {
		t.Fatalf("restore did not append a revision: %+v", restored)
	}
	inputC := input
	inputC.IdempotencyKey = "submit-c"
	taskC := f.submit("", inputC)
	workC := f.claim(200, gatewayWorker, gatewayKey, "claim-c")
	if workC.TaskID != taskC || workC.ModelRoute != routeGateway || workC.Harness != original.Harness || f.submit("", input) != taskA {
		t.Fatalf("wrong work after restoring: %+v", workC)
	}
	f.finish(200, gatewayWorker, gatewayKey, workC, "succeeded", "ref:c")
	f.finish(200, gatewayWorker, gatewayKey, workA, "succeeded", "ref:a")
	f.finish(200, gatewayWorker, gatewayKey, workA, "succeeded", "ref:a")
	for i, taskID := range []string{taskA, taskB, taskC} {
		var raw []byte
		var count int
		var minor int64
		var currency string
		if err := db.QueryRow(`SELECT t.agent_snapshot,(SELECT count(*) FROM gateway_task_charges WHERE task_id=t.id),
			c.amount_minor,c.currency FROM gateway_tasks t JOIN gateway_task_charges c ON c.task_id=t.id WHERE t.id=$1`,
			taskID).Scan(&raw, &count, &minor, &currency); err != nil {
			t.Fatal(err)
		}
		got := unpack[CompanyAgentSnapshot](t, wireResponse{body: raw})
		want := flow.Tasks[i]
		if got.AgentID != want.Snapshot.AgentID || got.AgentRevision != want.Snapshot.AgentRevision ||
			got.AssignmentRevision != want.Snapshot.AssignmentRevision || got.PolicyVersion != want.Snapshot.PolicyVersion ||
			got.ModelID != want.Snapshot.ModelID || got.ModelRoute != want.Snapshot.ModelRoute ||
			!slices.Equal(got.Tools, want.Snapshot.Tools) || got.Pricing != want.Snapshot.Pricing ||
			count != want.Charge.Count || minor != want.Charge.AmountMinor || currency != want.Charge.Currency {
			t.Fatalf("snapshot and charge for %s = %+v / %d %d %s", taskID, got, count, minor, currency)
		}
	}
	var after string
	var oldMinor, oldPolicy int64
	if err := db.QueryRow(`SELECT t.agent_snapshot::text,t.policy_version,c.amount_minor FROM gateway_tasks t
		JOIN gateway_task_charges c ON c.task_id=t.id WHERE t.id=$1`, oldID).Scan(&after, &oldPolicy, &oldMinor); err != nil ||
		after != oldSnapshotText || oldPolicy != policyVersion || oldMinor != 125 {
		t.Fatalf("historic snapshot or charge changed: version=%d, amount=%d (%v)", oldPolicy, oldMinor, err)
	}
	f.releaseWant(404, "GET", b+"/revisions/2", auditor, nil)
	auditHistory := f.releaseWant(200, "GET", assignmentPath+"/agent-revisions/2", auditor, nil)
	seen := unpack[ReleaseRevision](t, auditHistory)
	if seen.Review == nil || seen.Review.ActorID != reviewer || seen.Review.At.IsZero() || seen.ChangeReasonCode != revB.ChangeReasonCode ||
		seen.Preflight == nil || len(seen.Preflight.Changes) == 0 || seen.Settings != nil ||
		strings.Contains(string(auditHistory.body), "fixture-new-harness") {
		t.Fatalf("auditor release projection: %s", auditHistory.body)
	}
	events := unpack[map[string][]AuditEvent](t, f.want(200, "GET", "/admin/audit?limit=200", testAdmin, "", nil))["events"]
	for _, action := range []string{"revision.approve", "revision.publish", "revision.rollback"} {
		if !slices.ContainsFunc(events, func(e AuditEvent) bool {
			return e.Action == action && e.Outcome == "ok" && e.DraftID != "" && e.DraftVersion > 0 &&
				e.ChangeReasonCode != "" && e.Actor != nil && e.Actor.Kind == "human"
		}) {
			t.Fatalf("missing transactional audit event %s", action)
		}
	}
}

func TestPostgresEA2WorkspaceReleaseAuthorization(t *testing.T) {
	const platform, reviewer, auditor = "release-root", "release-reviewer", "release-auditor"
	projectScope := Scope{"alpha", "qa"}
	f := newPostgresFixture(t)
	admin := releaseTestAdmin(map[string][]Grant{
		platform: {{Role: RolePlatformAdmin}},
		reviewer: {{Role: RoleProjectAdmin, Scope: projectScope}},
		auditor:  {{Role: RoleAuditor, Scope: projectScope}},
	})
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	origin := "http://" + server.Listener.Addr().String()
	provider := newEnterpriseOIDCProvider(t, origin+oidcCallbackPath)
	admin.OIDC = &OIDCConfig{
		Issuer: provider.issuer.String(), ClientID: testOIDCClient, ClientSecret: testOIDCSecret, RedirectURL: provider.callback,
		GroupGrants: map[string][]Grant{
			"notes-qa":   {{Role: RoleProjectAdmin, Scope: projectScope}},
			"notes-demo": {{Role: RolePlatformAdmin, Scope: Scope{"beta", "qa"}}},
		},
	}
	server.Config.Handler = openEnterprise(t, f.config, admin).Handler()
	server.Start()
	f.base = origin
	db := f.releaseDB()

	policy := basicPolicy("qa")
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	a := CompanyAgent{ID: testAgent, companyAgentConfig: companyAgentConfig{
		Name: "Fixture", Enabled: true, Capability: "work", ModelRoute: routeNone,
		Tools: []string{"records.read"}, Skills: []string{"review", "summarize"}, Pricing: AgentPricing{Kind: "free"},
	}}
	catalog := companyAgentCatalogPath + "/" + testAgent
	alpha := "/admin/projects/alpha/workspaces/qa/agents/" + testAgent
	beta := "/admin/projects/beta/workspaces/qa/agents/" + testAgent
	const governance = "/admin/projects/alpha/release-governance"
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a)
	for _, p := range []string{alpha, beta} {
		f.want(200, "PUT", p, testAdmin, "", map[string]bool{"allow_project_customization": true})
	}
	f.want(200, "PATCH", alpha, testAdmin, "", map[string]any{"skills": []string{"review"}})
	checkFault(t, f.want(403, "PUT", governance, testAdmin, "", map[string]bool{"enabled": true}), "forbidden")
	f.releaseWant(200, "PUT", governance, platform, map[string]bool{"enabled": true})
	checkFault(t, f.want(409, "PATCH", catalog, testAdmin, "", map[string]string{"name": "Bypass"}), "invalid_state")
	checkFault(t, f.want(409, "DELETE", catalog, testAdmin, "", nil), "invalid_state")
	checkFault(t, f.want(409, "PATCH", alpha, testAdmin, "", map[string]string{"domain_instructions": "Bypass"}), "invalid_state")
	checkFault(t, f.want(409, "PUT", alpha, testAdmin, "", map[string]bool{"allow_project_customization": false}), "invalid_state")
	checkFault(t, f.want(409, "DELETE", alpha, testAdmin, "", nil), "invalid_state")
	f.want(200, "PATCH", beta, testAdmin, "", map[string]string{"domain_instructions": "beta-only"})
	if _, err := db.Exec("UPDATE gateway_company_agents SET name='old instance bypass' WHERE id=$1", testAgent); err == nil {
		t.Fatal("a pre-E2 writer bypassed Project governance")
	}

	client := enterpriseBrowserClient(t)
	callback := beginTestOIDC(t, client, f.base)
	enterpriseRequest(t, client, "GET", callback, nil, 303)
	auth := func(code int, method, path string, body any) wireResponse {
		t.Helper()
		_, out := enterpriseRequest(t, client, method, f.base+"/v1"+path, body, code)
		return out
	}
	who := unpack[adminSessionView](t, auth(200, "GET", "/admin/session", nil))
	if who.Actor.Kind != "human" || who.Role != RolePlatformAdmin || len(who.Grants) != 2 {
		t.Fatalf("expected E1 multi-grant OIDC session: %+v", who)
	}
	auth(404, "GET", governance, nil)
	type historyPage struct {
		Revisions         []ReleaseRevision `json:"revisions"`
		GovernanceEnabled bool              `json:"governance_enabled"`
		Next              int64             `json:"next_before_revision"`
	}
	visible := unpack[historyPage](t, auth(200, "GET", alpha+"/revisions", nil))
	if !visible.GovernanceEnabled || len(visible.Revisions) != 2 || visible.Revisions[0].Revision != 2 {
		t.Fatalf("workspace-only pilot projection: %+v", visible)
	}
	undelegate := releaseAssignmentSettings{}
	checkFault(t, auth(403, "POST", alpha+"/drafts", releaseBody(2, "undelegate", undelegate)), "forbidden")
	auth(201, "POST", beta+"/drafts", releaseBody(2, "undelegate", undelegate))
	auth(404, "GET", catalog+"/drafts", nil)
	empty := unpack[historyPage](t, auth(200, "GET", alpha+"-missing/revisions", nil))
	if !empty.GovernanceEnabled || len(empty.Revisions) != 0 {
		t.Fatalf("governance and empty history mismatch: %+v", empty)
	}

	const sensitive = "fixture-sensitive-workspace-instructions"
	candidate := releaseAssignmentSettings{AllowProjectCustomization: true, Customization: AgentCustomization{DomainInstructions: sensitive}}
	d := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", alpha+"/drafts", platform, releaseBody(2, "expand_skills", candidate)))
	draftPath := alpha + "/drafts/" + d.DraftID
	checkFault(t, f.releaseWant(404, "GET", beta+"/drafts/"+d.DraftID, platform, nil), "not_found")
	checkFault(t, f.releaseWant(403, "GET", draftPath, auditor, nil), "forbidden")
	preview := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", draftPath+"/preflight", platform, releaseExpected(1)))
	if !preview.ApprovalRequired || preview.Blocked || len(preview.WorkspaceChecks) != 1 ||
		preview.WorkspaceChecks[0].After.ModelRoute != routeNone || preview.WorkspaceChecks[0].After.Pricing.Kind != "free" {
		t.Fatalf("assignment preview: %+v", preview)
	}
	f.releaseWant(200, "POST", draftPath+"/reject", reviewer, releaseExpected(1))
	fault := unpack[map[string]apiError](t, f.releaseWant(409, "POST", draftPath+"/publish", platform, releaseExpected(1)))["error"]
	if fault.Code != "invalid_state" || fault.Message != "Draft version was rejected" {
		t.Fatalf("rejection allowed publishing: %+v", fault)
	}
	f.releaseWant(200, "PATCH", draftPath, platform, map[string]any{"expected_draft_version": 1, "change_reason_code": "resubmit"})
	f.releaseWant(200, "POST", draftPath+"/preflight", platform, releaseExpected(2))
	review := unpack[ReleaseReview](t, auth(200, "POST", draftPath+"/approve", releaseExpected(2)))
	if review.ActorID != who.Actor.ID || review.ActorRole != RoleProjectAdmin || review.Scope != projectScope {
		t.Fatalf("review used unrelated platform grant: %+v", review)
	}
	f.want(204, "PUT", "/admin/actors/"+who.Actor.ID+"/grant-revocations", testAdmin, "", map[string]any{
		"role": RoleProjectAdmin, "scope": projectScope, "revoked": true,
	})
	auth(404, "GET", draftPath, nil)
	auth(200, "GET", beta+"/drafts", nil)
	checkFault(t, f.releaseWant(409, "POST", draftPath+"/publish", platform, releaseExpected(2)), "invalid_state")
	preview = unpack[ReleasePreflight](t, f.releaseWant(200, "POST", draftPath+"/preflight", platform, releaseExpected(2)))
	if preview.DraftVersion != 3 {
		t.Fatalf("revoked approval survived preview refresh: %+v", preview)
	}
	f.releaseWant(200, "POST", draftPath+"/approve", reviewer, releaseExpected(3))
	published := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", draftPath+"/publish", platform, releaseExpected(3)))
	if published.Revision != 3 || published.Review == nil || published.Review.ActorID != reviewer {
		t.Fatalf("wrong assignment publication: %+v", published)
	}
	visibleAuditor := f.releaseWant(200, "GET", alpha+"/revisions?limit=1", auditor, nil)
	page := unpack[historyPage](t, visibleAuditor)
	if len(page.Revisions) != 1 || page.Next != 3 || page.Revisions[0].Settings != nil ||
		strings.Contains(string(visibleAuditor.body), sensitive) || strings.Contains(string(visibleAuditor.body), "domain_instructions") {
		t.Fatalf("auditor observed private assignment settings: %s", visibleAuditor.body)
	}
	f.releaseWant(404, "GET", beta+"/revisions/2", auditor, nil)
	page = unpack[historyPage](t, f.releaseWant(200, "GET", alpha+"/revisions?before_revision=3&limit=2", auditor, nil))
	if len(page.Revisions) != 2 || page.Revisions[0].Revision != 2 || page.Revisions[1].Revision != 1 || page.Next != 0 {
		t.Fatalf("wrong scoped history page: %+v", page)
	}

	restore := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", alpha+"/revisions/2/restore", platform, createReleaseRequest{
		BaseRevision: &published.Revision, ChangeReasonCode: "restore_selection",
	}))
	restorePath := alpha + "/drafts/" + restore.DraftID
	f.releaseWant(200, "POST", restorePath+"/preflight", platform, releaseExpected(1))
	restored := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", restorePath+"/publish", platform, releaseExpected(1)))
	if restored.Revision != 4 || restored.RestoredFromRevision != 2 || restored.PreviousRevision != 3 {
		t.Fatalf("wrong assignment restore: %+v", restored)
	}
	key := f.key("alpha", RoleProject, "qa").Token
	const worker = "fixture-release-worker"
	workerKey := f.node(worker, "self_managed", "alpha")
	taskID := f.submit(key, taskInput("before-revoke"))
	work := f.claim(200, worker, workerKey, "claim-before-revoke")
	if work.TaskID != taskID || !slices.Equal(work.Skills, []string{"review"}) {
		t.Fatalf("assignment rollback did not reach submission: %+v", work)
	}
	tool := unpack[ToolGrant](t, f.want(200, "POST", "/nodes/"+worker+"/attempts/"+work.AttemptID+"/tool-grants", workerKey, "", map[string]any{
		"lease_version": work.LeaseVersion, "call_id": "before-revoke", "tool_id": "records.read", "arguments": "fixture",
	}))
	revocation := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", alpha+"/drafts", platform, releaseBody(4, "revoke_assignment", nil)))
	revokePath := alpha + "/drafts/" + revocation.DraftID
	f.releaseWant(200, "POST", revokePath+"/preflight", platform, releaseExpected(1))
	deleted := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", revokePath+"/publish", platform, releaseExpected(1)))
	if !deleted.Deleted || deleted.Revision != 5 {
		t.Fatalf("assignment removal was not versioned: %+v", deleted)
	}
	checkFault(t, f.want(403, "POST", "/tool-grants/"+tool.ID+"/consume", key, "alice", map[string]string{"arguments": "fixture"}), "policy_denied")
	beat := unpack[nodeHeartbeat](t, f.want(200, "POST", "/nodes/"+worker+"/heartbeat", workerKey, "", nil))
	if len(beat.Assignments) != 1 || !beat.Assignments[0].CancelRequested || beat.Assignments[0].ReasonCode != "policy_revoked" {
		t.Fatalf("live assignment revocation did not reach the lease: %+v", beat.Assignments)
	}
	f.finish(200, worker, workerKey, work, "cancelled", "")

	f.releaseWant(200, "PUT", "/admin/release-governance", platform, map[string]bool{"enabled": true})
	checkFault(t, f.want(409, "POST", companyAgentCatalogPath, testAdmin, "", CompanyAgent{
		ID: "new-agent", companyAgentConfig: a.companyAgentConfig,
	}), "invalid_state")
	checkFault(t, f.want(409, "DELETE", beta, testAdmin, "", nil), "invalid_state")
}
