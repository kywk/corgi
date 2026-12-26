package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/httpkit"
)

// unaudited lists the served operations that write no record of their own.
var unaudited = map[string]string{
	"probeUpstreamAgentCard": "only reads",
	"requestReleaseReview":   "recorded as review.submitted",
	"approveReleaseReview":   "recorded as review.approved",
	"rejectReleaseReview":    "recorded as review.rejected",
}

// servedWrites reads the contract, so a new write operation without a record
// fails TestEveryAdminWriteIsAudited.
func servedWrites(t *testing.T, g gateway) []string {
	t.Helper()
	raw, err := os.ReadFile("../../contracts/openapi-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal(raw, &contract); err != nil {
		t.Fatal(err)
	}
	served, writes := g.buildAdminOps(), []string{}
	for path, item := range contract.Paths {
		for method, raw := range item {
			var op struct{ OperationID string }
			if method == "get" || !strings.HasPrefix(path, "/v1/admin/") || json.Unmarshal(raw, &op) != nil {
				continue
			}
			if served[op.OperationID] != nil && unaudited[op.OperationID] == "" {
				writes = append(writes, op.OperationID)
			}
		}
	}
	slices.Sort(writes)
	return writes
}

func newAuditConsole(t *testing.T) (gateway, console) {
	t.Helper()
	g, _ := newConsoles(t, map[string]identity.Assignment{"root": {Scope: identity.Scope{WorkspaceID: "w"}, Role: "superadmin"}})
	var err error
	if g.keyRing, err = crypto.NewKeyRing(1, map[int][]byte{1: g.secrets}); err != nil {
		t.Fatal(err)
	}
	if g.billing, err = billing.New(g.pool, g.secrets); err != nil {
		t.Fatal(err)
	}
	if g.allowlist, err = httpkit.ParseUpstreamAllowlist("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	// Seeding through the stores leaves no record, because nobody asked for it.
	q := catalog.Scope{WorkspaceID: "w", ProjectID: accessProject}
	if err = g.catalog.CreateProject(t.Context(), catalog.Project{Scope: q, Slug: "project", Name: "Project", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err = g.catalog.CreateSubproject(t.Context(), q, childID, "case", "child", "Child"); err != nil {
		t.Fatal(err)
	}
	srv, ck, csrf := newAdminTestServer(t, g, "root")
	return g, console{t: t, srv: srv, origin: "http://" + srv.Listener.Addr().String(), ck: ck, csrf: csrf}
}

func TestEveryAdminWriteIsAudited(t *testing.T) {
	g, root := newAuditConsole(t)
	root.call("POST", "/v1/admin/monitoring/exports?workspaceId=w&projectId="+accessProject, `{"report":"tasks"}`, 200)
	secrets := append(writeAccess(root), writeCatalog(t, root)...)
	secrets = append(secrets, writeEvents(t, g, root)...)

	rows, err := g.pool.Query(t.Context(), `SELECT action,actor_kind,actor,subject,coalesce(details::text,'') FROM governance_audit_logs`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	recorded := map[string]int{}
	for rows.Next() {
		var action, kind, actor, subject, details string
		if err := rows.Scan(&action, &kind, &actor, &subject, &details); err != nil {
			t.Fatal(err)
		}
		recorded[action]++
		if kind != "human" || actor != "root" || subject == "" {
			t.Errorf("%s: %s %q changed %q", action, kind, actor, subject)
		}
		for _, secret := range secrets {
			if secret == "" || strings.Contains(details, secret) {
				t.Errorf("%s stored a secret", action)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	writes := servedWrites(t, g)
	if len(writes) < 30 {
		t.Fatalf("only %d write operations found", len(writes))
	}
	for _, op := range writes {
		if recorded[op] == 0 {
			t.Errorf("%s left no audit record", op)
		}
	}
	for _, op := range []string{"createProjectAgentResource", "publishProjectAgentResource", "archiveProjectAgentResource", "revokeProjectAgentResourceVersion"} {
		if recorded[op] != 1 {
			t.Errorf("a retried %s was recorded %d times", op, recorded[op])
		}
	}
	list := root.call("GET", "/v1/admin/audit?workspaceId=w&limit=100", "", 200)["events"].([]any)
	if last := list[0].(map[string]any); last["details"] == nil || last["actor"].(map[string]any)["kind"] != "human" {
		t.Fatalf("event = %+v", last)
	}
}

const auditProject = "/v1/admin/workspaces/w/projects/" + accessProject

// writeAccess covers workspaces, projects, access clients, keys and budgets.
func writeAccess(root console) []string {
	const all, w = "/v1/admin/workspaces", "/v1/admin/workspaces/w"
	root.call("POST", all, `{"id":"new","name":"New"}`, 201)
	const users = "/v1/admin/users"
	root.call("POST", users, `{"id":"bob","login":"bob"}`, 201)
	root.call("PATCH", users+"/bob", `{"login":"bobby"}`, 200)
	root.call("PUT", w+"/members/bob", `{"role":"member","projects":[{"projectId":"`+accessProject+`","role":"project admin"}]}`, 200)
	root.call("DELETE", w+"/members/bob", "", 204)
	root.call("PATCH", all+"/new", `{"name":"Newer"}`, 200)
	root.call("PUT", all+"/new/status", `{"status":"archived","reason":"done"}`, 200)
	made := root.call("POST", w+"/projects", `{"name":"Short lived"}`, 201)
	project := w + "/projects/" + made["id"].(string)
	root.call("PATCH", project, `{"name":"Renamed"}`, 200)
	root.call("PUT", project+"/status", `{"status":"archived","reason":"done"}`, 200)

	root.call("PUT", w+"/access-clients/ac_service", `{"name":"service","enabled":true,"revision":0,"grants":`+accessGrants+`}`, 200)
	issued := root.call("POST", w+"/api-keys", `{"accessClient":"ac_service","name":"key","owner":"bob","owningTeam":"team","environment":"non_prod","revision":0,"grants":`+accessGrants+`}`, 201)
	secrets := []string{issued["token"].(string)}
	line := w + "/api-keys/" + issued["key"].(map[string]any)["lineageId"].(string)
	revision := func(from map[string]any) string {
		if key, ok := from["key"].(map[string]any); ok {
			from = key // Responses that carry a token wrap the key.
		}
		return fmt.Sprint(from["revision"])
	}
	last := root.call("PATCH", line, `{"revision":`+revision(issued)+`,"name":"renamed"}`, 200)
	last = root.call("POST", line+"/claim", `{"revision":`+revision(last)+`,"owningTeam":"other"}`, 200)
	last = root.call("POST", line+"/suspend", `{"revision":`+revision(last)+`,"reason":"pause"}`, 200)
	last = root.call("POST", line+"/resume", `{"revision":`+revision(last)+`,"reason":"go"}`, 200)
	last = root.call("POST", line+"/rotate", `{"revision":`+revision(last)+`}`, 201)
	secrets = append(secrets, last["token"].(string))
	root.call("POST", line+"/revoke", `{"revision":`+revision(last)+`,"reason":"leaked"}`, 200)
	root.call("POST", w+"/access-clients/ac_service/revoke-all", `{"reason":"cleanup"}`, 204)

	root.call("PUT", w+"/task-budgets", `{"scope":"parent","subjectId":"`+accessProject+`","period":"month","currency":"USD","mode":"hard","limitMicros":"1000000","expectedVersion":0,"reason":"cap"}`, 200)
	root.call("PUT", auditProject+"/cost-budgets/USD", `{"expectedVersion":0,"period":"month","mode":"hard","warningMicros":"1000","limitMicros":"2000"}`, 200)
	return secrets
}

// writeCatalog covers upstream Agents, groups, resources and child projects.
func writeCatalog(t *testing.T, root console) []string {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"name":"D","version":"1","supportedInterfaces":[{"url":"http://` + r.Host + `/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0"}]}`))
	}))
	t.Cleanup(upstream.Close)
	agents, secrets := auditProject+"/upstream-agents", []string{"upstream-secret", "changed-secret"}
	direct := root.call("POST", agents, `{"alias":"direct","name":"D","connectionMode":"direct","role":"worker","cardUrl":"`+upstream.URL+`/card","authType":"bearer","credential":"upstream-secret"}`, 201)
	root.call("PUT", agents+"/"+direct["id"].(string), `{"credential":"changed-secret","expectedRevision":1}`, 200)
	node := root.call("POST", agents, `{"alias":"node","name":"N","connectionMode":"outbound","role":"worker"}`, 201)["id"].(string)
	issued := root.call("POST", agents+"/"+node+"/credentials", `{}`, 201)
	credential := func(from map[string]any) string {
		return agents + "/" + node + "/credentials/" + from["credential"].(map[string]any)["credentialId"].(string)
	}
	rotated := root.call("POST", credential(issued)+"/rotate", `{}`, 200)
	root.call("DELETE", credential(rotated), "", 204)
	secrets = append(secrets, issued["token"].(string), rotated["token"].(string))

	group := root.call("POST", auditProject+"/groups", `{"alias":"team","name":"Team","agentIds":["`+node+`"]}`, 201)["id"].(string)
	root.call("PUT", auditProject+"/groups/"+group, `{"expectedRevision":1,"draft":{"alias":"team","name":"Team 2","agentIds":["`+node+`"]}}`, 200)
	root.call("DELETE", agents+"/"+direct["id"].(string), "", 204)

	const settings = `"settings":{"slug":"demo","name":"Demo","description":"","contentFormat":"text/plain","textBody":"技能","requiredTools":[]},"changeReasonCode":"edit"`
	made := root.call("POST", auditProject+"/agent-resources", `{"kind":"skill","idempotencyKey":"create",`+settings+`}`, 201)
	resource := auditProject + "/agent-resources/" + made["resource"].(map[string]any)["resourceId"].(string)
	root.call("PUT", resource+"/draft", `{"baseRevision":0,"expectedDraftVersion":1,`+settings+`}`, 200)
	for range 2 { // The second request is a retry of the first.
		root.call("POST", auditProject+"/agent-resources", `{"kind":"skill","idempotencyKey":"create",`+settings+`}`, 201)
		root.call("POST", resource+"/publish", `{"expectedDraftVersion":2,"idempotencyKey":"publish"}`, 200)
	}
	for range 2 {
		root.call("POST", resource+"/versions/1/revoke", `{"changeReasonCode":"leak","idempotencyKey":"revoke"}`, 200)
	}
	for range 2 {
		root.call("POST", resource+"/archive", `{"changeReasonCode":"retire","idempotencyKey":"archive"}`, 200)
	}

	const child = "/v1/admin/workspaces/w/projects/" + childID
	root.call("PATCH", auditProject+"/subproject-policy", `{"revision":1,"limit":2,"accessClient":"ac_service","createSubproject":true}`, 200)
	grant := root.call("POST", child+"/subproject-access", `{"sourceWorkspaceId":"w","accessClient":"ac_service","revision":1,"independent":true,"denied":false,"rename":true,"archive":true,"reason":"grant"}`, 201)
	root.call("PATCH", child+"/subproject-access/"+grant["grantId"].(string), `{"revision":1,"independent":false,"denied":true,"rename":false,"archive":false,"reason":"stop"}`, 200)
	root.call("PATCH", child+"/subproject", `{"name":"New","revision":2}`, 200)
	root.call("POST", child+"/subproject/archive", `{"reason":"retire","revision":3}`, 200)
	return secrets
}

func writeEvents(t *testing.T, g gateway, root console) []string {
	const hook = "/v1/admin/event-subscriptions/hook"
	put := `{"url":"https://example.org/hook-path-secret","eventTypes":["publication.changed"],"workspaceId":"w","projectId":"` + accessProject + `","enabled":true}`
	created := root.call("PUT", hook, put, 200)
	for _, sql := range []string{
		`INSERT INTO events_event_outbox(workspace_id,project_id,event_id,event_type,payload,published_at) VALUES('w','` + accessProject + `','evt','publication.changed','{}',now())`,
		`INSERT INTO events_event_deliveries(workspace_id,project_id,event_id,subscription_id,delivery_id) VALUES('w','` + accessProject + `','evt','hook','d1')`,
	} {
		if _, err := g.pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	root.call("POST", "/v1/admin/event-deliveries/d1/redeliver", "", 202)
	rotated := root.call("POST", hook+"/rotate-secret", "", 200)
	secret, _ := created["secret"].(string)
	return []string{"hook-path-secret", secret, rotated["secret"].(string)}
}

// A change whose record cannot be stored must not happen.
func TestUnrecordedChangeRollsBack(t *testing.T) {
	g, root := newAuditConsole(t)
	const w = "/v1/admin/workspaces/w"
	id := root.call("POST", w+"/projects", `{"name":"Before"}`, 201)["id"].(string)
	if _, err := g.pool.Exec(t.Context(), `ALTER TABLE governance_audit_logs RENAME TO unavailable`); err != nil {
		t.Fatal(err)
	}
	root.call("PATCH", w+"/projects/"+id, `{"name":"After"}`, 500)
	root.call("POST", w+"/projects", `{"name":"Second"}`, 500)
	projects := root.call("GET", w+"/projects", "", 200)["projects"].([]any)
	names := []string{}
	for _, p := range projects {
		names = append(names, p.(map[string]any)["name"].(string))
	}
	if slices.Contains(names, "After") || slices.Contains(names, "Second") || !slices.Contains(names, "Before") {
		t.Fatalf("projects = %v", names)
	}
}
