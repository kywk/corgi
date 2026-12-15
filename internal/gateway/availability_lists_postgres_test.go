package gateway

import (
	"slices"
	"testing"
)

func TestPA34ReadOnlyLists(t *testing.T) {
	const base = "/admin/workspaces/alpha"
	const keys = base + "/api-keys"
	const projects = base + "/projects"
	alpha := Scope{WorkspaceID: "alpha"}
	business := RoleAssignment{Role: workbenchBusinessManager}
	admin := RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: alpha}
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		"business": {business},
		"mixed":    {admin, business},
		"limited":  {{Role: workbenchBusinessManager, Scope: alpha}},
		"admin":    {admin},
		"manager":  {{Role: workbenchWorkspaceManager, Scope: alpha}},
		"audit":    {{Role: workbenchAudit}},
		"reviewer": {business, {Role: workbenchAudit}},
	}))
	policy := basicPolicy()
	f.project("alpha", policy, policy, fixtureQA, fixtureOps)
	f.project("beta", policy, policy, fixtureQA)
	key := f.key("alpha", fixtureQA).Key
	other := f.key("beta", fixtureQA).Key
	read := func(actor, path, field string) []map[string]any {
		t.Helper()
		page := unpack[map[string]any](t, f.releaseWant(200, "GET", path, actor, nil))
		var rows []map[string]any
		for _, v := range page[field].([]any) {
			rows = append(rows, v.(map[string]any))
		}
		return rows
	}
	checkFields := func(row map[string]any, fields ...string) {
		t.Helper()
		for k := range row {
			if !slices.Contains(fields, k) {
				t.Fatalf("unexpected field %s", k)
			}
		}
		if len(row) != len(fields) {
			t.Fatal("incomplete projection")
		}
	}
	t.Run("projects", func(t *testing.T) {
		checkFields(read("business", projects+"?view=menu", "projects")[0], "workspace_id", "id", "name", "slug")
		rows := read("business", projects, "projects")
		if len(rows) != 2 {
			t.Fatal("expected both projects")
		}
		for _, row := range rows {
			checkFields(row, "workspace_id", "id", "name", "slug", "status")
		}
		if read("mixed", projects, "projects")[0]["policy"] == nil {
			t.Fatal("lost admin projection")
		}
		checkFields(read("mixed", "/admin/workspaces/beta/projects", "projects")[0], "workspace_id", "id", "name", "slug", "status")
	})
	t.Run("keys", func(t *testing.T) {
		for _, actor := range []string{"business", "reviewer", "mixed"} {
			path, expected := keys, key
			if actor == "mixed" {
				path, expected = "/admin/workspaces/beta/api-keys", other
			}
			rows := read(actor, path, "items")
			if len(rows) != 1 {
				t.Fatal("unexpected keys")
			}
			row := rows[0]
			checkFields(row, "id", "workspaceId", "name", "environment", "status", "createdAt", "expiresAt", "lastUsedAt", "revokedAt", "grants")
			if row["id"] == expected.ID || row["id"] == expected.LineageID || row["workspaceId"] != expected.WorkspaceID || row["name"] != expected.Name || row["status"] != "active" {
				t.Fatal("incorrect key summary")
			}
			grant := row["grants"].([]any)[0].(map[string]any)
			checkFields(grant, "projectId", "enabled", "actions", "targets")
			if grant["projectId"] != fixtureQA || grant["enabled"] != true || len(grant["actions"].([]any))+len(grant["targets"].([]any)) != 0 {
				t.Fatal("incorrect grant summary")
			}
		}
		if read("mixed", keys, "items")[0]["lineageId"] != key.LineageID {
			t.Fatal("lost admin key")
		}
	})
	t.Run("denials", func(t *testing.T) {
		for _, actor := range []string{"manager", "audit"} {
			f.releaseWant(403, "GET", keys, actor, nil)
		}
		for _, actor := range []string{"admin", "limited"} {
			for _, suffix := range []string{"/api-keys", "/projects"} {
				f.releaseWant(404, "GET", "/admin/workspaces/beta"+suffix, actor, nil)
			}
		}
		for _, actor := range []string{"business", "reviewer"} {
			f.releaseWant(403, "GET", fixtureKeyPath(key), actor, nil)
			f.releaseWant(403, "POST", keys, actor, nil)
			f.releaseWant(403, "POST", fixtureKeyPath(key)+"/claim", actor, nil)
			f.releaseWant(403, "POST", fixtureKeyPath(key)+"/rotate", actor, nil)
			f.releaseWant(403, "POST", base+"/key-requests/example/issue", actor, nil)
			f.releaseWant(403, "PUT", projects+"/"+fixtureQA+"/availability", actor, nil)
		}
		f.releaseWant(404, "GET", "/admin/workspaces/beta/api-keys/"+other.LineageID, "mixed", nil)
	})
	t.Run("revocations", func(t *testing.T) {
		f.releaseWant(201, "POST", keys, "admin", map[string]any{
			"name": "shared", "environment": keyEnvironmentNonProd, "owner": "test-owner", "owningTeam": "test-team",
			"revision": f.workspaceRevision("alpha"),
			"grants": []map[string]any{
				{"projectId": fixtureOps, "enabled": true, "actions": []string{"read"}, "targets": []string{"*"}},
				{"projectId": fixtureQA, "enabled": true, "actions": []string{"read"}, "targets": []string{"*"}},
			},
		})
		if rows := read("business", keys, "items"); len(rows) != 2 || len(rows[1]["grants"].([]any)) != 2 || rows[0]["id"] == rows[1]["id"] {
			t.Fatal("missing multi-project summary")
		}
		db := f.releaseDB()
		scope := Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}
		f.revokeFixtureAction(db, "business", workbenchSettingsRead, scope)
		f.revokeFixtureAction(db, "mixed", workbenchKeyIssue, scope)
		f.revokeFixtureAction(db, "mixed", workbenchProjectWrite, scope)
		for _, actor := range []string{"business", "mixed"} {
			if len(read(actor, keys, "items")) != 0 {
				t.Fatal("revoked grant visible")
			}
			rows := read(actor, projects, "projects")
			if len(rows) != 1 || rows[0]["id"] != fixtureOps {
				t.Fatal("wrong project scope")
			}
		}
		f.revokeFixtureAction(db, "mixed", workbenchKeyIssue, alpha)
		f.releaseWant(403, "GET", keys, "mixed", nil)
		f.revokeFixtureAction(db, "limited", workbenchSettingsRead, alpha)
		for _, path := range []string{keys, projects} {
			f.releaseWant(403, "GET", path, "limited", nil)
		}
	})
}
