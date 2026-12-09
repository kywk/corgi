package contracts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func readJSON(t *testing.T, path string, dest any) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func rbacFixturePath(name string) string {
	return filepath.Join("fixtures", "project-workbench", "rbac", name+".json")
}

type rbacScope struct {
	WorkspaceID string `json:"workspace_id"`
	ProjectID   string `json:"project_id"`
}

func (s rbacScope) covers(target rbacScope) bool {
	return (s.WorkspaceID == "" || s.WorkspaceID == target.WorkspaceID) &&
		(s.ProjectID == "" || s.ProjectID == target.ProjectID)
}

type rbacDecision struct {
	Decision      string
	AssignmentIDs []string `json:"assignment_ids"`
}

type rbacCase struct {
	ID      string
	ActorID string `json:"actor_id"`
	Action  string
	Scope   rbacScope
	Expect  rbacDecision
}

type rbacAssignment struct {
	ID          string
	ActorID     string `json:"actor_id"`
	GroupID     string `json:"group_id"`
	Role        string
	Scope       rbacScope
	Permissions []string
}

type rbacMatrix struct {
	SchemaVersion int `json:"schema_version"`
	Workspaces    map[string]struct {
		ProjectIDs []string `json:"project_ids"`
	}
	GroupsByActor map[string][]string `json:"groups_by_actor"`
	RoleActions   map[string][]string `json:"role_actions"`
	Assignments   []rbacAssignment
	Cases         []rbacCase
	Revoke        struct {
		AssignmentID string `json:"assignment_id"`
		Retries      []struct {
			CaseID string `json:"case_id"`
			Expect rbacDecision
		}
	}
}

func (f rbacMatrix) hasScope(s rbacScope) bool {
	if s.WorkspaceID == "" {
		return s.ProjectID == ""
	}
	workspace, ok := f.Workspaces[s.WorkspaceID]
	return ok && (s.ProjectID == "" || slices.Contains(workspace.ProjectIDs, s.ProjectID))
}

// decide replays the six-role grants in this fixture.
func (f rbacMatrix) decide(c rbacCase) rbacDecision {
	if c.ActorID == "" {
		return rbacDecision{Decision: "unauthenticated"}
	}
	out := rbacDecision{Decision: "forbidden"}
	for _, assignment := range f.Assignments {
		if assignment.ActorID != c.ActorID && !slices.Contains(f.GroupsByActor[c.ActorID], assignment.GroupID) {
			continue
		}
		actions := f.RoleActions[assignment.Role]
		hasExport := c.Action == "audit.export" && slices.Contains(actions, "audit.read") &&
			slices.Contains(assignment.Permissions, "audit.export")
		if !slices.Contains(actions, c.Action) && !hasExport {
			continue
		}
		out.Decision = "not_found"
		if assignment.Scope.covers(c.Scope) && f.hasScope(c.Scope) {
			out.AssignmentIDs = append(out.AssignmentIDs, assignment.ID)
		}
	}
	if len(out.AssignmentIDs) > 0 {
		out.Decision = "allow"
		slices.Sort(out.AssignmentIDs)
	}
	return out
}

func TestRBACMatrix(t *testing.T) {
	var f rbacMatrix
	readJSON(t, rbacFixturePath("workbench"), &f)
	roles := []string{"superadmin", "ai manager", "workspace admin", "workspace manager", "business manager", "audit"}
	if f.SchemaVersion != 1 || len(f.RoleActions) != len(roles) || len(f.Cases) == 0 || len(f.Revoke.Retries) == 0 {
		t.Fatal("expected six roles, cases and revocation retries")
	}
	for _, role := range roles {
		if len(f.RoleActions[role]) == 0 {
			t.Fatalf("missing actions for role %q", role)
		}
	}
	check := func(c rbacCase) {
		t.Run(c.ID, func(t *testing.T) {
			got := f.decide(c)
			if got.Decision != c.Expect.Decision || !slices.Equal(got.AssignmentIDs, c.Expect.AssignmentIDs) {
				t.Fatalf("got %+v, want %+v", got, c.Expect)
			}
		})
	}
	cases := make(map[string]rbacCase)
	for _, c := range f.Cases {
		if _, seen := cases[c.ID]; c.ID == "" || seen {
			t.Fatalf("missing or duplicate case ID: %q", c.ID)
		}
		cases[c.ID] = c
		check(c)
	}
	before := len(f.Assignments)
	f.Assignments = slices.DeleteFunc(f.Assignments, func(a rbacAssignment) bool {
		return a.ID == f.Revoke.AssignmentID
	})
	if len(f.Assignments) != before-1 {
		t.Fatalf("expected one assignment to revoke: %q", f.Revoke.AssignmentID)
	}
	for _, retry := range f.Revoke.Retries {
		c, ok := cases[retry.CaseID]
		if !ok {
			t.Fatalf("revocation retry has no original request: %q", retry.CaseID)
		}
		c.ID, c.Expect = "retry-"+c.ID, retry.Expect
		check(c)
	}
}

// TestRBACMatrixCoversOpenAPIActions 確認 OpenAPI 操作標示的 x-corgi-action
// 都出現在六角色矩陣內，且每個動作至少有一個角色可執行。
func TestRBACMatrixCoversOpenAPIActions(t *testing.T) {
	var f rbacMatrix
	readJSON(t, rbacFixturePath("workbench"), &f)
	var spec struct {
		Paths map[string]map[string]json.RawMessage
	}
	readJSON(t, "openapi-v1.json", &spec)
	known := make(map[string]bool)
	for _, actions := range f.RoleActions {
		for _, action := range actions {
			known[action] = true
		}
	}
	for path, item := range spec.Paths {
		for method, raw := range item {
			if method == "parameters" {
				continue
			}
			var op struct {
				Action string `json:"x-corgi-action"`
			}
			if err := json.Unmarshal(raw, &op); err != nil {
				t.Fatalf("%s %s: %v", method, path, err)
			}
			if op.Action == "" || op.Action == "requester" {
				continue
			}
			for _, action := range strings.Split(op.Action, " or ") {
				if !known[action] {
					t.Errorf("%s %s: action %q is not granted to any of the six roles", strings.ToUpper(method), path, action)
				}
			}
		}
	}
}
