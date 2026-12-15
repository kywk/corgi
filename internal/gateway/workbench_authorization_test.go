package gateway

import (
	"context"
	"encoding/json"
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
	Scope   Scope                    `json:"scope"`
	Expect  workbenchFixtureDecision `json:"expect"`
}

type workbenchRBACFixture struct {
	Workspaces map[string]struct {
		ProjectIDs []string `json:"project_ids"`
	} `json:"workspaces"`
	GroupsByActor map[string][]string    `json:"groups_by_actor"`
	RoleActions   map[string][]string    `json:"role_actions"`
	Assignments   []RoleAssignment       `json:"assignments"`
	Cases         []workbenchFixtureCase `json:"cases"`
	Revoke        struct {
		AssignmentID string `json:"assignment_id"`
		Retries      []struct {
			CaseID string                   `json:"case_id"`
			Expect workbenchFixtureDecision `json:"expect"`
		} `json:"retries"`
	} `json:"revoke"`
}

// AC00 and RBAC share scenario labels with the UI. Bind only project fields
// and keep the same project ID across workspaces for isolation checks.
func bindWorkbenchProject(t *testing.T, id *string) {
	t.Helper()
	switch *id {
	case "":
		return
	case "p":
		*id = fixtureP
	case "q":
		*id = fixtureQ
	case "pr-notes":
		*id = fixturePrNotes
	case "pr-intake":
		*id = fixturePrIntake
	case "pr-records":
		*id = fixturePrRecords
	default:
		t.Fatalf("unknown project label %q", *id)
	}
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
	for _, w := range fixture.Workspaces {
		for i := range w.ProjectIDs {
			bindWorkbenchProject(t, &w.ProjectIDs[i])
		}
	}
	for i := range fixture.Assignments {
		bindWorkbenchProject(t, &fixture.Assignments[i].Scope.ProjectID)
	}
	for i := range fixture.Cases {
		bindWorkbenchProject(t, &fixture.Cases[i].Scope.ProjectID)
	}
	return fixture
}

// TestRoleActionsMatchContract keeps the Go role table identical to the
// contract fixture.
func TestRoleActionsMatchContract(t *testing.T) {
	fixture := loadWorkbenchRBACFixture(t)
	if len(fixture.RoleActions) != len(workbenchRoleActions) {
		t.Fatalf("expected %d roles, got %d", len(fixture.RoleActions), len(workbenchRoleActions))
	}
	for role, actions := range fixture.RoleActions {
		if !slices.Equal(actions, workbenchRoleActions[role]) {
			t.Fatalf("role %q actions = %v; want %v", role, workbenchRoleActions[role], actions)
		}
	}
}

func decideWith(t *testing.T, g *Gateway, assignments []RoleAssignment, action string, scope Scope) (workbenchDecision, error) {
	t.Helper()
	ctx := context.Background()
	tx, now, err := g.transaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := &operation{ctx: ctx, tx: tx, now: now, gateway: g, request: httptest.NewRequest("GET", "/", nil)}
	op.actor.Assignments = assignments
	return op.decide(Gate(action), scope)
}

