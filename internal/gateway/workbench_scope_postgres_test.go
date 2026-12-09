package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strconv"
	"testing"
	"time"
)

type pw02TaskRead struct {
	KeyID  string `json:"key_id"`
	UserID string `json:"user_id"`
	TaskID string `json:"task_id"`
	Expect int    `json:"expect"`
}

type pw02ExpectedProject struct {
	KeyGrants     int64    `json:"key_grants"`
	Assignments   int64    `json:"assignments"`
	Targets       []string `json:"targets"`
	Tasks         int64    `json:"tasks"`
	Attempts      int64    `json:"attempts"`
	TaskFees      int64    `json:"task_fees"`
	ModelReceipts int64    `json:"model_receipts"`
	AuditEvents   int64    `json:"audit_events"`
	Money         map[string]struct {
		Held      *int64 `json:"held_micros"`
		Estimated *int64 `json:"estimated_cost_micros"`
		TaskFee   *int64 `json:"task_fee_minor"`
	} `json:"money"`
}

func TestPW02MappingCandidates(t *testing.T) {
	alpha := WorkbenchScopeMapping{LegacyScope: Scope{ProjectID: "pw01-alpha", WorkspaceID: "qa"},
		Scope: Scope{ProjectID: "alpha-qa", WorkspaceID: "team-alpha"}, Source: "synthetic/pw01-scope", ConfirmedBy: "fixture-owner"}
	beta := WorkbenchScopeMapping{LegacyScope: Scope{ProjectID: "pw01-beta", WorkspaceID: "qa"},
		Scope: Scope{ProjectID: "beta-qa", WorkspaceID: "team-beta"}, Source: alpha.Source, ConfirmedBy: alpha.ConfirmedBy}
	remap := alpha
	remap.Scope.ProjectID = "alpha-qa-remap"
	first, second := alpha, alpha
	first.LegacyScope.WorkspaceID, second.LegacyScope.WorkspaceID = "unclaimed", "unclaimed"
	first.Scope.ProjectID, second.Scope.ProjectID = "first-owner", "second-owner"
	collisionA, collisionB := alpha, beta
	collisionA.LegacyScope.WorkspaceID, collisionB.LegacyScope.WorkspaceID = "review", "extra"
	collisionA.Scope.ProjectID, collisionB.Scope.ProjectID = "same-project", "same-project"
	input := []WorkbenchScopeMapping{alpha, remap, first, second, collisionA, collisionB, beta, beta}
	ready, exceptions := selectWorkbenchMappings(input, map[Scope]WorkbenchScopeMapping{alpha.LegacyScope: alpha})
	want := []WorkbenchBackfillException{
		{Reason: "existing_mapping_conflict", LegacyScope: remap.LegacyScope, Candidate: &remap},
		{Reason: "ambiguous_source", LegacyScope: first.LegacyScope, Candidate: &first},
		{Reason: "ambiguous_source", LegacyScope: second.LegacyScope, Candidate: &second},
		{Reason: "target_project_collision", LegacyScope: collisionA.LegacyScope, Candidate: &collisionA},
		{Reason: "target_project_collision", LegacyScope: collisionB.LegacyScope, Candidate: &collisionB},
	}
	if !reflect.DeepEqual(ready, []WorkbenchScopeMapping{beta}) || !reflect.DeepEqual(exceptions, want) {
		t.Fatalf("unexpected candidate selection: %+v, %+v", ready, exceptions)
	}
}

