package gateway

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
)

type workbenchFixtureDecision struct {
	Decision      string   `json:"decision"`
	AssignmentIDs []string `json:"assignment_ids"`
}

type workbenchFixtureCase struct {
	ID      string                   `json:"id"`
	ActorID string                   `json:"actor_id"`
	Action  string                   `json:"action"`
	Scope   workbenchScope           `json:"scope"`
	Expect  workbenchFixtureDecision `json:"expect"`
}

type workbenchRBACFixture struct {
	Workspaces map[string]struct {
		ProjectIDs []string `json:"project_ids"`
	} `json:"workspaces"`
	GroupsByActor map[string][]string    `json:"groups_by_actor"`
	RoleActions   map[string][]string    `json:"role_actions"`
	Assignments   []workbenchAssignment  `json:"assignments"`
	Cases         []workbenchFixtureCase `json:"cases"`
	Revoke        struct {
		AssignmentID string `json:"assignment_id"`
		Retries      []struct {
			CaseID string                   `json:"case_id"`
			Expect workbenchFixtureDecision `json:"expect"`
		} `json:"retries"`
	} `json:"revoke"`
}

func loadWorkbenchRBACFixture(t *testing.T) workbenchRBACFixture {
	t.Helper()
	data, err := os.ReadFile("../../contracts/fixtures/project-workbench/rbac/workbench.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture workbenchRBACFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func TestPW03WorkbenchRBACFixture(t *testing.T) {
	fixture := loadWorkbenchRBACFixture(t)
	if len(fixture.RoleActions) != len(workbenchRoleActions) {
		t.Fatalf("expected %d Workbench roles, got %d", len(fixture.RoleActions), len(workbenchRoleActions))
	}
	for role, actions := range fixture.RoleActions {
		// Compare the PW03 baseline and the governance role additions together.
		switch role {
		case workbenchSuperadmin:
			actions = append(actions, "governance.settings.write", "key.approve", "key.suspend", "key.review")
		case workbenchWorkspaceAdmin:
			actions = append(actions, "key.approve", "key.suspend", "key.review")
		}
		if !slices.Equal(actions, workbenchRoleActions[role]) {
			t.Fatalf("role %q actions = %v; want %v", role, workbenchRoleActions[role], actions)
		}
	}
	resolve := func(scope workbenchScope) (workbenchScope, error) {
		if scope == (workbenchScope{}) {
			return scope, nil
		}
		workspace, exists := fixture.Workspaces[scope.WorkspaceID]
		if !exists || scope.ProjectID != "" && !slices.Contains(workspace.ProjectIDs, scope.ProjectID) {
			return scope, errNotFound
		}
		return scope, nil
	}
	run := func(t *testing.T, tc workbenchFixtureCase, revoked string, expect workbenchFixtureDecision) {
		var decision workbenchDecision
		var err error
		if tc.ActorID == "" {
			op := operation{request: httptest.NewRequest("GET", "/v1/admin/workbench/effective-permissions", nil)}
			_, err = op.authenticate(adminSession)
		} else {
			var assignments []workbenchAssignment
			for _, a := range fixture.Assignments {
				if a.ID != revoked && (a.ActorID == tc.ActorID || slices.Contains(fixture.GroupsByActor[tc.ActorID], a.GroupID)) {
					assignments = append(assignments, a)
				}
			}
			decision, err = decideWorkbench(assignments, tc.Action, tc.Scope, false, resolve)
		}
		got := "allow"
		if err != nil {
			got = err.Error()
		}
		if got != expect.Decision || !slices.Equal(decision.AssignmentIDs, expect.AssignmentIDs) {
			t.Fatalf("decision=%q assignments=%v; want %+v", got, decision.AssignmentIDs, expect)
		}
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.ID, func(t *testing.T) { run(t, tc, "", tc.Expect) })
	}
	for _, retry := range fixture.Revoke.Retries {
		index := slices.IndexFunc(fixture.Cases, func(tc workbenchFixtureCase) bool { return tc.ID == retry.CaseID })
		if index < 0 {
			t.Fatalf("unknown retry case %q", retry.CaseID)
		}
		t.Run("revoked/"+retry.CaseID, func(t *testing.T) {
			run(t, fixture.Cases[index], fixture.Revoke.AssignmentID, retry.Expect)
		})
	}
}

func TestPW08OperationsScopeKeepsLegacyGrantsSeparate(t *testing.T) {
	op := operation{
		gate: adminCostRead,
		actor: principal{AdminIdentity: AdminIdentity{Grants: []Grant{
			{Role: RoleProjectAdmin, Scope: Scope{ProjectID: "shared-project", WorkspaceID: "shared-team"}},
		}}},
	}
	op.request = httptest.NewRequest("GET", "/v1/admin/statistics?project_id=shared-project&workspace_id=shared-team", nil)
	scope, err := op.operationsReadScope(op.request.URL.Query(), workbenchStatistics)
	if err != nil || scope != (Scope{ProjectID: "shared-project", WorkspaceID: "shared-team"}) {
		t.Fatalf("v1 scope: %+v, %v", scope, err)
	}
	for _, query := range []string{"workbench_project_id=shared-project", "workbench_workspace_id=shared-team"} {
		op.request = httptest.NewRequest("GET", "/v1/admin/statistics?"+query, nil)
		if _, err := op.operationsReadScope(op.request.URL.Query(), workbenchStatistics); !errors.Is(err, errForbidden) {
			t.Fatalf("canonical scope %q used a same-named v1 grant: %v", query, err)
		}
	}
}
