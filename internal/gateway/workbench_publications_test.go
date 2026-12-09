package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func pw07FrozenPublication(t *testing.T) (Scope, workbenchPublicationSettings) {
	t.Helper()
	data, err := os.ReadFile("../../contracts/fixtures/project-workbench/api/dispatch.json")
	if err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		Proposal struct {
			ProjectID   string                       `json:"project_id"`
			Workspaces  map[string][]string          `json:"workspaces"`
			Publication workbenchPublicationSettings `json:"publication"`
			Bindings    map[string]json.RawMessage   `json:"bindings"`
		} `json:"proposal"`
	}
	if err := json.Unmarshal(data, &frozen); err != nil {
		t.Fatal(err)
	}
	p := frozen.Proposal
	for workspace, projects := range p.Workspaces {
		for _, project := range projects {
			if project == p.ProjectID {
				p.Publication.Agents = make(map[string]workbenchAgentPin)
				for id := range p.Bindings {
					p.Publication.Agents[id] = workbenchAgentPin{CompanyRevision: 1, AssignmentRevision: 1}
				}
				return Scope{ProjectID: project, WorkspaceID: workspace}, p.Publication
			}
		}
	}
	t.Fatal("PW01 fixture has no canonical publication scope")
	return Scope{}, workbenchPublicationSettings{}
}

func pw07Private(id string) workbenchResourceMount {
	return workbenchResourceMount{Private: &agentresources.ManualSkill{
		ID: id, Name: id, TextBody: "Synthetic " + id, RequiredTools: []string{},
	}}
}

func TestPW07FrozenPublicationAndMountValidation(t *testing.T) {
	_, p := pw07FrozenPublication(t)
	verify := func(t *testing.T, p workbenchPublicationSettings, valid bool) {
		t.Helper()
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeWorkbenchPublication(raw)
		if (err == nil) != valid || valid && !reflect.DeepEqual(*got, p) {
			t.Fatalf("publication validation: %+v, %v", got, err)
		}
	}
	verify(t, p, true)
	group := p.Groups["pw01-chain"]
	if group.Disabled {
		t.Fatal("a publication without disabled must remain enabled")
	}
	group.Disabled = true
	p.Groups["pw01-chain"] = group
	verify(t, p, true)
	for name, edit := range map[string]func(*workbenchPublicationSettings){
		"pin required": func(p *workbenchPublicationSettings) { delete(p.Agents, "pw01-backup") },
		"duplicate direct": func(p *workbenchPublicationSettings) {
			p.DirectAgentIDs = append(p.DirectAgentIDs, p.DirectAgentIDs[0])
		},
		"invalid revision": func(p *workbenchPublicationSettings) { p.Agents["pw01-summary"] = workbenchAgentPin{} },
		"invalid mount union": func(p *workbenchPublicationSettings) {
			pin := p.Agents["pw01-summary"]
			mount := pw07Private("summary")
			mount.Ref = &agentresources.Ref{ResourceID: "summary", Revision: 1}
			pin.Resources.Harness = &mount
			p.Agents["pw01-summary"] = pin
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, p := pw07FrozenPublication(t)
			edit(&p)
			verify(t, p, false)
		})
	}
	if _, err := decodeReleaseSettings(ReleaseTarget{AgentID: workbenchPublicationSubject}, json.RawMessage(`null`)); err == nil {
		t.Fatal("null publication settings must be rejected")
	}
}

