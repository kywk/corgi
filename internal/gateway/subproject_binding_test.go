package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSpBindingDecode(t *testing.T) {
	const row = `{"name":"writer","publicationId":"agent:writer","publicationRevision":5,"enabled":false}`
	const start = `{"projectId":"prj_019b4a2e-7c12-7000-8000-123456789abc","revision":1,"bindings":[`
	const request = start + row + `]}`
	apply := strings.TrimSuffix(request, "}") + `,"previewHash":"` + crHash("snapshot") + `"}`
	for _, tc := range []struct {
		body         string
		apply, valid bool
	}{
		{request, false, true}, {start + `]}`, false, true}, {apply, true, true},
		{request, true, false}, {apply, false, false},
		{strings.Replace(request, "false", "null", 1), false, false},
		{strings.Replace(request, `,"enabled":false`, "", 1), false, false},
		{strings.Replace(request, `"enabled"`, `"enabled":true,"enabled"`, 1), false, false},
		{strings.Replace(request, `"enabled"`, `"Enabled"`, 1), false, false},
		{strings.Replace(request, `"revision":1`, `"revision":9007199254740992`, 1), false, false},
		{strings.Replace(request, `"revision"`, `"workspaceId":"foreign","revision"`, 1), false, false},
		{strings.Replace(request, `"publicationRevision":5`, `"publicationRevision":0`, 1), false, false},
		{start + row + "," + row + `]}`, false, false},
	} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		in, err := spBindingDecode(req, tc.apply)
		if (err == nil) != tc.valid {
			t.Errorf("apply=%t %s: %v", tc.apply, tc.body, err)
		}
		if tc.valid && len(in.changes) > 0 && in.changes["writer"].Enabled {
			t.Error("unexpected activation")
		}
	}
}

func TestSpBindingPreviewVersions(t *testing.T) {
	b := subprojectBinding{Name: "writer", RequirementID: "req_a", RequirementRevision: 1, missing: []string{}, declaration: crObject{"requiredSkills": []any{"team.read"}}}
	change := spBindingChange{"writer", "agent:writer", 1, true}
	digest := func(workspace string, rev int64) string {
		return bindingPreviewHash(workspace, "child", rev, false, bindingView([]subprojectBinding{b}, map[string]spBindingChange{"writer": change}), map[string]string{"writer": "plan"})
	}
	original := digest("a", 1)
	if original == digest("b", 1) || original == digest("a", 2) {
		t.Fatal("preview not scoped to child revision")
	}
	b.RequirementRevision++
	if original == digest("a", 1) {
		t.Fatal("stale requirement accepted")
	}
	b.RequirementRevision--
	b.RequirementID = "req_b"
	if original == digest("a", 1) {
		t.Fatal("re-added requirement reused preview")
	}
	b.RequirementID = "req_a"
	change.Enabled = false
	if original == digest("a", 1) {
		t.Fatal("activation not confirmed")
	}
}

func TestSpBindingScope(t *testing.T) {
	req := httptest.NewRequest("POST", "/", nil)
	req.SetPathValue("workspace_id", "other")
	op := operation{request: req, gate: "binding.manage"}
	op.actor.Actor = Actor{Kind: "human", ID: "admin"}
	op.actor.Assignments = []RoleAssignment{{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "source"}}}
	for _, handler := range []endpoint{spBindingPreview, spBindingApply} {
		if _, err := handler(&op); err != errForbidden {
			t.Fatalf("foreign workspace returned %v", err)
		}
	}
}
