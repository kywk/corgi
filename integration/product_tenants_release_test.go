package integration

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/whippet/corgi"
)

type ptDraft struct {
	ID           string `json:"draft_id"`
	Version      int64  `json:"draft_version"`
	RestoredFrom int64  `json:"restored_from_revision"`
}

type ptRevision struct {
	Revision     int64 `json:"revision"`
	Previous     int64 `json:"previous_revision"`
	RestoredFrom int64 `json:"restored_from_revision"`
}

func (f ptFixture) exerciseSkillRelease(t *testing.T, h harness, tenants []ptTenant) {
	t.Helper()
	initial := make(map[string]gateway.WorkspaceAgentAssignment, len(tenants))
	var target ptTenant
	for _, p := range tenants {
		assignment := readJSON[gateway.WorkspaceAgentAssignment](t, h.admin.want(t, 200, "GET", p.assignmentPath(f.Workspace), nil))
		expect(t, p.Product+" catalog revision", assignment.Agent.Revision, int64(1))
		expect(t, p.Product+" initial assignment revision", assignment.Revision, int64(2))
		initial[p.Project] = assignment
		if p.Project == f.Upgrade.Project {
			target = p
		}
	}
	if target.Project == "" {
		t.Fatal("no Project for the single-product Skill upgrade")
	}
	author, reviewer := h.admin, h.admin
	author.token, author.actor = "", "pt-fixture-author"
	reviewer.token, reviewer.actor = "", "pt-fixture-reviewer"
	author.want(t, 200, "PUT", target.projectPath()+"/release-governance", object{"enabled": true})
	path := target.assignmentPath(f.Workspace)
	scope := gateway.Scope{ProjectID: target.Project, WorkspaceID: f.Workspace}
	base := initial[target.Project].Revision
	draft := readJSON[ptDraft](t, author.want(t, 201, "POST", path+"/drafts", object{
		"base_revision": base, "change_reason_code": "pt_skill_upgrade",
		"settings": object{"allow_project_customization": true,
			"customization": gateway.AgentCustomization{Skills: []string{f.Upgrade.Skill}}},
	}))
	upgraded := ptPublish(t, author, reviewer, scope, path, draft)
	expect(t, "upgrade previous assignment", upgraded.Previous, base)
	expect(t, "upgrade assignment revision", upgraded.Revision, base+1)
	f.verifySkillRevision(t, author, tenants, initial, upgraded.Revision, f.Upgrade.Skill, "skill-upgrade")

	restore := readJSON[ptDraft](t, author.want(t, 201, "POST", fmt.Sprintf("%s/revisions/%d/restore", path, base), object{
		"base_revision": upgraded.Revision, "change_reason_code": "pt_skill_restore",
	}))
	expect(t, "restore draft source", restore.RestoredFrom, base)
	restored := ptPublish(t, author, reviewer, scope, path, restore)
	expect(t, "restored revision source", restored.RestoredFrom, base)
	expect(t, "restore previous assignment", restored.Previous, upgraded.Revision)
	expect(t, "restore appends assignment revision", restored.Revision, base+2)
	f.verifySkillRevision(t, author, tenants, initial, restored.Revision, f.BaselineSkill, "skill-restore")
	t.Logf("%s: assignment %d → %d → %d, restored %d; other Projects retained their revisions and Skill", target.Product,
		base, upgraded.Revision, restored.Revision, base)
}

func ptPublish(t *testing.T, author, reviewer api, scope gateway.Scope, path string, draft ptDraft) ptRevision {
	t.Helper()
	if draft.ID == "" || draft.Version < 1 {
		t.Fatal("missing release draft identity or version")
	}
	path += "/drafts/" + draft.ID
	preview := readJSON[struct {
		Version  int64           `json:"draft_version"`
		Required bool            `json:"approval_required"`
		Blocked  bool            `json:"blocked"`
		Scopes   []gateway.Scope `json:"affected_workspaces"`
	}](t, author.want(t, 200, "POST", path+"/preflight", object{"expected_draft_version": draft.Version}))
	if preview.Blocked || !preview.Required || len(preview.Scopes) != 1 || preview.Scopes[0] != scope {
		t.Fatal("Skill change must be reviewable and affect only the selected Project and Workspace")
	}
	version := object{"expected_draft_version": preview.Version}
	ptError(t, author, 409, "invalid_state", "POST", path+"/publish", version)
	ptError(t, author, 403, "forbidden", "POST", path+"/approve", version)
	reviewer.want(t, 200, "POST", path+"/approve", version)
	return readJSON[ptRevision](t, author.want(t, 200, "POST", path+"/publish", version))
}

func (f ptFixture) verifySkillRevision(t *testing.T, admin api, tenants []ptTenant, initial map[string]gateway.WorkspaceAgentAssignment,
	revision int64, selectedSkill, replayKey string) {
	t.Helper()
	for _, p := range tenants {
		expected := initial[p.Project]
		skill := f.BaselineSkill
		if p.Project == f.Upgrade.Project {
			skill = selectedSkill
			expected.Revision, expected.Customization.Skills = revision, []string{selectedSkill}
		}
		current := readJSON[gateway.WorkspaceAgentAssignment](t, admin.want(t, 200, "GET", p.assignmentPath(f.Workspace), nil))
		if !reflect.DeepEqual(current, expected) {
			t.Fatalf("%s assignment changed beyond the expected revision and selected Skill", p.Product)
		}
		id := p.submit(t, p.newRequest(f, replayKey))
		work := p.claim(t, f, id, replayKey, skill)
		p.finish(t, work, "succeeded", "pt-results/"+work.AttemptID)
		diagnostic := readJSON[struct {
			Config struct {
				AgentRevision      int64 `json:"agent_revision"`
				AssignmentRevision int64 `json:"assignment_revision"`
			} `json:"config"`
		}](t, admin.want(t, 200, "GET", "/v1/admin/tasks/"+id+"/diagnostics", nil))
		expect(t, p.Product+" catalog snapshot revision", diagnostic.Config.AgentRevision, expected.Agent.Revision)
		expect(t, p.Product+" assignment snapshot revision", diagnostic.Config.AssignmentRevision, expected.Revision)
	}
}
