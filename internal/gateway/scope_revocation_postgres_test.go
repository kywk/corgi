package gateway

import (
	"slices"
	"testing"
	"time"
)

func TestPostgresProjectRevocationCollections(t *testing.T) {
	const reader = "collection-reader"
	const workspaceReader = "workspace-reader"
	revoked := Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}
	sibling := Scope{WorkspaceID: "alpha", ProjectID: fixtureOps}
	sameID := Scope{WorkspaceID: "beta", ProjectID: fixtureQA}
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		reader:          {{Role: workbenchSuperadmin}},
		workspaceReader: {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}}},
	}))
	policy := basicPolicy()
	f.project("alpha", policy, policy, fixtureQA, fixtureOps)
	f.project("beta", policy, policy, fixtureQA, fixtureOps)
	db := f.releaseDB()
	scopes := []Scope{revoked, sibling, sameID}
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	ids := make(map[Scope]string, len(scopes))
	var revokedKey ProjectKey
	lineages := map[string]Scope{}
	for _, scope := range scopes {
		key := f.key(scope.WorkspaceID, scope.ProjectID).Key
		lineages[key.LineageID] = scope
		if scope == revoked {
			revokedKey = key
		}
		f.want(201, "POST", "/admin/workspaces/"+scope.WorkspaceID+"/key-requests", f.workspaceAdmin(scope.WorkspaceID), "", map[string]any{
			"revision": f.workspaceRevision(scope.WorkspaceID), "name": "Fixture request", "owner": "fixture-owner", "owningTeam": "fixture-team", "description": "Fixture request for the scope",
			"grants": []map[string]any{{"projectId": scope.ProjectID, "enabled": true, "actions": []string{"read"}, "targets": []string{"*"}}},
		})
		releaseExec(t, db, `INSERT INTO gateway_key_reviews (id,workspace_id,lineage_id,due_at)
 VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, "review-"+key.ID, scope.WorkspaceID, key.LineageID, at.AddDate(0, 0, 3))
		id := "task-" + scope.WorkspaceID + "-" + scope.ProjectID
		ids[scope] = id
		seedScopedTask(t, db, key, Task{ID: id, Status: "succeeded", CreatedAt: at})
		releaseExec(t, db, `INSERT INTO gateway_task_charges (task_id,amount_minor,currency,charged_at)
			VALUES ($1,10,'TWD',$2)`, id, at)
		ea5Budget(f, scope.WorkspaceID, scope.ProjectID, "TWD", "day", "shadow", "10", "99")
	}
	read := func(path string) wireResponse {
		return f.releaseWant(200, "GET", path, reader, nil)
	}
	revoke := func(action string) {
		f.revokeFixtureAction(db, reader, action, revoked)
	}

	readGrants := func(path string) []Scope {
		t.Helper()
		page := unpack[struct {
			Items []struct {
				Workspace string `json:"workspaceId"`
				Grants    []struct {
					Project string `json:"projectId"`
				} `json:"grants"`
			} `json:"items"`
		}](t, read(path))
		var got []Scope
		for _, item := range page.Items {
			if len(item.Grants) != 1 {
				t.Fatalf("expected one grant per item, got %d", len(item.Grants))
			}
			got = append(got, Scope{WorkspaceID: item.Workspace, ProjectID: item.Grants[0].Project})
		}
		return got
	}
	t.Run("Key requests with alternative actions", func(t *testing.T) {
		const path = "/admin/workspaces/alpha/key-requests"
		wantProjectScopes(t, readGrants(path), revoked, sibling)
		revoke(workbenchKeyApprove)
		wantProjectScopes(t, readGrants(path), sibling)
		wantProjectScopes(t, readGrants("/admin/workspaces/beta/key-requests"), sameID)
	})
	t.Run("Workspace keys filter revoked grants", func(t *testing.T) {
		const path = "/admin/workspaces/alpha/api-keys"
		wantProjectScopes(t, readGrants(path), revoked, sibling)
		revoke(workbenchKeyIssue)
		wantProjectScopes(t, readGrants(path), sibling)
		wantProjectScopes(t, readGrants("/admin/workspaces/beta/api-keys"), sameID)
		checkFault(t, f.releaseWant(404, "GET", fixtureKeyPath(revokedKey), reader, nil), "not_found")
	})
	t.Run("Key reviews", func(t *testing.T) {
		readScopes := func() []Scope {
			page := unpack[keyReviewList](t, read("/admin/key-reviews"))
			got := make([]Scope, 0, len(page.Reviews))
			for _, review := range page.Reviews {
				scope, ok := lineages[review.LineageID]
				if !ok || scope.WorkspaceID != review.WorkspaceID {
					t.Fatal("unexpected review lineage")
				}
				got = append(got, scope)
			}
			return got
		}
		wantProjectScopes(t, readScopes(), scopes...)
		revoke(workbenchKeyReview)
		wantProjectScopes(t, readScopes(), sibling, sameID)

		admin := f.workspaceAdmin("alpha")
		grants := []keyGrant{
			{ProjectID: revoked.ProjectID, Enabled: true, Actions: []string{"read"}, Targets: []string{"*"}},
			{ProjectID: sibling.ProjectID, Enabled: true, Actions: []string{"read"}, Targets: []string{"*"}},
		}
		patch := func(status int) wireResponse {
			t.Helper()
			return f.want(status, "PATCH", fixtureKeyPath(revokedKey), admin, "", map[string]any{
				"revision": f.workspaceRevision("alpha"), "grants": grants,
			})
		}

		// The Key cannot add the sibling before its Access Client allows it.
		checkFault(t, patch(404), "not_found")
		f.want(200, "PUT", "/admin/workspaces/alpha/access-clients/"+revokedKey.AccessClient, admin, "", map[string]any{
			"revision": f.workspaceRevision("alpha"), "name": revokedKey.Name, "enabled": true, "grants": grants,
		})

		// Adding a visible grant must not expose the restricted lineage.
		patch(200)
		wantProjectScopes(t, readScopes(), sibling, sameID)
	})

	t.Run("statistics and costs", func(t *testing.T) {
		window := statisticsWindowParams(statisticsWindow{From: at.Add(-time.Minute), Before: at.Add(time.Minute)}).Encode()
		checkStatistics := func(count int64) {
			t.Helper()
			page := unpack[adminStatistics](t, read("/admin/statistics?"+window))
			if page.Current.Tasks.TaskCount != count || len(page.Current.Costs) != 1 ||
				page.Current.Costs[0].EntryCount != count || int64(len(page.Budgets)) != count {
				t.Fatalf("want %d tasks, cost entries and budgets, got tasks=%d costs=%+v budgets=%d",
					count, page.Current.Tasks.TaskCount, page.Current.Costs, len(page.Budgets))
			}
			if count < 3 && slices.ContainsFunc(page.Budgets, func(b budgetAlert) bool {
				return b.WorkspaceID == revoked.WorkspaceID && b.ProjectID == revoked.ProjectID
			}) {
				t.Fatal("statistics includes a budget from the revoked Project")
			}
		}
		checkCosts := func(total string, want ...Scope) {
			t.Helper()
			page := unpack[costPage](t, read("/admin/costs?"+window))
			entries, budgets := []Scope{}, []Scope{}
			for _, e := range page.Entries {
				entries = append(entries, Scope{WorkspaceID: e.WorkspaceID, ProjectID: e.ProjectID})
			}
			for _, b := range page.Budgets {
				budgets = append(budgets, Scope{WorkspaceID: b.WorkspaceID, ProjectID: b.ProjectID})
			}
			wantProjectScopes(t, entries, want...)
			wantProjectScopes(t, budgets, want...)
			if len(page.Totals) != 1 || page.Totals[0].TaskFees == nil || *page.Totals[0].TaskFees != total {
				t.Fatalf("unexpected cost totals: %+v", page.Totals)
			}
		}
		checkStatistics(3)
		revoke(workbenchStatistics)
		checkStatistics(2)
		checkCosts("30", scopes...)
		revoke(workbenchCostRead)
		checkCosts("20", sibling, sameID)
	})

	t.Run("tasks and configuration", func(t *testing.T) {
		tasks := func(path string) []adminTask { return unpack[adminTaskPage](t, read(path)).Tasks }
		wantAdminTaskIDs(t, tasks("/admin/tasks"), ids[sibling], ids[revoked], ids[sameID])
		revoke(workbenchStatistics)
		wantAdminTaskIDs(t, tasks("/admin/tasks?view=statistics"), ids[sibling], ids[sameID])
		path := "/admin/tasks/" + ids[revoked]
		read(path + "/agent-configuration")
		f.revokeFixtureAction(db, workspaceReader, workbenchSettingsRead, revoked)
		page := unpack[adminTaskPage](t, f.releaseWant(200, "GET", "/admin/tasks", workspaceReader, nil))
		wantAdminTaskIDs(t, page.Tasks, ids[sibling])
		revoke(workbenchSettingsRead)
		wantAdminTaskIDs(t, tasks("/admin/tasks?limit=2"), ids[sibling], ids[sameID])
		for _, suffix := range []string{"", "/diagnostics", "/agent-configuration"} {
			checkFault(t, f.releaseWant(404, "GET", path+suffix, reader, nil), "not_found")
		}
		read("/admin/tasks/" + ids[sameID] + "/agent-configuration")
	})

	t.Run("audit collections", func(t *testing.T) {
		readAudit := func() []Scope {
			page := unpack[map[string][]AuditEvent](t, read("/admin/audit?limit=200"))
			var got []Scope
			for _, e := range page["events"] {
				if e.Action == "cost.budget" {
					got = append(got, Scope{WorkspaceID: e.WorkspaceID, ProjectID: e.ProjectID})
				}
			}
			return got
		}
		readEvents := func() []Scope {
			page := unpack[auditEventPage](t, read("/admin/audit/events?action=cost.budget"))
			var got []Scope
			for _, e := range page.Events {
				got = append(got, e.Scope)
			}
			return got
		}
		wantProjectScopes(t, readAudit(), scopes...)
		wantProjectScopes(t, readEvents(), scopes...)
		revoke(workbenchAuditRead)
		wantProjectScopes(t, readAudit(), sibling, sameID)
		wantProjectScopes(t, readEvents(), sibling, sameID)
	})

	t.Run("Rudy conversation list at a fixed Project", func(t *testing.T) {
		const alpha = "/admin/workspaces/alpha/rudy/conversations"
		const beta = "/admin/workspaces/beta/rudy/conversations?project_id=" + fixtureQA
		const project = alpha + "?project_id=" + fixtureQA
		for _, path := range []string{project, alpha, beta} {
			f.releaseWant(201, "POST", path, reader, struct{}{})
			if conversations := unpack[map[string][]rudyConversation](t, read(path))["conversations"]; len(conversations) != 1 {
				t.Fatalf("%s: want one conversation, got %d", path, len(conversations))
			}
		}
		revoke(rudyDiagnoseModel)
		checkFault(t, f.releaseWant(403, "GET", project, reader, nil), "forbidden")
		for _, path := range []string{alpha, beta} {
			if conversations := unpack[map[string][]rudyConversation](t, read(path))["conversations"]; len(conversations) != 1 {
				t.Fatalf("%s: want one conversation, got %d", path, len(conversations))
			}
		}
	})

	t.Run("Workspace and Project lists", func(t *testing.T) {
		revoke(workbenchSettingsRead)
		f.revokeFixtureAction(db, reader, workbenchSettingsRead, Scope{WorkspaceID: "beta", ProjectID: fixtureOps})
		for _, scope := range []Scope{sibling, sameID} {
			path := "/admin/workspaces/" + scope.WorkspaceID + "/projects"
			projects := unpack[map[string][]Project](t, read(path))["projects"]
			menu := unpack[map[string][]projectMenu](t, read(path+"?view=menu"))["projects"]
			if len(projects) != 1 || projects[0].ID != scope.ProjectID || len(menu) != 1 || menu[0].ID != scope.ProjectID {
				t.Fatalf("%s: expected Project and menu entry for %v", path, scope)
			}
		}
		readWorkspaces := func(want ...string) {
			t.Helper()
			for _, path := range []string{"/admin/workspaces", "/admin/workspaces?view=menu"} {
				workspaces := unpack[map[string][]workspaceMenu](t, read(path))["workspaces"]
				ids := make([]string, 0, len(workspaces))
				for _, w := range workspaces {
					ids = append(ids, w.ID)
				}
				if !slices.Equal(ids, want) {
					t.Fatalf("%s: got %v, want %v", path, ids, want)
				}
			}
		}
		readWorkspaces("alpha", "beta")
		f.revokeFixtureAction(db, reader, workbenchSettingsRead, Scope{WorkspaceID: "alpha"})
		readWorkspaces("beta")
		f.revokeFixtureAction(db, reader, workbenchSettingsRead, Scope{})
		readWorkspaces()
	})
}

func wantProjectScopes(t *testing.T, got []Scope, want ...Scope) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got scopes %v, want %v", got, want)
	}
	for _, scope := range want {
		if !slices.Contains(got, scope) {
			t.Fatalf("got scopes %v, want %v", got, want)
		}
	}
}
