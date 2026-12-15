package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

type ac00Fixture struct {
	Source     string
	Workspaces []struct {
		ID, Name string
		Projects []string `json:"project_ids"`
	}
	Assignments []RoleAssignment
	Tasks       []Task
	Providers   []struct {
		workbenchProvider
		Models []workbenchProviderModel
	}
	Review struct {
		Scope
		AgentID      string `json:"agent_id"`
		Author       string
		DraftVersion int64 `json:"draft_version"`
	}
	Cases []struct {
		Actor, Page, Action, Workspace, Project string
		Status                                  int
		Count, Failed                           int64
	}
}

func loadAC00(t *testing.T) ac00Fixture {
	t.Helper()
	raw, err := os.ReadFile("../../contracts/fixtures/operations-workbench/ac00.json")
	if err != nil {
		t.Fatal(err)
	}
	var data ac00Fixture
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data.Source != "synthetic" || len(data.Cases) == 0 {
		t.Fatal("expected synthetic AC00 cases")
	}
	for _, w := range data.Workspaces {
		for i := range w.Projects {
			bindWorkbenchProject(t, &w.Projects[i])
		}
	}
	for i := range data.Tasks {
		bindWorkbenchProject(t, &data.Tasks[i].ProjectID)
	}
	bindWorkbenchProject(t, &data.Review.ProjectID)
	for i := range data.Cases {
		bindWorkbenchProject(t, &data.Cases[i].Project)
	}
	return data
}

func (d ac00Fixture) grants(t *testing.T) map[string][]RoleAssignment {
	t.Helper()
	grants := map[string][]RoleAssignment{}
	for _, a := range d.Assignments {
		if !validAssignment(a) || a.ActorID == "" || grants[a.ActorID] != nil {
			t.Fatalf("invalid AC00 assignment: %+v", a)
		}
		grants[a.ActorID] = []RoleAssignment{a}
	}
	return grants
}

// Exercise the production action and scope predicates even without PostgreSQL.
// Existence, revocation and HTTP responses are checked separately below.
func TestOperationsAC00(t *testing.T) {
	d := loadAC00(t)
	grants := d.grants(t)
	for _, c := range d.Cases {
		if c.Actor == "" {
			continue
		}
		var op operation
		op.actor.Assignments = grants[c.Actor]
		scope := Scope{WorkspaceID: c.Workspace, ProjectID: c.Project}
		status := 200
		if !op.hasAction(c.Action) {
			status = 403
		} else if len(op.assignmentsFor([]string{c.Action}, scope)) == 0 {
			status = 404
		}
		if status != c.Status {
			t.Errorf("%s %s %+v: got %d, want %d", c.Actor, c.Action, scope, status, c.Status)
		}
	}
}

// Each replay starts with a fresh Flyway template clone. No upstream calls.
func seedAC00(t *testing.T, d ac00Fixture) (fixture, string) {
	t.Helper()
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(d.grants(t)))
	db := f.releaseDB()
	for _, w := range d.Workspaces {
		f.project(w.ID, basicPolicy(), basicPolicy(), w.Projects...)
		releaseExec(t, db, "UPDATE gateway_workspaces SET name=$2 WHERE id=$1", w.ID, w.Name)
	}
	for _, task := range d.Tasks {
		seedScopedTask(t, db, f.key(task.WorkspaceID, task.ProjectID).Key, task)
	}
	r := d.Review
	for _, p := range d.Providers {
		var endpoint string
		var credential []byte
		if p.Kind == providerOpenAI {
			endpoint = "https://provider.invalid"
			credential = []byte{1}
		}
		for _, m := range p.Models {
			ref := ProviderModelRef{ProviderID: p.ID, ModelID: m.ModelID}
			seedReleaseProvider(t, db, ref, p.Kind, endpoint, credential, r.WorkspaceID)
			if !m.Enabled {
				releaseExec(t, db, "UPDATE gateway_provider_models SET enabled=false WHERE provider_id=$1 AND model_id=$2", p.ID, m.ModelID)
			}
		}
	}
	// Reuse the delegated assignment change from TestPostgresReleaseInbox.
	agent := releaseFixtureAgent(r.AgentID)
	agent.Skills = []string{"format", "review"}
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", agent)
	path := releaseProjectPath(r.Scope) + "/agents/" + agent.ID
	delegation := agentresources.Delegation{WriteDomainInstructions: true}
	f.want(200, "PUT", path, testAdmin, "", map[string]any{"allow_project_customization": true, "agent_resource_delegation": delegation})
	f.want(200, "PATCH", path, testAdmin, "", map[string][]string{"skills": {"format"}})
	settings := releaseAssignmentSettings{AllowProjectCustomization: true, ResourceDelegation: &delegation,
		Customization: AgentCustomization{DomainInstructions: "synthetic AC00", Skills: agent.Skills}}
	draft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", r.Author, releaseBody(2, "ac00-review", settings)))
	proof := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", path+"/drafts/"+draft.DraftID+"/preflight", r.Author, releaseExpected(r.DraftVersion)))
	if proof.Blocked || !proof.ApprovalRequired {
		t.Fatalf("expected pending review: %+v", proof)
	}
	releaseExec(t, db, "UPDATE gateway_providers SET available_until=NULL WHERE id=$1", agent.ProviderID)
	return f, draft.DraftID
}

