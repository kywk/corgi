package contracts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func readPW01JSON(t *testing.T, path string, dest any) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func pw01FixturePath(name string) string {
	return filepath.Join("fixtures", "project-workbench", "rbac", name+".json")
}

func TestPW01RBACV1Fixture(t *testing.T) {
	var fixture struct {
		SchemaVersion int `json:"schema_version"`
		Routes        map[string]struct {
			Method string
			Path   string
			Gate   string
		}
		Steps []struct {
			ID     string
			Route  string
			Expect struct {
				Status     int
				Code       string
				SameBodyAs string `json:"same_body_as"`
			}
		}
	}
	readPW01JSON(t, pw01FixturePath("v1"), &fixture)
	if fixture.SchemaVersion != 1 || len(fixture.Routes) == 0 || len(fixture.Steps) == 0 {
		t.Fatal("expected v1 routes and replay steps")
	}
	var spec struct {
		Paths map[string]map[string]json.RawMessage
	}
	readPW01JSON(t, "openapi-v1.json", &spec)
	gates := registeredV1Routes(t)
	responses := make(map[string]map[string]json.RawMessage)
	for name, route := range fixture.Routes {
		pattern := route.Method + " " + route.Path
		if gate, ok := gates[pattern]; !ok || gate != route.Gate {
			t.Fatalf("%s: registered gate = %q (exists: %t), want %q", pattern, gate, ok, route.Gate)
		}
		var op struct {
			Responses map[string]json.RawMessage
		}
		if err := json.Unmarshal(spec.Paths[route.Path][strings.ToLower(route.Method)], &op); err != nil {
			t.Fatalf("%s: no OpenAPI operation: %v", pattern, err)
		}
		responses[name] = op.Responses
	}
	faults := map[int]string{401: "unauthenticated", 403: "forbidden", 404: "not_found"}
	seen := make(map[string]bool)
	for _, step := range fixture.Steps {
		t.Run(step.ID, func(t *testing.T) {
			if step.ID == "" || seen[step.ID] {
				t.Fatalf("missing or duplicate step ID: %q", step.ID)
			}
			if _, ok := responses[step.Route][strconv.Itoa(step.Expect.Status)]; !ok {
				t.Errorf("route %q does not document HTTP %d", step.Route, step.Expect.Status)
			}
			if want := faults[step.Expect.Status]; step.Expect.Code != want {
				t.Errorf("HTTP %d code = %q, want %q", step.Expect.Status, step.Expect.Code, want)
			}
			if ref := step.Expect.SameBodyAs; ref != "" && !seen[ref] {
				t.Errorf("same_body_as refers to a step that has not happened: %q", ref)
			}
		})
		seen[step.ID] = true
	}
}

type pw01Scope struct {
	WorkspaceID string `json:"workspace_id"`
	ProjectID   string `json:"project_id"`
}

func (s pw01Scope) covers(target pw01Scope) bool {
	return (s.WorkspaceID == "" || s.WorkspaceID == target.WorkspaceID) &&
		(s.ProjectID == "" || s.ProjectID == target.ProjectID)
}

type pw01Decision struct {
	Decision      string
	AssignmentIDs []string `json:"assignment_ids"`
}

type pw01Case struct {
	ID      string
	ActorID string `json:"actor_id"`
	Action  string
	Scope   pw01Scope
	Expect  pw01Decision
}

type pw01Assignment struct {
	ID          string
	ActorID     string `json:"actor_id"`
	GroupID     string `json:"group_id"`
	Role        string
	Scope       pw01Scope
	Permissions []string
}

type pw01WorkbenchFixture struct {
	SchemaVersion int `json:"schema_version"`
	Workspaces    map[string]struct {
		ProjectIDs []string `json:"project_ids"`
	}
	LegacyScopes []struct {
		Legacy pw01Scope
		Target pw01Scope
	} `json:"legacy_scopes"`
	GroupsByActor map[string][]string `json:"groups_by_actor"`
	RoleActions   map[string][]string `json:"role_actions"`
	Assignments   []pw01Assignment
	Cases         []pw01Case
	Revoke        struct {
		AssignmentID string `json:"assignment_id"`
		Retries      []struct {
			CaseID string `json:"case_id"`
			Expect pw01Decision
		}
	}
}

func (f pw01WorkbenchFixture) hasScope(s pw01Scope) bool {
	if s.WorkspaceID == "" {
		return s.ProjectID == ""
	}
	workspace, ok := f.Workspaces[s.WorkspaceID]
	return ok && (s.ProjectID == "" || slices.Contains(workspace.ProjectIDs, s.ProjectID))
}

// decide replays the proposed workbench grants in this fixture.
func (f pw01WorkbenchFixture) decide(c pw01Case) pw01Decision {
	if c.ActorID == "" {
		return pw01Decision{Decision: "unauthenticated"}
	}
	out := pw01Decision{Decision: "forbidden"}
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

func TestPW01RBACWorkbenchFixture(t *testing.T) {
	var f pw01WorkbenchFixture
	readPW01JSON(t, pw01FixturePath("workbench"), &f)
	roles := []string{"superadmin", "ai manager", "workspace admin", "workspace manager", "business manager", "audit"}
	if f.SchemaVersion != 1 || len(f.RoleActions) != len(roles) || len(f.Cases) == 0 || len(f.Revoke.Retries) == 0 {
		t.Fatal("expected six workbench roles, cases and revocation retries")
	}
	for _, role := range roles {
		if len(f.RoleActions[role]) == 0 {
			t.Fatalf("missing actions for role %q", role)
		}
	}
	legacySeen := make(map[pw01Scope]bool)
	targetSeen := make(map[pw01Scope]bool)
	for _, mapping := range f.LegacyScopes {
		if legacySeen[mapping.Legacy] || targetSeen[mapping.Target] || !f.hasScope(mapping.Target) {
			t.Fatalf("invalid or colliding scope mapping: %+v", mapping)
		}
		legacySeen[mapping.Legacy], targetSeen[mapping.Target] = true, true
	}

	check := func(c pw01Case) {
		t.Run(c.ID, func(t *testing.T) {
			got := f.decide(c)
			if got.Decision != c.Expect.Decision || !slices.Equal(got.AssignmentIDs, c.Expect.AssignmentIDs) {
				t.Fatalf("got %+v, want %+v", got, c.Expect)
			}
		})
	}
	cases := make(map[string]pw01Case)
	for _, c := range f.Cases {
		if _, seen := cases[c.ID]; c.ID == "" || seen {
			t.Fatalf("missing or duplicate case ID: %q", c.ID)
		}
		cases[c.ID] = c
		check(c)
	}
	before := len(f.Assignments)
	f.Assignments = slices.DeleteFunc(f.Assignments, func(a pw01Assignment) bool {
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
