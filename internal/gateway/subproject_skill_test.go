package gateway

import (
	"net/http/httptest"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestSubprojectApprovedSkillPackage(t *testing.T) {
	for _, tc := range []struct{ name, body, project, version string }{
		{"different text", "other", projectB, "1.0.0"},
		{"other project", "check", projectA, "1.0.0"},
		{"different version", "check", projectB, "2.0.0"},
		{"exact", "check", projectB, "1.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newVersionedReviewFixture(t, true, tc.version)
			items, _ := f.prepare()
			result := f.call("reviewer", f.path+"/decisions", f.batch("activate", items), 200)
			var resource string
			for _, raw := range array(result, "items") {
				if i := raw.(crObject); i["kind"] == "skill" {
					resource = regString(i, "suggestion")
				}
			}
			g := f.g
			releaseExec(t, g.db, "UPDATE gateway_projects SET status='suspended' WHERE id=$1", projectB)
			releaseExec(t, g.db, `INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,external_id,creator_access_client_id)
 VALUES ('one',$1,'one',$2,'case',$3)`, projectB, projectA, f.client)
			if err := g.evaluationTx(t.Context(), func(op *operation) error { return op.ensureSubprojectMapping("one", f.client, projectB) }); err != nil {
				t.Fatal(err)
			}
			g.subprojectAdminRoutes()
			g.agentResourceRoutes()
			g.agentResourcePackageRoutes()
			g.adminIdentity = releaseTestAdmin(map[string][]RoleAssignment{
				"operator":         {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "one"}}},
				policyTestAuthor:   {{Role: workbenchSuperadmin}},
				policyTestReviewer: {{Role: workbenchSuperadmin}},
			}).Identity
			server := httptest.NewServer(g.Handler())
			defer server.Close()
			admin := fixture{t: t, app: g, base: server.URL}
			const path = "/admin/workspaces/one/subproject-bindings/"
			req := crObject{"projectId": projectB, "revision": 1, "bindings": []spBindingChange{{"read", "agent:first", 1, true}}}
			preview := func() crObject {
				return unpack[crObject](t, admin.releaseWant(200, "POST", path+"preview", "operator", req))
			}
			missing := func(out crObject) string { return reviewJSON(array(out, "bindings")[0].(crObject)["missing"]) }
			if got := missing(preview()); got != `["dependency_unavailable:skill:erp.check"]` {
				t.Fatal(got)
			}
			pack := publishTestSkillPackage(t, admin, "check", tc.body)
			policy := platformAgentResourcesPath + "/" + pack.ResourceID + "/policy"
			rule := agentresources.PlatformPolicyProjectOverride{WorkspaceID: "one", ProjectID: tc.project, Rule: agentresources.PlatformPolicyRule{State: "default_on", ResourceRevision: 1}}
			agentResourcePolicyTestPublish(admin, policy, admin.releaseWant(200, "PUT", policy+"/draft", policyTestAuthor, agentResourcePolicyTestDraft(0, 0, rule)), "child-policy")
			out := preview()
			if tc.name != "exact" {
				if got := missing(out); got != `["dependency_unavailable:skill:erp.check"]` {
					t.Fatal(got)
				}
				return
			}
			if got := missing(out); got != "[]" {
				t.Fatal(got)
			}
			req["previewHash"] = out["previewHash"]
			admin.releaseWant(200, "POST", path+"apply", "operator", req)

			req = crObject{"projectId": projectB, "revision": 2, "bindings": []any{}}
			if got := missing(preview()); got != "[]" {
				t.Fatal(got)
			}
			f.call("reviewer", crAdmin+"/resources/"+resource+"/actions", crObject{"action": "disable", "operationId": "pause", "expectedRevision": 1, "reason": "pause"}, 200)
			if got := missing(preview()); got != `["dependency_unavailable:skill:erp.check"]` {
				t.Fatal(got)
			}
		})
	}
}
