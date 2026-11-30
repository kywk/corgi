package contracts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func readEnterpriseFixture(t *testing.T, name string, dest any) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("fixtures", "enterprise-e0", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func TestEnterpriseE0AdminRouteMatrix(t *testing.T) {
	var fixture struct {
		AdminRoutes []struct {
			V1Role          string   `json:"v1_role"`
			EnterpriseRoles []string `json:"enterprise_roles"`
			Routes          []string `json:"routes"`
		} `json:"admin_routes"`
	}
	readEnterpriseFixture(t, "identity", &fixture)
	gates := map[string][]string{
		`""`:                {"bootstrap"},
		"RolePlatformAdmin": {"platform_admin"},
		"RoleProjectAdmin":  {"platform_admin", "project_admin"},
		"adminSession":      {"platform_admin", "project_admin", "operator", "auditor"},
		"adminScopeRead":    {"platform_admin", "project_admin", "operator", "auditor"},
		"adminTaskRead":     {"platform_admin", "project_admin", "operator"},
		"adminAuditRead":    {"platform_admin", "project_admin", "auditor"},
	}
	routes := registeredV1Routes(t)
	seen := make(map[string]bool)
	for _, group := range fixture.AdminRoutes {
		for _, route := range group.Routes {
			_, path, _ := strings.Cut(route, " ")
			gate, exists := routes[route]
			if !exists || seen[route] || !strings.HasPrefix(path, "/v1/admin/") {
				t.Errorf("missing or duplicate v1 baseline route: %s", route)
				continue
			}
			seen[route] = true
			roles := gates[gate]
			if !slices.Contains(roles, group.V1Role) ||
				group.V1Role == "project_admin" && !slices.Contains(roles, "platform_admin") {
				t.Errorf("%s: registered gate %q excludes v1 role %q", route, gate, group.V1Role)
			}
			if !slices.Equal(roles, group.EnterpriseRoles) {
				t.Errorf("%s: registered gate %q allows %v, want enterprise roles %v", route, gate, roles, group.EnterpriseRoles)
			}
		}
	}
}

type enterpriseScope struct {
	ProjectID   string `json:"project_id"`
	WorkspaceID string `json:"workspace_id"`
}

type enterpriseSnapshot struct {
	AgentID            string `json:"agent_id"`
	AgentRevision      int    `json:"agent_revision"`
	AssignmentRevision int    `json:"assignment_revision"`
	PolicyVersion      int    `json:"policy_version"`
}

func TestEnterpriseE0EventFixtures(t *testing.T) {
	type taskSnapshot struct {
		ID       string             `json:"task_id"`
		Scope    enterpriseScope    `json:"scope"`
		Snapshot enterpriseSnapshot `json:"snapshot"`
	}
	var versions struct {
		ReleaseFlow struct {
			Tasks []taskSnapshot `json:"tasks"`
		} `json:"release_flow"`
	}
	readEnterpriseFixture(t, "versions", &versions)

	var fixture struct {
		Events    []json.RawMessage `json:"events"`
		Telemetry map[string]any    `json:"telemetry_event"`
	}
	readEnterpriseFixture(t, "events", &fixture)
	telemetryID, ok := fixture.Telemetry["event_id"].(string)
	if !ok || telemetryID == "" {
		t.Fatal("missing telemetry event ID")
	}

	seen := make(map[string]bool)
	var telemetrySource map[string]any
	for _, raw := range fixture.Events {
		var event struct {
			ID     string          `json:"event_id"`
			TaskID string          `json:"task_id"`
			Scope  enterpriseScope `json:"scope"`
			enterpriseSnapshot
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			t.Fatal(err)
		}
		if event.ID == "" || seen[event.ID] {
			t.Errorf("missing or duplicate event ID: %q", event.ID)
		}
		seen[event.ID] = true
		if event.TaskID != "" {
			index := slices.IndexFunc(versions.ReleaseFlow.Tasks, func(task taskSnapshot) bool {
				return task.ID == event.TaskID
			})
			if index < 0 || versions.ReleaseFlow.Tasks[index].Scope != event.Scope ||
				versions.ReleaseFlow.Tasks[index].Snapshot != event.enterpriseSnapshot {
				t.Errorf("%s: event does not match task %q scope and snapshot", event.ID, event.TaskID)
			}
		}
		if event.ID == telemetryID {
			if err := json.Unmarshal(raw, &telemetrySource); err != nil {
				t.Fatal(err)
			}
		}
	}
	if telemetrySource == nil {
		t.Fatal("telemetry event does not reference a source event")
	}
	allowedFields := []string{
		"schema_version", "event_id", "at", "action", "outcome", "reason_code", "scope", "duration_ms",
		"agent_id", "task_id", "attempt_id", "node_id", "tool_id", "request_id", "model_id", "draft_id",
		"revision", "previous_revision", "restored_from_revision", "draft_version", "agent_revision",
		"assignment_revision", "policy_version", "decision_policy_version", "model_version", "lease_version",
	}
	for field, value := range fixture.Telemetry {
		if !slices.Contains(allowedFields, field) {
			t.Errorf("telemetry includes field outside the allowlist: %s", field)
		}
		if !reflect.DeepEqual(telemetrySource[field], value) {
			t.Errorf("telemetry field differs from source event: %s", field)
		}
	}
}
