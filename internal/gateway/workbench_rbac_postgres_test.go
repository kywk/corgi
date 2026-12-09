package gateway

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPostgresPW03WorkbenchRBAC(t *testing.T) {
	f := newPostgresFixture(t)
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	t.Cleanup(server.Close)
	origin := "http://" + server.Listener.Addr().String()
	idp := newEnterpriseOIDCProvider(t, origin+oidcCallbackPath)
	admin := AdminConfig{OIDC: &OIDCConfig{
		Issuer: idp.issuer.String(), ClientID: testOIDCClient, ClientSecret: testOIDCSecret, RedirectURL: idp.callback,
	}, EvaluationScopes: []Scope{{"intake-project", "qa"}, {"records-project", "qa"}}}
	app := openEnterprise(t, f.config, admin)
	if !app.workbenchScopes {
		t.Skip("requires PW02 migration 028")
	}
	mux.Handle("/v1/", app)
	server.Start()
	f.base = origin
	rbac := loadWorkbenchRBACFixture(t)
	for _, id := range []string{"notes-project", "intake-project", "records-project"} {
		policy := basicPolicy("qa")
		if id == "notes-project" {
			policy = basicPolicy("qa", "unconfirmed")
		}
		f.project(id, policy, policy)
	}
	if _, err := app.db.Exec(`INSERT INTO gateway_workbench_workspaces (id) VALUES ('ws-notes'),('ws-records');
		INSERT INTO gateway_workbench_projects (id,workspace_id) VALUES
			('pr-notes','ws-notes'),('pr-intake','ws-notes'),('pr-records','ws-records');
		INSERT INTO gateway_workbench_scope_mappings (legacy_project_id,legacy_workspace_id,project_id,workspace_id,source,confirmed_by) VALUES
			('notes-project','qa','pr-notes','ws-notes','fixture','validation'),
			('intake-project','qa','pr-intake','ws-notes','fixture','validation'),
			('records-project','qa','pr-records','ws-records','fixture','validation');
		INSERT INTO gateway_audit (` + auditFields + `) VALUES
			(now(),'workbench.fixture','ok','notes-project','qa','','note-event','','','',0),
			(now(),'workbench.fixture','ok','intake-project','qa','','intake-event','','','',0),
			(now(),'workbench.fixture','ok','records-project','qa','','record-event','','','',0),
			(now(),'workbench.fixture','ok','notes-project','unconfirmed','','hidden-event','','','',0);`); err != nil {
		t.Fatal(err)
	}
	const assignments = "/admin/workbench/role-assignments/"
	for _, assignment := range rbac.Assignments {
		body := map[string]any{"role": assignment.Role, "scope": assignment.Scope, "reason": "RBAC fixture"}
		if assignment.ActorID != "" {
			body["subject"] = assignment.ActorID
		} else {
			body["group_id"] = assignment.GroupID
		}
		if len(assignment.Permissions) > 0 {
			body["permissions"] = assignment.Permissions
		}
		f.want(201, "PUT", assignments+assignment.ID, testAdmin, "", body)
	}
	login := func(subject string, groups []string) (*http.Client, adminSessionView) {
		t.Helper()
		idp.workbenchIdentity(subject, groups)
		client := enterpriseBrowserClient(t)
		enterpriseRequest(t, client, "GET", beginTestOIDC(t, client, origin), nil, 303)
		_, wire := enterpriseRequest(t, client, "GET", origin+"/v1/admin/session", nil, 200)
		return client, unpack[adminSessionView](t, wire)
	}
	clients := map[string]*http.Client{"": enterpriseBrowserClient(t)}
	sessions := map[string]adminSessionView{}
	for subject, groups := range rbac.GroupsByActor {
		clients[subject], sessions[subject] = login(subject, groups)
	}
	request := func(client *http.Client, status int, method, path string, body any) wireResponse {
		t.Helper()
		_, wire := enterpriseRequest(t, client, method, origin+"/v1/admin"+path, body, status)
		if code := map[int]string{400: "invalid_request", 401: "unauthenticated", 403: "forbidden", 404: "not_found"}[status]; code != "" {
			checkFault(t, wire, code)
		}
		return wire
	}
	verify := func(tc workbenchFixtureCase, expect workbenchFixtureDecision) {
		t.Helper()
		params := url.Values{"action": {tc.Action}}
		if tc.Scope.ProjectID != "" {
			params.Set("project_id", tc.Scope.ProjectID)
		}
		if tc.Scope.WorkspaceID != "" {
			params.Set("workspace_id", tc.Scope.WorkspaceID)
		}
		status := map[string]int{"allow": 200, "unauthenticated": 401, "forbidden": 403, "not_found": 404}[expect.Decision]
		wire := request(clients[tc.ActorID], status, "GET", "/workbench/effective-permissions?"+params.Encode(), nil)
		if status == 200 && !slices.Equal(unpack[workbenchDecision](t, wire).AssignmentIDs, expect.AssignmentIDs) {
			t.Fatalf("%s: expected assignment IDs %v; got %s", tc.ID, expect.AssignmentIDs, wire.body)
		}
	}
	for _, tc := range rbac.Cases {
		verify(tc, tc.Expect)
	}
	workspaceAdmin := sessions["pw01-admin"]
	if len(workspaceAdmin.Grants) != 0 || workspaceAdmin.Workbench == nil || len(workspaceAdmin.Workbench.Workspaces) != 1 ||
		workspaceAdmin.Workbench.Workspaces[0].ID != "ws-notes" ||
		!slices.Equal(workspaceAdmin.Workbench.Workspaces[0].ProjectIDs, []string{"pr-intake", "pr-notes"}) {
		t.Fatalf("unexpected session projection: %+v", workspaceAdmin.Workbench)
	}

	owner, manager := clients["pw01-owner"], clients["pw01-builder"]
	reader, reviewer := clients["pw01-audit-only"], clients["pw01-reviewer"]
	workspaceAdminClient, business, ai := clients["pw01-admin"], clients["pw01-finance"], clients["pw01-provider"]
	request(owner, 200, "GET", "/workbench/role-assignments", nil)
	request(reader, 403, "GET", "/workbench/role-assignments", nil)
	keys := map[string]any{"name": "fixture", "workspace_ids": []string{"qa"}}
	issued := unpack[issuedKey](t, request(workspaceAdminClient, 201, "POST", "/projects/notes-project/keys", keys))
	metadata := loadKeyGovernanceFixture(t).Backfill.NonProd
	updated := unpack[ProjectKey](t, request(workspaceAdminClient, 200, "PATCH", "/projects/notes-project/keys/"+issued.Key.ID, metadata))
	if !updated.MetadataComplete {
		t.Fatal("Workspace approver could not backfill non-production metadata")
	}
	globalSettings := unpack[GovernanceSettings](t, request(owner, 200, "GET", "/governance-settings", nil))
	request(owner, 200, "PUT", "/governance-settings", globalSettings)
	request(workspaceAdminClient, 403, "PUT", "/governance-settings", globalSettings)
	request(workspaceAdminClient, 404, "POST", "/projects/records-project/keys", keys)
	request(workspaceAdminClient, 404, "POST", "/projects/notes-project/keys", map[string]any{"name": "cross", "workspace_ids": []string{"qa", "unconfirmed"}})
	request(workspaceAdminClient, 403, "POST", "/projects/notes-project/keys", map[string]any{"name": "admin", "role": RoleProjectAdmin})
	keyActionPath := func(key ProjectKey) string { return "/projects/" + key.ProjectID + "/keys/" + key.ID }
	suspensionBody := map[string]string{"reason": "Workspace 管理驗收"}
	request(manager, 403, "POST", keyActionPath(issued.Key)+"/suspend", suspensionBody)
	request(reader, 403, "POST", keyActionPath(issued.Key)+"/resume", suspensionBody)
	suspended := unpack[ProjectKey](t, request(workspaceAdminClient, 200, "POST", keyActionPath(issued.Key)+"/suspend", suspensionBody))
	expectSuspensionView(t, suspended, "suspended", suspensionBody["reason"])
	resumed := unpack[ProjectKey](t, request(workspaceAdminClient, 200, "POST", keyActionPath(issued.Key)+"/resume", suspensionBody))
	expectSuspensionView(t, resumed, "active", "")
	legacy := f.key("notes-project", RoleProjectAdmin)
	checkFault(t, rotationRequest(f, 403, "POST", "/admin"+keyActionPath(issued.Key)+"/suspend", legacy.Token, suspensionBody), "forbidden")
	alert := keyCostAlert{Period: "month", WarningMicros: "1000"}
	alertPath := func(key ProjectKey) string {
		return "/projects/" + key.ProjectID + "/keys/" + key.ID + "/cost-alerts/TWD"
	}
	request(workspaceAdminClient, 200, "PUT", alertPath(issued.Key), alert)
	request(workspaceAdminClient, 204, "DELETE", alertPath(issued.Key), nil)
	request(business, 403, "PUT", alertPath(issued.Key), alert)
	request(reader, 403, "DELETE", alertPath(issued.Key), nil)
	for _, outside := range []ProjectKey{
		f.key("records-project", RoleProject, "qa").Key,
		f.key("notes-project", RoleProject, "unconfirmed").Key,
		f.key("notes-project", RoleProject, "qa", "unconfirmed").Key,
	} {
		request(workspaceAdminClient, 404, "POST", keyActionPath(outside)+"/suspend", suspensionBody)
		request(workspaceAdminClient, 404, "PUT", alertPath(outside), alert)
		request(workspaceAdminClient, 404, "DELETE", alertPath(outside), nil)
	}
	request(workspaceAdminClient, 200, "PATCH", "/projects/intake-project", map[string]string{"name": "Intake"})
	request(workspaceAdminClient, 404, "PATCH", "/projects/notes-project", map[string]string{"name": "Ambiguous"})
	request(business, 403, "PATCH", "/projects/intake-project", map[string]string{"name": "Denied"})
	request(manager, 403, "POST", "/projects/notes-project/keys", keys)
	request(manager, 403, "POST", "/projects/notes-project/models/assist/prices", map[string]any{})
	f.gatewayModel("intake-project", true)
	for _, client := range []*http.Client{ai, business} {
		models := request(client, 200, "GET", "/projects/intake-project/models", nil)
		if !bytes.Contains(models.body, []byte(`"credential_configured":true`)) || bytes.Contains(models.body, []byte("fixture-credential")) {
			t.Fatalf("incorrect credential projection: %s", models.body)
		}
		request(client, 403, "PUT", "/projects/intake-project/models/assist", map[string]any{"enabled": false})
	}
	request(business, 200, "GET", "/statistics?workbench_workspace_id=ws-notes", nil)
	request(business, 200, "GET", "/costs?workbench_project_id=pr-records", nil)
	request(business, 404, "GET", "/statistics?workbench_workspace_id=ws-notes&workbench_project_id=pr-records", nil)

	// The v1 pair has the same IDs as the canonical selection, but maps elsewhere.
	aliasPolicy := basicPolicy("ws-notes")
	f.project("pr-notes", aliasPolicy, aliasPolicy)
	ea3Exec(t, app.db, `INSERT INTO gateway_workbench_projects (id,workspace_id) VALUES ('pr-alias','ws-records');
		INSERT INTO gateway_workbench_scope_mappings (legacy_project_id,legacy_workspace_id,project_id,workspace_id,source,confirmed_by)
		VALUES ('pr-notes','ws-notes','pr-alias','ws-records','fixture','validation');
		INSERT INTO gateway_audit (`+auditFields+`) VALUES
		(now(),'workbench.fixture','ok','pr-notes','ws-notes','','alias-event','','','',0);`)
	at := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	for _, task := range []Task{
		{ID: "pwnotes", ProjectID: "notes-project", Status: "succeeded", CreatedAt: at},
		{ID: "pwintake", ProjectID: "intake-project", Status: "succeeded", CreatedAt: at},
		{ID: "pwalias", ProjectID: "pr-notes", WorkspaceID: "ws-notes", Status: "succeeded", CreatedAt: at},
		{ID: "pwunconfirmed", ProjectID: "notes-project", WorkspaceID: "unconfirmed", Status: "succeeded", CreatedAt: at},
	} {
		seedAdminTask(t, app.db, task, "", 0)
	}
	ea3Exec(t, app.db, `INSERT INTO gateway_task_charges (task_id,amount_minor,currency,charged_at)
		VALUES ('pwnotes',9,'TWD',$1),('pwintake',5,'TWD',$1),('pwalias',99,'TWD',$1),('pwunconfirmed',88,'TWD',$1)`, at)
	const notesScope = "?workbench_project_id=pr-notes"
	const aliasScope = "?project_id=pr-notes&workspace_id=ws-notes"
	taskPage := request(workspaceAdminClient, 200, "GET", "/tasks"+notesScope+"&view=statistics", nil)
	wantAdminTaskIDs(t, unpack[adminTaskPage](t, taskPage).Tasks, "pwnotes")
	request(workspaceAdminClient, 200, "GET", "/tasks/pwnotes/diagnostics"+notesScope, nil)
	request(workspaceAdminClient, 200, "GET", "/tasks/pwnotes/agent-configuration"+notesScope, nil)
	request(workspaceAdminClient, 404, "GET", "/tasks/pwalias/diagnostics"+notesScope, nil)
	request(workspaceAdminClient, 404, "GET", "/tasks"+aliasScope, nil)
	request(workspaceAdminClient, 400, "GET", "/tasks"+notesScope+"&project_id=notes-project", nil)
	request(workspaceAdminClient, 404, "GET", "/workflow-runs?workbench_project_id=pr-alias", nil)
	request(ai, 403, "GET", "/tasks"+notesScope, nil)
	legacyAdmin := f.key("pr-notes", RoleProjectAdmin).Token
	wantAdminTaskIDs(t, unpack[adminTaskPage](t, f.want(200, "GET", "/admin/tasks"+aliasScope, legacyAdmin, "", nil)).Tasks, "pwalias")
	f.want(403, "GET", "/admin/tasks"+notesScope, legacyAdmin, "", nil)
	window := statisticsWindowParams(statisticsWindow{From: at, Before: at.Add(time.Hour)}).Encode()
	stats := unpack[adminStatistics](t, request(workspaceAdminClient, 200, "GET", "/statistics?workbench_workspace_id=ws-notes&"+window, nil))
	if stats.WorkbenchScope == nil || stats.WorkbenchScope.WorkspaceID != "ws-notes" || stats.Current.Tasks.TaskCount != 2 ||
		stats.Current.Tasks.ActiveWorkspaces != 1 || len(stats.Budgets) != 0 {
		t.Fatalf("unexpected scoped statistics: %+v", stats)
	}
	costs := unpack[costPage](t, request(workspaceAdminClient, 200, "GET", "/costs"+notesScope+"&"+window, nil))
	if costs.WorkbenchScope == nil || costs.WorkbenchScope.WorkspaceID != "ws-notes" || len(costs.Entries) != 1 ||
		costs.Entries[0].TaskID != "pwnotes" || len(costs.Budgets) != 0 {
		t.Fatalf("unexpected scoped costs: %+v", costs)
	}
	f.node("notes-node", "managed", "notes-project")
	f.node("alias-node", "managed", "pr-notes")
	nodes := unpack[map[string][]operationsNode](t, request(workspaceAdminClient, 200, "GET", "/nodes/availability"+notesScope, nil))["nodes"]
	if len(nodes) != 1 || nodes[0].ID != "notes-node" {
		t.Fatalf("unexpected scoped node availability: %+v", nodes)
	}

	f.addAgent(testAgent, "work", "none", 0)
	for _, project := range []string{"intake-project", "records-project"} {
		f.want(200, "PUT", "/admin/projects/"+project+"/workspaces/qa/agents/"+testAgent,
			testAdmin, "", map[string]bool{"allow_project_customization": true})
	}
	intakeScope := Scope{ProjectID: "pr-intake", WorkspaceID: "ws-notes"}
	publication := strings.TrimPrefix(pw07PublicationPath(intakeScope), "/admin")
	harness := pw07Private("publication-harness")
	publicationSettings := workbenchPublicationSettings{
		DirectAgentIDs: []string{},
		Groups: map[string]workbenchGroup{"intake-group": {
			WorkbenchGroupRoute: WorkbenchGroupRoute{Strategy: "ordered", AgentIDs: []string{testAgent}},
			Disabled:            true,
			Resources:           workbenchResourceMounts{Harness: &harness},
		}},
		Agents: map[string]workbenchAgentPin{testAgent: {CompanyRevision: 1, AssignmentRevision: 1}},
	}
	draft := unpack[ReleaseDraft](t, request(manager, 201, "POST", publication+"/drafts", releaseBody(0, "pause_group", publicationSettings)))
	draftPath := publication + "/drafts/" + draft.DraftID
	request(manager, 200, "POST", draftPath+"/preflight", releaseExpected(1))
	request(manager, 403, "POST", draftPath+"/approve", releaseExpected(1))
	request(owner, 200, "POST", draftPath+"/approve", releaseExpected(1))
	request(manager, 200, "POST", draftPath+"/publish", releaseExpected(1))
	if visible := request(manager, 200, "GET", publication, nil); !bytes.Contains(visible.body, []byte(harness.Private.TextBody)) {
		t.Fatalf("publisher could not read the full version: %s", visible.body)
	}
	request(reader, 403, "GET", publication, nil)
	f.want(201, "PUT", assignments+"pw09-readers", testAdmin, "", map[string]any{
		"role": workbenchBusinessManager, "scope": workbenchScope{WorkspaceID: intakeScope.WorkspaceID},
		"group_id": "pw09-readers", "reason": "verify scoped publication reads",
	})
	f.want(201, "PUT", assignments+"pw09-managers", testAdmin, "", map[string]any{
		"role": workbenchWorkspaceManager, "scope": workbenchScope{WorkspaceID: "ws-records"},
		"group_id": "pw09-managers", "reason": "verify action scope isolation",
	})
	scopedReader, _ := login("pw09-reader", []string{"pw09-readers"})
	mixed, _ := login("pw09-mixed", []string{"pw09-readers", "pw09-managers"})
	for _, client := range []*http.Client{business, scopedReader, mixed} {
		for _, path := range []string{publication, publication + "/revisions", publication + "/revisions/1"} {
			body := request(client, 200, "GET", path, nil).body
			if !bytes.Contains(body, []byte(`"disabled":true`)) || !bytes.Contains(body, []byte(`"project_id":"pr-intake"`)) ||
				bytes.Contains(body, []byte(harness.Private.TextBody)) || bytes.Contains(body, []byte(draft.DraftID)) ||
				bytes.Contains(body, []byte(`"preflight":`)) || bytes.Contains(body, []byte(`"review":`)) {
				t.Fatalf("unexpected publication projection: %s", body)
			}
		}
	}
	recordsPublication := "/workbench/workspaces/ws-records/projects/pr-records/publication"
	request(scopedReader, 404, "GET", recordsPublication+"/revisions?workbench_workspace_id=ws-notes", nil)
	request(business, 404, "GET", "/workbench/workspaces/ws-notes/projects/pr-records/publication/revisions", nil)
	request(mixed, 200, "GET", recordsPublication+"/drafts", nil)
	request(mixed, 404, "GET", draftPath, nil)
	request(mixed, 404, "POST", draftPath+"/publish", releaseExpected(1))
	request(scopedReader, 403, "GET", publication+"/drafts", nil)
	request(scopedReader, 403, "POST", publication+"/drafts", releaseBody(1, "denied", publicationSettings))
	request(scopedReader, 403, "POST", publication+"/revisions/1/restore", map[string]any{"base_revision": 1, "change_reason_code": "denied"})
	request(scopedReader, 403, "POST", publication+"/effective-resources", nil)
	f.want(204, "POST", assignments+"pw09-readers/revoke", testAdmin, "", map[string]string{"reason": "verify revocation"})
	request(mixed, 404, "GET", publication+"/revisions/1", nil)

	agentPath := "/workspaces/qa/agents/" + testAgent
	settings := map[string]string{"domain_instructions": "Workbench scope"}
	request(manager, 200, "PATCH", "/projects/intake-project"+agentPath, settings)
	request(manager, 404, "PATCH", "/projects/records-project"+agentPath, settings)
	request(manager, 200, "GET", "/projects/records-project"+agentPath, nil)
	request(manager, 200, "GET", "/projects/intake-project"+agentPath+"/evaluation/suite", nil)
	request(manager, 404, "GET", "/projects/records-project"+agentPath+"/evaluation/suite", nil)
	request(manager, 400, "POST", "/projects/intake-project"+agentPath+"/drafts", map[string]any{})
	request(manager, 404, "POST", "/projects/records-project"+agentPath+"/drafts", map[string]any{})

	q := "/audit/events?workbench_workspace_id=ws-notes&action=workbench.fixture"
	assertEvents := func(wire wireResponse, want ...string) {
		t.Helper()
		events := unpack[auditEventPage](t, wire).Events
		var ids []string
		for _, event := range events {
			ids = append(ids, event.TaskID)
		}
		slices.Sort(ids)
		if !slices.Equal(ids, want) {
			t.Fatalf("events=%v want %v", ids, want)
		}
	}
	assertEvents(request(reviewer, 200, "GET", q, nil), "intake-event", "note-event")
	assertEvents(request(reviewer, 200, "GET", strings.Replace(q, "ws-notes", "ws-records", 1), nil), "alias-event", "record-event")
	export := map[string]any{"workbench_scope": workbenchScope{WorkspaceID: "ws-notes"},
		"query": eventFilters{Action: "workbench.fixture"}, "snapshot": true}
	request(reader, 403, "POST", "/audit/exports", export)
	checkpoint := unpack[auditCheckpoint](t, request(reviewer, 201, "POST", "/audit/exports", export))
	if !checkpoint.Snapshot || checkpoint.Scope != nil || checkpoint.WorkbenchScope == nil || checkpoint.WorkbenchScope.WorkspaceID != "ws-notes" {
		t.Fatalf("unexpected checkpoint scope %+v", checkpoint)
	}
	ea3Exec(t, app.db, `INSERT INTO gateway_audit (`+auditFields+`) VALUES
		($1,'workbench.fixture','ok','notes-project','qa','','late-fixture','','','',0)`, at)
	exportPath := "/audit/exports/" + checkpoint.ID
	page := request(reviewer, 200, "GET", exportPath, nil)
	delivery := unpack[auditDelivery](t, page)
	if len(delivery.Events) != 2 || delivery.DeliveryCursor == "" {
		t.Fatalf("unexpected export page: %s", page.body)
	}
	assertEvents(page, "intake-event", "note-event")
	ack := map[string]string{"cursor": delivery.DeliveryCursor}
	f.want(204, "POST", assignments+rbac.Revoke.AssignmentID+"/revoke", testAdmin, "", map[string]string{"reason": "remove export grant"})
	for _, retry := range rbac.Revoke.Retries {
		for _, tc := range rbac.Cases {
			if retry.CaseID == tc.ID {
				verify(tc, retry.Expect)
			}
		}
	}
	request(reviewer, 403, "POST", "/audit/exports", export)
	request(reviewer, 403, "GET", exportPath, nil)
	request(reviewer, 403, "POST", exportPath+"/ack", ack)
	assertEvents(request(reviewer, 200, "GET", q, nil), "intake-event", "late-fixture", "note-event")
	f.want(200, "PUT", assignments+rbac.Revoke.AssignmentID, testAdmin, "", map[string]any{
		"role": workbenchAudit, "actor_id": sessions["pw01-reviewer"].Actor.ID, "reason": "restore export grant",
		"scope": workbenchScope{WorkspaceID: "ws-notes"}, "permissions": []string{PermissionAuditExport},
	})
	if retried := request(reviewer, 200, "GET", exportPath, nil); !bytes.Equal(retried.body, page.body) {
		t.Fatal("restored exporter did not receive the same pending page")
	}
	firstAck := request(reviewer, 200, "POST", exportPath+"/ack", ack)
	if retried := request(reviewer, 200, "POST", exportPath+"/ack", ack); !bytes.Equal(retried.body, firstAck.body) {
		t.Fatal("repeated ACK changed the checkpoint")
	}
	if last := unpack[auditDelivery](t, request(reviewer, 200, "GET", exportPath, nil)); len(last.Events) != 0 || last.DeliveryCursor != "" {
		t.Fatalf("canonical snapshot included post-checkpoint events: %+v", last)
	}

	individual := "/admin/workbench/actors/" + sessions["pw01-reviewer"].Actor.ID + "/role-assignments/audit-records/revocation"
	f.want(204, "PUT", individual, testAdmin, "", map[string]any{"revoked": true, "reason": "remove one member"})
	otherScope := strings.Replace(q, "ws-notes", "ws-records", 1)
	request(reviewer, 404, "GET", otherScope, nil)
	assertEvents(request(reader, 200, "GET", otherScope, nil), "alias-event", "record-event")
	var reason, resource, workspace string
	if err := app.db.QueryRow(`SELECT reason,resource_id,workspace_id FROM gateway_audit WHERE action='auth.assignment.actor'
		AND target_actor_id=$1 AND outcome='ok'`, sessions["pw01-reviewer"].Actor.ID).Scan(&reason, &resource, &workspace); err != nil {
		t.Fatal(err)
	}
	if reason != "remove one member" || resource != "audit-records" || workspace != "ws-records" {
		t.Fatalf("incorrect assignment revocation audit: %q %q %q", reason, resource, workspace)
	}

	idp.workbenchIdentity("pw01-audit-only", nil)
	later := enterpriseBrowserClient(t)
	enterpriseRequest(t, later, "GET", beginTestOIDC(t, later, origin), nil, 403)
	request(reader, 403, "GET", "/session", nil)
	request(reader, 204, "DELETE", "/session", nil)
	request(reader, 401, "GET", "/session", nil)

	body := map[string]string{"reason": "verify last administrator protection"}
	checkFault(t, f.want(409, "POST", assignments+"platform/revoke", testAdmin, "", body), "last_superadmin")
	f.want(201, "PUT", assignments+"second-owner", testAdmin, "", map[string]any{
		"role": workbenchSuperadmin, "scope": workbenchScope{}, "subject": "second-owner", "reason": "second verified owner",
	})
	checkFault(t, f.want(409, "POST", assignments+"platform/revoke", testAdmin, "", body), "last_superadmin")
	login("second-owner", nil)
	secondApp := openEnterprise(t, f.config, admin)
	secondServer := httptest.NewServer(secondApp.Handler())
	t.Cleanup(secondServer.Close)
	other := f
	other.base = secondServer.URL
	type revocation struct {
		wire wireResponse
		err  error
	}
	results := make(chan revocation, 2)
	for _, candidate := range []struct {
		fixture fixture
		id      string
	}{{f, "platform"}, {other, "second-owner"}} {
		go func() {
			wire, err := candidate.fixture.exchange("POST", assignments+candidate.id+"/revoke", testAdmin, "", body)
			results <- revocation{wire, err}
		}()
	}
	var statuses []int
	for range 2 {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		statuses = append(statuses, result.wire.code)
		if result.wire.code == 409 {
			checkFault(t, result.wire, "last_superadmin")
		}
	}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{204, 409}) {
		t.Fatalf("concurrent revocations: %v", statuses)
	}
}