func TestPostgresOperationsAC00(t *testing.T) {
	d := loadAC00(t)
	base, draftID := seedAC00(t, d)
	for _, c := range d.Cases {
		t.Run(c.Actor+"/"+c.Page+"/"+c.Workspace+"/"+c.Project, func(t *testing.T) {
			f := base
			f.t = t
			scope := Scope{WorkspaceID: c.Workspace, ProjectID: c.Project}
			query := "?workspace_id=" + c.Workspace + "&project_id=" + c.Project
			paths := map[string]string{
				"projects":      releaseProjectPath(scope),
				"providers":     providerAdminPath,
				"overview":      "/admin/statistics" + query + "&from=2026-01-02T00:00:00Z&before=2026-01-03T00:00:00Z",
				"release-inbox": "/admin/release-inbox" + query,
				"audit":         "/admin/audit" + query,
			}
			path := paths[c.Page]
			if path == "" {
				t.Fatal("unknown AC00 page")
			}
			if c.Actor == "" {
				out, err := f.exchange("GET", path, "", "", nil, func(req *http.Request) { req.Header.Del("X-Test-Host-Session") })
				if err != nil || out.code != 401 {
					t.Fatalf("anonymous: %d %v", out.code, err)
				}
				return
			}
			out := f.releaseWant(c.Status, "GET", path, c.Actor, nil)
			if c.Status != 200 {
				return
			}
			switch c.Page {
			case "projects":
				p := unpack[Project](t, out)
				if p.ID != c.Project || p.WorkspaceID != c.Workspace || p.Name != c.Project {
					t.Fatalf("wrong project: %+v", p)
				}
			case "overview":
				tasks := unpack[adminStatistics](t, out).Current.Tasks
				if tasks.TaskCount != c.Count || tasks.Failed != c.Failed || tasks.Succeeded != c.Count-c.Failed {
					t.Fatalf("wrong scope totals: %+v", tasks)
				}
			case "release-inbox":
				inbox := unpack[releaseInbox](t, out)
				if inbox.Scope != scope || inbox.PendingReviewCount != 1 || len(inbox.Drafts) != 1 || inbox.Drafts[0].DraftID != draftID {
					t.Fatalf("wrong pending draft: %+v", inbox)
				}
			case "providers":
				providers := unpack[map[string][]workbenchProvider](t, out)["providers"]
				if len(providers) != len(d.Providers) {
					t.Fatalf("unexpected providers: %+v", providers)
				}
				for i, want := range d.Providers {
					got := providers[i]
					if got.ID != want.ID || got.Kind != want.Kind || got.Kind == providerManager && (got.ConnectionState != want.ConnectionState || got.Available) {
						t.Fatalf("unexpected provider: %+v", got)
					}
					models := unpack[map[string][]workbenchProviderModel](t, f.releaseWant(200, "GET", path+"/"+got.ID+"/models", c.Actor, nil))["models"]
					if len(models) != len(want.Models) {
						t.Fatalf("unexpected models: %+v", models)
					}
					for j, m := range models {
						if m.ProviderID != got.ID || m.ModelID != want.Models[j].ModelID || m.Enabled != want.Models[j].Enabled {
							t.Fatalf("unexpected model: %+v", m)
						}
					}
				}
			}
		})
	}
	f := base
	scope := d.Review.Scope
	f.revokeFixtureAction(f.releaseDB(), "pw01-admin", workbenchSettingsRead, scope)
	f.releaseWant(403, "GET", releaseProjectPath(scope), "pw01-admin", nil)
	scope.ProjectID = fixtureQ
	f.releaseWant(200, "GET", releaseProjectPath(scope), "pw01-admin", nil)
}
