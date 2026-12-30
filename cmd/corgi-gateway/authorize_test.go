package main

import (
	"net/url"
	"slices"
	"testing"

	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/identity"
)

func TestRequiredAccess(t *testing.T) {
	workspace := map[string]string{"workspaceId": "w"}
	project := map[string]string{"workspaceId": "w", "projectId": "p"}
	admins := []string{"workspace admin", "superadmin"}
	for name, c := range map[string]struct {
		command cp.Command
		scope   identity.Scope
		roles   []string
		open    bool
		denied  bool
	}{
		"workspace admin only":   {command: cp.Command{Operation: "issueWorkspaceKey", Input: cp.Input{Path: project}}, scope: identity.Scope{WorkspaceID: "w", ProjectID: "p"}, roles: admins},
		"project admin":          {command: cp.Command{Operation: "putCostBudget", Input: cp.Input{Path: project}}, scope: identity.Scope{WorkspaceID: "w", ProjectID: "p"}, roles: append(slices.Clone(admins), "project admin")},
		"project is required":    {command: cp.Command{Operation: "putCostBudget", Input: cp.Input{Path: workspace}}, denied: true},
		"update needs a project": {command: cp.Command{Operation: "updateProject", Input: cp.Input{Path: workspace}}, denied: true},
		"update refuses project admin": {command: cp.Command{Operation: "updateProject", Input: cp.Input{Path: project}},
			scope: identity.Scope{WorkspaceID: "w", ProjectID: "p"}, roles: admins},
		"costs filter themselves": {command: cp.Command{Operation: "listCosts"}, open: true, roles: append(slices.Clone(admins), "project admin", "audit")},
		"costs of a workspace": {command: cp.Command{Operation: "listCosts", Input: cp.Input{Query: url.Values{"workspaceId": {"q"}}}},
			scope: identity.Scope{WorkspaceID: "q"}, roles: append(slices.Clone(admins), "project admin", "audit")},
		"subscription scope comes from the body": {command: cp.Command{Operation: "putConsumerEventSubscription", Input: cp.Input{Body: []byte(`{"workspaceId":"b","projectId":"p"}`)}},
			scope: identity.Scope{WorkspaceID: "b", ProjectID: "p"}, roles: admins},
		"subscription without project": {command: cp.Command{Operation: "putConsumerEventSubscription", Input: cp.Input{Body: []byte(`{"workspaceId":"b"}`)}}, denied: true},
		"unknown operation":            {command: cp.Command{Operation: "somethingNew", Input: cp.Input{Path: project}}, denied: true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := requiredAccess(c.command)
			if (err != nil) != c.denied {
				t.Fatalf("denied=%v, want %v", err, c.denied)
			}
			if !c.denied && (got.scope != c.scope || got.open != c.open || !slices.Equal(got.roles, c.roles)) {
				t.Errorf("got %+v", got)
			}
		})
	}
}