func TestPW09PublicationReadProjection(t *testing.T) {
	scope, settings := pw07FrozenPublication(t)
	group := settings.Groups["pw01-chain"]
	group.Disabled = true
	private := pw07Private("private-harness")
	group.Resources.Harness = &private
	settings.Groups["pw01-chain"] = group
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/v1"+pw07PublicationPath(scope), nil)
	r.SetPathValue("workbench_workspace_id", scope.WorkspaceID)
	r.SetPathValue("workbench_project_id", scope.ProjectID)
	legacy := Scope{ProjectID: "legacy", WorkspaceID: "qa"}
	revision := ReleaseRevision{
		Target: ReleaseTarget{Scope: legacy, AgentID: workbenchPublicationSubject}, Revision: 2, Settings: raw,
		DraftID: "draft", DraftVersion: 1, Preflight: &ReleasePreflight{}, Review: &ReleaseReview{},
	}
	op := operation{request: r, actor: principal{AdminIdentity: AdminIdentity{Assignments: []RoleAssignment{
		{Role: workbenchBusinessManager, Scope: Scope{WorkspaceID: scope.WorkspaceID}},
		{Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: "other-workspace"}},
	}}}}
	projected := revision
	if err := op.projectWorkbenchPublicationRead(&projected); err != nil {
		t.Fatal(err)
	}
	settingsView, err := decodeWorkbenchPublication(projected.Settings)
	if err != nil {
		t.Fatal(err)
	}
	got := settingsView.Groups["pw01-chain"]
	if projected.Target != (ReleaseTarget{Scope: scope}) || projected.DraftID != "" || projected.DraftVersion != 0 ||
		projected.Preflight != nil || projected.Review != nil || got.Resources.Harness != nil || !got.Disabled ||
		!reflect.DeepEqual(got.WorkbenchGroupRoute, group.WorkbenchGroupRoute) ||
		!reflect.DeepEqual(settingsView.Agents, settings.Agents) {
		t.Fatalf("unexpected read-only revision: %+v, %s", projected, projected.Settings)
	}
	op.actor.Assignments[1].Scope.WorkspaceID = scope.WorkspaceID
	if err := op.projectWorkbenchPublicationRead(&revision); err != nil {
		t.Fatal(err)
	}
	if revision.Target != (ReleaseTarget{Scope: scope}) || revision.DraftID != "draft" || revision.Review == nil ||
		string(revision.Settings) != string(raw) {
		t.Fatalf("unexpected publishing revision: %+v", revision)
	}
}

func TestPW07PrivateMountPrecedence(t *testing.T) {
	agentHarness, groupHarness := pw07Private("personal-harness"), pw07Private("group-harness")
	agentSkill, groupSkill := pw07Private("same-skill"), pw07Private("same-skill")
	groupSkill.Private.TextBody = "Group alternative"
	mounts := workbenchRouteMounts{
		agent: workbenchResourceMounts{Harness: &agentHarness, Skills: []workbenchResourceMount{agentSkill}},
		group: workbenchResourceMounts{Harness: &groupHarness, Skills: []workbenchResourceMount{groupSkill, pw07Private("group-skill")}},
	}
	op := operation{}
	for _, tc := range []struct {
		name  string
		mount workbenchRouteMounts
		ids   []string
	}{
		{"direct", workbenchRouteMounts{agent: mounts.agent}, []string{"personal-harness", "same-skill"}},
		{"group", mounts, []string{"personal-harness", "same-skill", "group-skill"}},
		{"group fallback", workbenchRouteMounts{group: mounts.group}, []string{"group-harness", "same-skill", "group-skill"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := op.resourceManifestWithMounts(Project{}, WorkspaceAgentAssignment{}, nil, nil, &tc.mount)
			if err != nil || !out.manifest.VerifyText() {
				t.Fatalf("invalid manifest: %+v, %v", out.manifest, err)
			}
			var got []string
			for _, e := range out.manifest.Entries {
				got = append(got, e.ManualID)
			}
			if !reflect.DeepEqual(got, tc.ids) {
				t.Fatalf("mount precedence = %v, want %v", got, tc.ids)
			}
			if tc.name == "group" && (out.manifest.Entries[1].TextBody != agentSkill.Private.TextBody ||
				out.manifest.Entries[2].Source != "workbench_group_private") {
				t.Fatal("resolved mount lost its owner or selected the Group duplicate")
			}
		})
	}
}

func TestPW07RoutesRegisterWithLegacyRoutes(t *testing.T) {
	g := &Gateway{mux: http.NewServeMux()}
	g.routes()
	prefix := "/v1" + pw07PublicationPath(Scope{WorkspaceID: "example-workspace", ProjectID: "example-project"})
	for _, route := range []struct{ method, path, suffix string }{
		{"GET", prefix, "/publication"},
		{"POST", prefix + "/drafts/example/preflight", "/{draft_id}/preflight"},
		{"POST", prefix + "/effective-resources", "/publication/effective-resources"},
		{"POST", prefix + "/agents/example/evaluation/quotes", "/{agent_id}/evaluation/quotes"},
		{"POST", "/v1/tasks", "/v1/tasks"},
	} {
		_, pattern := g.mux.Handler(httptest.NewRequest(route.method, route.path, nil))
		if !strings.HasSuffix(pattern, route.suffix) {
			t.Errorf("%s %s matched %q", route.method, route.path, pattern)
		}
	}
}
