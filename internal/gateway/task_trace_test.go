package gateway

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPostgresAdminTaskTrace(t *testing.T) {
	g, enqueue, advance := remoteFixture(t)
	enqueue("trace")
	for _, report := range []RemoteReport{
		{Delivery: "not_delivered"},
		{Delivery: "delivered", Status: "waiting_auth", RemoteTaskID: "private-upstream", RemoteContextID: "private-context"},
	} {
		advance(time.Minute)
		ok, err := g.dispatchRemote(t.Context(), remoteTestExchange(func(RemoteRequest) (RemoteReport, error) { return report, nil }))
		if err != nil || !ok {
			t.Fatalf("dispatch: %v, %v", ok, err)
		}
	}
	releaseExec(t, g.db, `INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits)
 VALUES ('w','`+fixtureOther+`','Other','','{}',1,'{}');
 UPDATE gateway_tasks SET cancel_requested_at=now(),input='private-input' WHERE id='trace';
 INSERT INTO gateway_artifacts(task_id,artifact_id,contract_digest,retention,expires_at)
 VALUES ('trace','private-artifact',repeat('a',64),'timed','2025-01-01T00:00:00Z')`)
	scope := Scope{WorkspaceID: "w", ProjectID: projectA}
	read := func(query, workspace, revoked string, want error) string {
		t.Helper()
		tx, err := g.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		req := httptest.NewRequest("GET", "/v1/admin/tasks/trace"+query, nil)
		req.SetPathValue("id", "trace")
		op := operation{ctx: t.Context(), tx: tx, request: req, gate: workbenchSettingsRead, now: g.clock(), gateway: g}
		op.actor.Assignments = []RoleAssignment{{Role: workbenchBusinessManager, Scope: Scope{WorkspaceID: workspace}}}
		if revoked != "" {
			op.actor.actionRevocations = []actionRevocation{{Action: revoked, Scope: scope}}
		}
		res, err := getAdminTask(&op)
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
		body, err := json.Marshal(res.body)
		if err != nil || strings.Contains(string(body), "private-") || strings.Contains(string(body), "user_id") || (want != nil && res.body != nil) {
			t.Fatalf("unexpected trace disclosure or encoding failure: %v", err)
		}
		return string(body)
	}
	read("?workspace_id=w&project_id="+fixtureOther, "w", "", errNotFound)
	read("", "foreign", "", errNotFound)
	read("", "w", workbenchSettingsRead, errNotFound)
	if body := read("", "w", workbenchCostRead, nil); !strings.Contains(body, `"remote_fees":null`) || strings.Contains(body, "amount_minor") {
		t.Fatal("cost revocation ignored")
	}
	body := read("?workspace_id=w&project_id="+scope.ProjectID, "w", "", nil)
	for _, field := range []string{
		`"target":{"type":"group","id":"group"}`, `"effective_agent_id":"r2"`,
		`"delivery":"not_delivered"`, `"usage_count":null`, `"status":"waiting_auth"`,
		`"reason_code":"cancel_pending"`, `"cancel_pending":true`, `"state":"expired"`,
		`"state":"released"`, `"state":"reserved"`,
	} {
		if !strings.Contains(body, field) {
			t.Errorf("missing %s in %s", field, body)
		}
	}
}