// TestWorkbenchRBACFixture replays every case of the contract fixture
// against the production decision, with and without the revoked assignment.
func TestPostgresWorkbenchRBACFixture(t *testing.T) {
	fixture := loadWorkbenchRBACFixture(t)
	g := openScopeGateway(t)
	for id, w := range fixture.Workspaces {
		seedScope(t, g.db, id, "")
		for _, p := range w.ProjectIDs {
			seedScope(t, g.db, id, p)
		}
	}
	run := func(t *testing.T, tc workbenchFixtureCase, revoked string, expect workbenchFixtureDecision) {
		var decision workbenchDecision
		var err error
		if tc.ActorID == "" {
			op := operation{request: httptest.NewRequest("GET", "/v1/admin/effective-permissions", nil)}
			_, err = op.authenticate(gateSession)
		} else {
			var assignments []RoleAssignment
			for _, a := range fixture.Assignments {
				if a.ID != revoked && (a.ActorID == tc.ActorID || slices.Contains(fixture.GroupsByActor[tc.ActorID], a.GroupID)) {
					assignments = append(assignments, a)
				}
			}
			decision, err = decideWith(t, g, assignments, tc.Action, tc.Scope)
		}
		got := "allow"
		if err != nil {
			got = err.Error()
		}
		if got != expect.Decision || !slices.Equal(decision.AssignmentIDs, expect.AssignmentIDs) && len(expect.AssignmentIDs) != 0 {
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

// TestPostgresRoleCrossWorkspaceDenial gives each role one assignment in ws-a
// and requires every action it holds to be 404 in ws-b, and every action it
// lacks to be 403 in its own Workspace.
func TestPostgresRoleCrossWorkspaceDenial(t *testing.T) {
	g := openScopeGateway(t)
	seedScope(t, g.db, "ws-a", fixturePr1)
	seedScope(t, g.db, "ws-b", fixturePr1)
	for role, actions := range workbenchRoleActions {
		t.Run(role, func(t *testing.T) {
			scope := Scope{WorkspaceID: "ws-a"}
			if role == workbenchSuperadmin {
				scope = Scope{}
			}
			held := []RoleAssignment{{ID: "r", Role: role, Scope: scope}}
			for _, action := range actions {
				if _, err := decideWith(t, g, held, action, Scope{WorkspaceID: "ws-a", ProjectID: fixturePr1}); err != nil {
					t.Fatalf("%s in own Project: %v", action, err)
				}
				_, err := decideWith(t, g, held, action, Scope{WorkspaceID: "ws-b", ProjectID: fixturePr1})
				if role == workbenchSuperadmin {
					if err != nil {
						t.Fatalf("superadmin %s in another Workspace: %v", action, err)
					}
				} else if err != errNotFound {
					t.Fatalf("%s in another Workspace: %v; want 404", action, err)
				}
			}
			for _, action := range allActions {
				if !slices.Contains(actions, action) {
					if _, err := decideWith(t, g, held, action, Scope{WorkspaceID: "ws-a"}); err != errForbidden {
						t.Fatalf("%s not held by %s: %v; want 403", action, role, err)
					}
				}
			}
		})
	}
}

// Project status is for a workspace admin of that Workspace and a superadmin;
// Workspace status and creation are for a superadmin only.
func TestPostgresStatusActionsByRole(t *testing.T) {
	g := openScopeGateway(t)
	seedScope(t, g.db, "ws-a", fixturePr1)
	seedScope(t, g.db, "ws-b", fixturePr1)
	admin := scopeCall{g, []RoleAssignment{{ID: "a", Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "ws-a"}}}}
	manager := scopeCall{g, []RoleAssignment{{ID: "m", Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: "ws-a"}}}}
	root := scopeCall{g, superadmin}
	// Project status is gated by project.write on the Project's Workspace
	// (the event outbox write belongs to the event ticket, so only the gate is checked).
	project := Scope{WorkspaceID: "ws-a", ProjectID: fixturePr1}
	for name, c := range map[string]struct {
		who  []RoleAssignment
		want error
	}{
		"workspace admin": {admin.assignments, nil},
		"superadmin":      {superadmin, nil},
		"manager":         {manager.assignments, errForbidden},
	} {
		if _, err := decideWith(t, g, c.who, workbenchProjectWrite, project); err != c.want {
			t.Fatalf("%s: Project status gate: %v; want %v", name, err, c.want)
		}
	}
	if _, err := decideWith(t, g, admin.assignments, workbenchProjectWrite, Scope{WorkspaceID: "ws-b", ProjectID: fixturePr1}); err != errNotFound {
		t.Fatalf("workspace admin on another Workspace's Project: %v", err)
	}
	archive := map[string]any{"status": workspaceArchived, "reason": "close"}
	admin.fails(t, errForbidden, setWorkspaceStatus, "PUT", "/", archive, "workspace_id", "ws-a")
	manager.fails(t, errForbidden, setWorkspaceStatus, "PUT", "/", archive, "workspace_id", "ws-a")
	root.fails(t, errState, setWorkspaceStatus, "PUT", "/", archive, "workspace_id", "ws-a")
}

// A per-action revocation removes only that action, only within its scope.
func TestPostgresActionRevocation(t *testing.T) {
	g := openScopeGateway(t)
	seedScope(t, g.db, "ws-a", fixturePr1)
	seedScope(t, g.db, "ws-b", fixturePr1)
	audit := []RoleAssignment{{ID: "a", Role: workbenchAudit, Scope: Scope{}, Permissions: []string{PermissionAuditExport}}}
	ctx := context.Background()
	tx, now, err := g.transaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := &operation{ctx: ctx, tx: tx, now: now, gateway: g, request: httptest.NewRequest("GET", "/", nil)}
	op.actor.Assignments = audit
	op.actor.actionRevocations = []actionRevocation{{Action: PermissionAuditExport, Scope: Scope{WorkspaceID: "ws-a"}}}
	if err := op.authorize(PermissionAuditExport, Scope{WorkspaceID: "ws-a"}); err != errForbidden {
		t.Fatalf("revoked action in its scope: %v", err)
	}
	if err := op.authorize(PermissionAuditExport, Scope{WorkspaceID: "ws-b"}); err != nil {
		t.Fatalf("revoked action in another Workspace: %v", err)
	}
	if err := op.authorize(workbenchAuditRead, Scope{WorkspaceID: "ws-a"}); err != nil {
		t.Fatalf("another action of the role: %v", err)
	}
}
