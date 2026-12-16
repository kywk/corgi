package integration

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/gateway"
	corgi "github.com/whippet/corgi/sdks/go"
)

type spControlCase struct {
	Body, Response object
	Headers        map[string]string
	HTTP           int
}

type spCreateTransport struct {
	http.RoundTripper
	key string
}

func (tr spCreateTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.Header.Set("Idempotency-Key", tr.key)
	return tr.RoundTripper.RoundTrip(req)
}

func (v spControlCase) post(t *testing.T, a api, path string, status int, code string) object {
	t.Helper()
	if key := v.Headers["Idempotency-Key"]; key != "" {
		client := *a.client
		client.Transport = spCreateTransport{client.Transport, key}
		a.client = &client
	}
	if code != "" {
		wantError(t, a, status, code, "POST", path, v.Body)
		return nil
	}
	return readJSON[object](t, a.want(t, status, "POST", path, v.Body))
}

// Use the same role resolver as the workbench, with scoped human identities.
func spControlAdmins(t *testing.T, cfg gateway.Config, hosts ...gateway.AgentResourcePolicyHostApproval) func(string) api {
	roles := map[string]gateway.RoleAssignment{
		"owner":   {Role: "workspace admin", Scope: gateway.Scope{WorkspaceID: workspace}},
		"reader":  {Role: "business manager", Scope: gateway.Scope{WorkspaceID: workspace}},
		"manager": {Role: "workspace manager", Scope: gateway.Scope{WorkspaceID: workspace}},
		"outside": {Role: "workspace admin", Scope: gateway.Scope{WorkspaceID: otherWorkspace}},
	}
	app, err := gateway.OpenWithAdmin(gateway.WithEventLoopbackHTTP(t.Context()), cfg, gateway.AdminConfig{AgentResourcePolicyHostApprovals: hosts, Identity: func(r *http.Request) (gateway.AdminIdentity, error) {
		id := r.Header.Get("X-Integration-Actor")
		role, ok := roles[id]
		if !ok {
			return gateway.AdminIdentity{}, nil
		}
		role.ID = id
		return gateway.AdminIdentity{Actor: gateway.Actor{Kind: "human", ID: id}, Assignments: []gateway.RoleAssignment{role}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	s := httptest.NewTLSServer(app.Handler())
	t.Cleanup(s.Close)
	return func(id string) api { return api{base: s.URL, client: s.Client(), actor: id} }
}

type spAdminView struct {
	Revision, Limit, ActiveCount, PendingCount int
	Clients                                    []struct {
		AccessClient, Name  string
		CreateSubproject    *bool
		RateLimit, Revision int
	}
	Subprojects []object
}

func (v spAdminView) checkClient(t *testing.T, id string, enabled bool, rate, revision int) {
	t.Helper()
	for _, c := range v.Clients {
		if c.AccessClient != id {
			continue
		}
		if c.Name == "" || c.CreateSubproject == nil || *c.CreateSubproject != enabled || c.RateLimit != rate || c.Revision != revision {
			t.Fatalf("unexpected client policy %+v", c)
		}
		return
	}
	t.Fatalf("missing client %s", id)
}

func spCheckFields(t *testing.T, got, want object) {
	t.Helper()
	for k, v := range want {
		if actual, ok := got[k]; !ok || !reflect.DeepEqual(actual, v) {
			t.Fatalf("%s = %v, want %v", k, actual, v)
		}
	}
}

func TestSubprojectAC03AC05Control(t *testing.T) {
	raw, err := os.ReadFile("testdata/subproject/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var samples struct{ Wire map[string]spControlCase }
	if err = json.Unmarshal(raw, &samples); err != nil {
		t.Fatal(err)
	}
	wire := samples.Wire
	cfg := governanceTestConfig(t)
	cfg.HeartbeatInterval, cfg.LeaseTTL = time.Minute, 3*time.Minute
	setup := bootstrapHarness(t, cfg, workspace)
	setup.createWorkspace(t, otherWorkspace)
	parent := setup.createProject(t, workspace, "testing", "default", []string{modelID}, nil)
	second := setup.createProject(t, workspace, "second", "default", []string{modelID}, nil)
	setup.stop()
	h := openHarness(t, cfg, "", fixtureResourceHost(parent, "worker-a", "gateway"))
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const client = "ac_erp"
	const w = "/v1/admin/workspaces/" + workspace
	const p = "/v1/projects/testing/subprojects"
	byID := "/v1/projects/" + parent.id + "/subprojects"
	otherP := "/v1/projects/" + second.id + "/subprojects"
	adminPath := projectPath(workspace, parent.id)
	policy := adminPath + "/subproject-policy"
	rate := w + "/access-clients/" + client + "/subproject-policy"
	all := grants(parent.id, second.id)
	all[0]["actions"] = append(all[0]["actions"].([]string), "requestAgent")
	for _, id := range []string{client, "ac_audit"} {
		h.admin.want(t, 200, "PUT", w+"/access-clients/"+id, object{"revision": h.admin.revision(t, workspace), "name": id, "enabled": true, "grants": all})
	}
	issue := func(id, name string, gs []object) (api, string) {
		t.Helper()
		body := h.admin.keyBody(t, name, parent)
		body["accessClient"], body["grants"] = id, gs
		k := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(workspace), body))
		if k.Token == "" || k.Key.LineageID == "" {
			t.Fatal("missing credential")
		}
		return h.serviceKey(k.Token), k.Key.LineageID
	}
	full, lineage := issue(client, "primary", all)
	// Scoped requests audit the per-project consumer, not the unscoped lineage.
	var actorID string
	if err := db.QueryRowContext(t.Context(), `SELECT id FROM gateway_consumers
		WHERE workspace_id=$1 AND project_id=$2 AND lineage_id=$3 AND access_client_id=$4`,
		workspace, parent.id, lineage, client).Scan(&actorID); err != nil {
		t.Fatal(err)
	}
	other, _ := issue("ac_audit", "other", all)
	restricted := grants(parent.id)
	restricted[0]["actions"] = []string{"discover"}
	discover, _ := issue(client, "discovery", restricted)
	restricted[0]["actions"] = []string{"invoke"}
	invoke, _ := issue(client, "execution", restricted)

	h.externalProvider(t, workspace, gatewayProviderID, modelID)
	for _, id := range []string{"writer", "backup"} {
		h.createAgent(t, id, "gateway", gatewayProviderID, modelID, nil, nil)
		h.assignAgent(t, parent, id)
	}
	h.publishTargets(t, parent, object{"reviewer": object{"strategy": "ordered", "agent_ids": []string{"writer", "backup"}}}, "writer", "backup")
	registerGatewayFixtureNode(t, h, parent, "worker-a")
	parent.consumer = full
	h.assignDefault(t, parent, "writer")
	h.assignDefault(t, parent, "group:reviewer")

	as := spControlAdmins(t, cfg)
	owner, reader := as("owner"), as("reader")
	view := func() spAdminView {
		t.Helper()
		return readJSON[spAdminView](t, reader.want(t, 200, "GET", adminPath+"/subprojects", nil))
	}
	initial := view()
	if initial.Revision != 1 || initial.Limit != 100 || initial.ActiveCount != 0 || initial.PendingCount != 0 || initial.Subprojects == nil || len(initial.Subprojects) != 0 {
		t.Fatalf("initial policy %+v", initial)
	}
	initial.checkClient(t, client, false, 10, 1)
	initial.checkClient(t, "ac_audit", false, 10, 1)
	as("manager").want(t, 403, "GET", adminPath+"/subprojects", nil)
	as("outside").want(t, 404, "GET", adminPath+"/subprojects", nil)
	grant := object{"revision": 1, "accessClient": client, "createSubproject": true, "limit": 20}
	speed := object{"revision": 1, "rateLimit": 15}
	for path, body := range map[string]object{policy: grant, rate: speed} {
		reader.want(t, 403, "PATCH", path, body)
		h.admin.want(t, 403, "PATCH", path, body) // superadmin alone
		as("outside").want(t, 404, "PATCH", path, body)
	}
	for _, bad := range []object{{"revision": 1, "accessClient": client}, {"revision": 1, "createSubproject": true}, {"revision": 1, "limit": 0}, {"limit": 20}} {
		wantError(t, owner, 400, "invalid_request", "PATCH", policy, bad)
	}
	wantError(t, owner, 400, "invalid_request", "PATCH", rate, object{"revision": 1, "rateLimit": 0})
	hello := func(a api, enabled bool) {
		t.Helper()
		res := readJSON[struct{ Projects, Errors []object }](t, a.want(t, 200, "POST", "/v1/handshake", wire["parentHello"].Body))
		if len(res.Projects) != 1 || len(res.Errors) != 0 {
			t.Fatalf("parent handshake %+v", res)
		}
		row := res.Projects[0]
		spCheckFields(t, row, object{"id": parent.id, "parentProjectId": nil, "accessClient": client})
		spCheckFields(t, row["permissions"].(object), object{"createSubproject": enabled})
	}
	hello(full, false)
	create := wire["createWorkspace"]
	// Isolate the audit rows for each operation without fixing action names.
	auditMark := func() int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(t.Context(), "SELECT coalesce(max(id),0) FROM gateway_audit").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	checkAudit := func(mark int64, actor, outcome, reference string) {
		t.Helper()
		var found, leaked bool
		err := db.QueryRowContext(t.Context(), `SELECT
			coalesce(bool_or(workspace_id=$2 AND actor_id=$3 AND outcome=$4 AND action<>''
				AND (id::text=$5 OR event_id::text=$5 OR request_id=$5 OR project_id=$5 OR resource_id=$5)),false),
			coalesce(bool_or(strpos(row_to_json(a)::text,$6)>0),false)
			FROM gateway_audit a WHERE id>$1`, mark, workspace, actor, outcome, reference, full.token).Scan(&found, &leaked)
		if err != nil {
			t.Fatal(err)
		}
		if !found || leaked {
			t.Fatalf("audit for %s %s: linked=%t, credential exposed=%t", actor, outcome, found, leaked)
		}
	}
	mark := auditMark()
	create.post(t, full, p, 403, "forbidden")
	checkAudit(mark, actorID, "forbidden", parent.id)
	for _, a := range []api{owner, reader} {
		data := readJSON[object](t, a.want(t, 200, "GET", adminPath+"/subprojects", nil))
		last, ok := data["latestRejection"].(object)
		if a.actor == "owner" {
			if !ok || len(last) != 2 || last["code"] != "forbidden" || last["at"] == nil {
				t.Fatalf("missing rejection: %v", last)
			}
		} else if ok {
			t.Fatal("rejection visible to reader")
		}
	}
	patch := func(path string, body object) {
		t.Helper()
		mark := auditMark()
		out := readJSON[object](t, owner.want(t, 200, "PATCH", path, body))
		spCheckFields(t, out, object{"revision": float64(body["revision"].(int) + 1)})
		if out["auditId"] == nil || out["auditId"] == "" || out["auditId"] == float64(0) {
			t.Fatal("missing policy audit ID")
		}
		checkAudit(mark, "owner", "ok", fmt.Sprint(out["auditId"]))
		wantError(t, owner, 409, "revision_conflict", "PATCH", path, body)
	}
	patch(rate, speed)
	patch(policy, grant)
	hello(full, true)
	hello(discover, true)
	view().checkClient(t, client, true, 15, 2)
	create.post(t, invoke, p, 403, "forbidden")
	create.post(t, other, p, 403, "forbidden")
	create.post(t, full, otherP, 403, "forbidden")
	wantError(t, invoke, 403, "forbidden", "GET", p, nil)
	for _, name := range []string{"empty", "tooLong", "slash", "unicode", "newline", "injectWorkspaceId", "injectParentProjectId", "injectId", "injectBindings", "injectEnabled", "blankName", "missingExternalProjectId", "missingName", "missingKey"} {
		t.Run(name, func(t *testing.T) { wire[name].post(t, full, p, 400, "invalid_request") })
	}
	if got := view(); got.ActiveCount != 0 || len(got.Subprojects) != 0 {
		t.Fatal("rejected creation persisted")
	}
	mark = auditMark()
	first := create.post(t, full, p, 201, "")
	id := first["id"].(string)
	checkAudit(mark, actorID, "ok", id)
	if !strings.HasPrefix(id, "prj_") || id == parent.id {
		t.Fatalf("invalid child ID %s", id)
	}
	expected := maps.Clone(create.Response)
	expected["id"], expected["parentProjectId"] = id, parent.id
	spCheckFields(t, first, expected)
	spCheckFields(t, wire["replay"].post(t, full, p, 200, ""), expected)
	spCheckFields(t, wire["replay"].post(t, full, byID, 200, ""), expected)
	duplicate := create
	duplicate.Headers = map[string]string{"Idempotency-Key": "repeat-visible"}
	spCheckFields(t, duplicate.post(t, discover, p, 200, ""), expected)
	for _, code := range []string{"idempotency_conflict", "external_project_id_conflict"} {
		wire[code].post(t, full, p, 409, code)
	}
	wire["grandchild"].post(t, full, "/v1/projects/"+id+"/subprojects", 409, "invalid_state")
	detail := byID + "/" + id
	checkDetail := func(a api) {
		t.Helper()
		row := readJSON[object](t, a.want(t, 200, "GET", detail, nil))
		spCheckFields(t, row, expected)
		names := []string{}
		for _, raw := range row["agents"].([]any) {
			agent := raw.(object)
			names = append(names, agent["name"].(string))
			spCheckFields(t, agent, object{"enabled": false, "ready": false, "available": false, "reason": "agent_not_configured"})
			spCheckFields(t, agent["error"].(object), object{"code": "agent_not_configured", "retryable": false})
			for _, k := range []string{"bindingId", "bindingRevision"} {
				if _, ok := agent[k]; ok {
					t.Fatalf("pending requirement includes %s", k)
				}
			}
		}
		slices.Sort(names)
		if !slices.Equal(names, []string{"reviewer", "writer"}) {
			t.Fatalf("inherited requirements %v", names)
		}
	}
	checkDetail(full)
	checkDetail(discover)
	wantError(t, invoke, 403, "forbidden", "GET", detail, nil)
	missing := readJSON[object](t, full.want(t, 404, "GET", p+"/prj_019b4a2e-7c12-7000-8000-123456789ab9", nil))["error"].(object)
	spCheckFields(t, missing, wire["missing"].Response["error"].(object))
	hidden := func(a api, path string) {
		t.Helper()
		e := readJSON[object](t, a.want(t, 404, "GET", path, nil))["error"].(object)
		spCheckFields(t, e, object{"code": missing["code"], "message": missing["message"]})
	}
	hidden(other, detail)
	hidden(full, otherP+"/"+id)

	children := map[string]object{id: expected}
	for _, name := range []string{"createProject", "dot", "doubleDot", "caseDistinct", "maxLength"} {
		v := wire[name]
		row := v.post(t, discover, p, v.HTTP, "")
		childID := row["id"].(string)
		if children[childID] != nil {
			t.Fatalf("%s reused %s", name, childID)
		}
		want := maps.Clone(v.Response)
		want["id"], want["parentProjectId"] = childID, parent.id
		spCheckFields(t, row, want)
		children[childID] = want
	}
	current := view()
	if current.Limit != 20 || current.ActiveCount != len(children) || current.PendingCount != len(children) || len(current.Subprojects) != len(children) {
		t.Fatalf("wrong management counts %+v", current)
	}
	remaining := maps.Clone(children)
	for _, row := range current.Subprojects {
		child := row["id"].(string)
		if remaining[child] == nil {
			t.Fatalf("unexpected management row %s", child)
		}
		spCheckFields(t, row, remaining[child])
		delete(remaining, child)
		spCheckFields(t, row, object{"workspaceId": workspace, "accessClient": client})
		for _, k := range []string{"createdAt", "lastUsedAt"} {
			value, ok := row[k]
			if ok && k == "lastUsedAt" && value == nil {
				continue
			}
			if _, err := time.Parse(time.RFC3339, fmt.Sprint(value)); err != nil {
				t.Fatalf("%s: %v", k, err)
			}
		}
	}
	cursor := spControlPages(t, full, other, p, otherP, children)
	spControlDenied(t, db, full, id, wire["agent_not_configured"].Body)

	// Another Client with creation rights cannot adopt an existing external ID.
	patch(policy, object{"revision": view().Revision, "accessClient": "ac_audit", "createSubproject": true})
	create.post(t, other, p, 404, "project_inaccessible")
	hidden(other, detail)
	patch(policy, object{"revision": view().Revision, "accessClient": client, "createSubproject": false})
	hello(full, false)
	create.post(t, full, p, 403, "forbidden")
	checkDetail(full)
	checkDetail(discover)
	full.want(t, 200, "GET", cursor, nil)
	// Drop just this lineage's parent grant. The sibling Key retains access.
	h.admin.want(t, 200, "PATCH", workspaceKeys(workspace)+"/"+lineage, object{"revision": h.admin.revision(t, workspace), "grants": grants(second.id)})
	hidden(full, detail)
	hidden(full, cursor)
	create.post(t, full, p, 404, "project_inaccessible")
	checkDetail(discover)
	h.admin.want(t, 200, "PUT", w+"/access-clients/"+client, object{"revision": h.admin.revision(t, workspace), "name": client, "enabled": true, "grants": grants(second.id)})
	hidden(discover, detail)
	hidden(discover, p)
}

func spControlPages(t *testing.T, a, other api, p, otherP string, children map[string]object) string {
	t.Helper()
	type page struct {
		Subprojects []object
		NextCursor  json.RawMessage
	}
	get := func(c api, path string) page {
		t.Helper()
		got := readJSON[page](t, c.want(t, 200, "GET", path, nil))
		if got.Subprojects == nil || got.NextCursor == nil {
			t.Fatalf("missing list fields %s", path)
		}
		return got
	}
	empty := get(other, p)
	if len(empty.Subprojects) != 0 || string(empty.NextCursor) != "null" {
		t.Fatal("list leaked another client's children")
	}
	for id, row := range children {
		got := get(a, p+"?externalProjectId="+url.QueryEscape(row["externalProjectId"].(string)))
		if len(got.Subprojects) != 1 || got.Subprojects[0]["id"] != id || string(got.NextCursor) != "null" {
			t.Fatalf("exact filter %v: %+v", row["externalProjectId"], got)
		}
	}
	if got := get(a, p+"?status=AVAILABLE"); len(got.Subprojects) != 0 {
		t.Fatal("pending child reported available")
	}
	query := "?limit=2&status=PENDING_CONFIGURATION"
	next := query
	var resume string
	ids := slices.Sorted(maps.Keys(children))
	for i := 0; i < len(ids); i += 2 {
		got := get(a, p+next)
		if len(got.Subprojects) != 2 {
			t.Fatalf("page at %d: %+v", i, got)
		}
		for j, row := range got.Subprojects {
			spCheckFields(t, row, children[ids[i+j]])
		}
		if i+2 == len(ids) {
			if string(got.NextCursor) != "null" {
				t.Fatal("expected null last cursor")
			}
			break
		}
		var cursor string
		if err := json.Unmarshal(got.NextCursor, &cursor); err != nil || cursor == "" {
			t.Fatal("missing continuation")
		}
		next = query + "&cursor=" + url.QueryEscape(cursor)
		if i == 0 {
			resume = p + next
			wantError(t, other, 400, "invalid_request", "GET", resume, nil)
			wantError(t, a, 400, "invalid_request", "GET", otherP+next, nil)
			wantError(t, a, 400, "invalid_request", "GET", strings.Replace(resume, "PENDING_CONFIGURATION", "AVAILABLE", 1), nil)
			wantError(t, a, 400, "invalid_request", "GET", resume+"&externalProjectId=WS-001", nil)
		}
	}
	for _, q := range []string{"?limit=101", "?cursor=invalid", "?status=INVALID"} {
		wantError(t, a, 400, "invalid_request", "GET", p+q, nil)
	}
	return resume
}

func spControlDenied(t *testing.T, db *sql.DB, a api, id string, send object) {
	t.Helper()
	// Count the entire isolated DB to catch accidental fallback to the parent.
	type counts struct {
		Tasks, Reserved, Ledger, Charges, RemoteCosts  int64
		Attempts, Remote, Dispatches, DispatchAttempts int64
		Workflows, Linear, Registrations, Leases       int64
	}
	snapshot := func() counts {
		t.Helper()
		var c counts
		err := db.QueryRowContext(t.Context(), `SELECT
			(SELECT count(*) FROM gateway_tasks),
			(SELECT coalesce(sum(model_reserved),0) FROM gateway_projects),
			(SELECT count(*) FROM gateway_model_ledger),
			(SELECT count(*) FROM gateway_task_charges),
			(SELECT count(*) FROM gateway_remote_costs),
			(SELECT count(*) FROM gateway_attempts),
			(SELECT count(*) FROM gateway_remote_attempts),
			(SELECT count(*) FROM gateway_dispatches),
			(SELECT count(*) FROM gateway_dispatch_attempts),
			(SELECT count(*) FROM gateway_workflow_runs),
			(SELECT count(*) FROM gateway_linear_runs),
			(SELECT count(*) FROM gateway_registrations),
			(SELECT count(*) FROM gateway_resource_leases)`).Scan(
			&c.Tasks, &c.Reserved, &c.Ledger, &c.Charges, &c.RemoteCosts,
			&c.Attempts, &c.Remote, &c.Dispatches, &c.DispatchAttempts,
			&c.Workflows, &c.Linear, &c.Registrations, &c.Leases)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	before := snapshot()
	t.Run("SDK", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		conn, err := corgi.Connect(ctx, corgi.Options{Endpoint: a.base, APIKey: a.token, Projects: []string{id}, AllowInsecureHTTP: strings.HasPrefix(a.base, "http://"), HTTPClient: a.client})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		child := conn.Project(id)
		if err := child.WaitForHandshake(ctx); err != nil {
			t.Fatalf("child discover handshake: %v", err)
		}
		task, err := child.Agent("writer").SendMessage(ctx, corgi.SendMessageRequest{Message: corgi.Message{Role: "ROLE_USER", Parts: []corgi.Part{corgi.NewTextPart("denied")}}})
		var unavailable *corgi.SDKError
		if task != nil || !errors.As(err, &unavailable) || unavailable.Code != "agent_not_configured" || unavailable.Retryable {
			t.Fatalf("expected SDK refusal, got %T %v", err, err)
		}
		if after := snapshot(); after != before {
			t.Fatalf("SDK side effects: before %+v, after %+v", before, after)
		}
	})
	base := "/v1/projects/" + id
	hello := object{"protocolVersion": "1.0", "capabilities": object{"required": []string{"agent_bindings"}, "optional": []string{}}, "projects": []object{{"ref": id, "manifestVersion": "1.0", "source": "discover"}}}
	out := readJSON[struct{ Projects, Errors []object }](t, a.want(t, 200, "POST", "/v1/handshake", hello))
	if len(out.Projects) != 1 || len(out.Errors) != 0 {
		t.Fatalf("child handshake %+v", out)
	}
	spCheckFields(t, out.Projects[0], object{"index": float64(0), "id": id, "available": false, "accessClient": spSource})
	if after := snapshot(); after != before {
		t.Fatalf("child handshake changed DB: before %+v, after %+v", before, after)
	}
	digest := func(v object) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("sha256:%x", sha256.Sum256(b))
	}
	agent := object{"name": "writer", "required": true}
	reg := object{"manifestVersion": "1.0", "project": id, "agents": []object{agent}, "resources": []object{}}
	reg["manifestHash"] = digest(reg)
	agent["requirementHash"] = digest(agent)
	workflow := object{"workflow_id": "handoff", "workflow_version": 1, "parent_agent_id": "writer", "summary_agent_id": "reviewer", "draft_agent_id": "backup", "approver_id": "owner", "approval_deadline": time.Now().UTC().Add(time.Hour), "model_request_limit": 1, "idempotency_key": "child-flow"}
	linear := object{"definition_id": "handoff", "version": 1, "input": object{"doc": "demo"}, "idempotency_key": "child-linear"}
	for _, test := range []struct {
		path string
		body object
	}{
		{"/messages:send", send}, {"/messages:stream", send},
		{"/agents/writer/http/message:send", noteMessage("direct")},
		{"/agents/reviewer/http/message:send", noteMessage("group")},
		{"/workflow-runs", workflow}, {"/linear-runs", linear}, {"/registrations", reg},
		{"/resources/leases", object{"node_id": "worker-a", "idempotency_key": "child-lease"}},
		{"/tool-grants/parent-grant/consume", object{"binding_sha256": strings.Repeat("a", 64), "arguments": object{}}},
	} {
		t.Run(test.path, func(t *testing.T) {
			// A pending child is visible, but has no executable binding.
			r, err := a.request(t.Context(), "POST", base+test.path, test.body)
			if err != nil {
				t.Fatal(err)
			}
			if after := snapshot(); after != before {
				t.Fatalf("side effects: before %+v, after %+v", before, after)
			}
			if strings.HasPrefix(test.path, "/messages:") {
				expect(t, "pending send", r.status, 409)
				out := readJSON[struct {
					Error struct {
						Code      string
						Retryable *bool
					}
				}](t, r)
				if out.Error.Code != "agent_not_configured" || out.Error.Retryable == nil || *out.Error.Retryable {
					t.Fatalf("unexpected pending error: %+v", out)
				}
				return
			}
			if strings.Contains(test.path, "/http/") {
				// The A2A adapter maps an unconfigured binding (ErrState) to invalid params.
				expect(t, "unconfigured A2A target", r.status, 400)
				return
			}
			expect(t, "closed child route", r.status, 404)
			expect(t, "closed child error", readJSON[struct{ Error struct{ Code string } }](t, r).Error.Code, "project_inaccessible")
		})
	}
}