func pw02SourceHistory(t *testing.T, db *sql.DB) []byte {
	t.Helper()
	var out []byte
	// Later additive migrations add NULL columns, so null members are stripped.
	// Migration 048 appends expiry audits, which are checked separately.
	err := db.QueryRow(`SELECT jsonb_strip_nulls(jsonb_build_array(
		(SELECT jsonb_agg(t ORDER BY id) FROM gateway_tasks t),
		(SELECT jsonb_agg(a ORDER BY id) FROM gateway_attempts a),
		(SELECT jsonb_agg(r ORDER BY project_id,workspace_id,agent_id,revision) FROM gateway_release_revisions r),
		(SELECT jsonb_agg(l ORDER BY attempt_id,request_id,route_attempt) FROM gateway_model_ledger l),
		(SELECT jsonb_agg(c ORDER BY task_id) FROM gateway_task_charges c),
		(SELECT jsonb_agg(a ORDER BY id) FROM gateway_audit a
			WHERE NOT (a.action='key.expiry_backfill' AND a.reason_code='expiry_backfilled'))))`).Scan(&out)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func pw02CheckExpiryBackfill(t *testing.T, db *sql.DB, data []byte) int64 {
	t.Helper()
	var frozen struct {
		Keys []ProjectKey `json:"legacy_keys"`
	}
	if err := json.Unmarshal(data, &frozen); err != nil {
		t.Fatal(err)
	}
	pending := map[string]string{}
	for _, key := range frozen.Keys {
		if key.RevokedAt == nil && key.ExpiresAt == nil {
			pending[key.ID] = key.ProjectID
		}
	}
	expected := int64(len(pending))
	rows, err := db.Query(`SELECT credential_id,project_id,workspace_id FROM gateway_audit
		WHERE reason_code='expiry_backfilled'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var keyID, projectID, workspaceID string
		if err := rows.Scan(&keyID, &projectID, &workspaceID); err != nil {
			t.Fatal(err)
		}
		if expectedProject, ok := pending[keyID]; !ok || projectID != expectedProject || workspaceID != "" {
			t.Fatalf("unexpected or duplicate expiry audit for Key %s", keyID)
		}
		delete(pending, keyID)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("missing expiry audits for %d Keys", len(pending))
	}
	return expected
}

func pw02CheckReconciliation(t *testing.T, report WorkbenchBackfillReport, expected map[string]pw02ExpectedProject, expiryAudits int64) {
	t.Helper()
	seen := 0
	var retainedAudit, retainedTasks int64
	for _, row := range report.Scopes {
		for kind, n := range row.Before.Counts {
			if row.Projected.Counts[kind]+row.Retained.Counts[kind] != n {
				t.Fatalf("count does not reconcile for %+v, %s", row.LegacyScope, kind)
			}
		}
		retainedAudit += row.Retained.Counts["audit_events"]
		retainedTasks += row.Retained.Counts["tasks"]
		if row.Mapping == nil {
			continue
		}
		seen++
		want, ok := expected[row.Mapping.Scope.ProjectID]
		got := row.Projected.Counts
		if !ok || got["key_grants"] != want.KeyGrants || got["assignments"] != want.Assignments || got["tasks"] != want.Tasks ||
			got["attempts"] != want.Attempts || got["task_fees"] != want.TaskFees || got["model_receipts"] != want.ModelReceipts ||
			got["audit_events"] != want.AuditEvents || !reflect.DeepEqual(row.Projected.DiscoverableAgents, want.Targets) {
			t.Fatalf("unexpected inventory for %+v: %+v", row.Mapping.Scope, row.Projected)
		}
		if len(row.Projected.Balances) != len(want.Money) || !reflect.DeepEqual(row.Projected.Balances, row.Before.Balances) {
			t.Fatalf("unexpected balance groups for %+v: %+v", row.Mapping.Scope, row.Projected.Balances)
		}
		for _, b := range row.Projected.Balances {
			currency := "unknown"
			if b.Currency != nil {
				currency = *b.Currency
				if b.PeriodStart == nil || b.PeriodEnd == nil || b.PeriodStart.Format(time.DateOnly) != "2026-12-01" ||
					b.PeriodEnd.Format(time.DateOnly) != "2027-01-01" {
					t.Fatalf("original accounting period missing: %+v", b)
				}
			}
			money, ok := want.Money[currency]
			if !ok || !pw02MoneyEquals(b.HeldMicros, money.Held) || !pw02MoneyEquals(b.EstimatedCostMicros, money.Estimated) ||
				!pw02MoneyEquals(b.TaskFeeMinor, money.TaskFee) {
				t.Fatalf("unexpected %s balance: %+v", currency, b)
			}
			if currency == "TWD" && (b.PendingModelReceipts != 2 || b.ReservedHeldMicros == nil || *b.ReservedHeldMicros != "8000" ||
				b.PendingHeldMicros == nil || *b.PendingHeldMicros != "42000") {
				t.Fatalf("unexpected hold breakdown: %+v", b)
			}
		}
	}
	if seen != len(expected) || retainedTasks != 1 || retainedAudit != 2+expiryAudits {
		t.Fatalf("projected scopes %d, legacy-only tasks %d, legacy-only events %d", seen, retainedTasks, retainedAudit)
	}
}

func pw02MoneyEquals(got *string, want *int64) bool {
	if want == nil {
		return got == nil
	}
	return got != nil && *got == strconv.FormatInt(*want, 10)
}

func pw02CheckConflicts(t *testing.T, db *sql.DB, asOf time.Time, original WorkbenchScopeMapping) {
	t.Helper()
	ea3Exec(t, db, `INSERT INTO gateway_workspaces (project_id,id,name,enabled) VALUES
		('pw01-alpha','extra','Extra',true), ('pw01-beta','extra','Extra',true)`)
	ea3Exec(t, db, `INSERT INTO gateway_audit (at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version)
		VALUES (now(),'fixture.orphan','ok','pw01-beta','missing','','','','','',0)`)
	candidate := func(project, workspace, target string) WorkbenchScopeMapping {
		return WorkbenchScopeMapping{LegacyScope: Scope{ProjectID: project, WorkspaceID: workspace},
			Scope: Scope{ProjectID: target, WorkspaceID: "fixture-team"}, Source: "synthetic/exception", ConfirmedBy: "fixture-owner"}
	}
	ctx := context.Background()
	report, err := BackfillWorkbenchScopes(ctx, db, []WorkbenchScopeMapping{
		candidate("pw01-alpha", "qa", "change-owner"),
		candidate("pw01-alpha", "unclaimed", "first-owner"), candidate("pw01-alpha", "unclaimed", "second-owner"),
		candidate("pw01-alpha", "extra", "colliding-project"), candidate("pw01-beta", "extra", "colliding-project"),
		candidate("pw01-beta", "missing", "missing-project"),
	}, asOf)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, exception := range report.Exceptions {
		counts[exception.Reason]++
	}
	if counts["existing_mapping_conflict"] != 1 || counts["ambiguous_source"] != 2 || counts["target_project_collision"] != 2 ||
		counts["missing_legacy_workspace"] != 1 || counts["orphaned_scope"] != 1 || counts["key_retained_in_v1"] != 1 {
		t.Fatalf("exception counts: %+v", counts)
	}
	var activeProjects int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_workbench_projects`).Scan(&activeProjects); err != nil || activeProjects != 3 {
		t.Fatalf("ambiguous or colliding candidate created a project: %d, %v", activeProjects, err)
	}
	g := &Gateway{db: db}
	if got, err := g.WorkbenchScopeForLegacy(ctx, original.LegacyScope); err != nil || got != original {
		t.Fatalf("confirmed mapping changed: %+v, %v", got, err)
	}
}
