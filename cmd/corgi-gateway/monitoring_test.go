package main

import (
	"encoding/csv"
	"slices"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/identity"
	m "github.com/whippet/corgi/internal/monitoring"
	"github.com/whippet/corgi/internal/monitoring/reader"
)

func TestMonitoringGrants(t *testing.T) {
	roles := []identity.Assignment{
		{Scope: identity.Scope{WorkspaceID: "a"}, Role: identity.RoleSuperadmin},
		{Scope: identity.Scope{WorkspaceID: "a", ProjectID: "parent"}, Role: identity.RoleProjectAdmin},
		{Scope: identity.Scope{WorkspaceID: "b"}, Role: identity.RoleMember},
		{Scope: identity.Scope{WorkspaceID: "b", ProjectID: "child"}, Role: identity.RoleProjectAdmin},
		{Scope: identity.Scope{WorkspaceID: "c"}, Role: identity.RoleAudit},
		{Scope: identity.Scope{WorkspaceID: "d"}, Role: identity.RoleWorkspaceAdmin},
		{Scope: identity.Scope{WorkspaceID: "e"}, Role: identity.RoleMember},
	}
	all := []reader.Scope{{WorkspaceID: "a"}, {WorkspaceID: "b", ProjectID: "child"}, {WorkspaceID: "c"}, {WorkspaceID: "d"}}
	for _, tc := range []struct {
		workspace, project string
		want               []reader.Scope
		err                error
	}{
		{"", "", all, nil},
		{"b", "", all[1:2], nil},
		{"b", "child", all[1:2], nil},
		{"b", "parent", nil, identity.ErrDenied},
		{"e", "", nil, identity.ErrDenied},
		{"other", "child", nil, identity.ErrDenied},
		{"", "child", nil, identity.ErrInvalid},
	} {
		got, err := monitoringGrants(roles, tc.workspace, tc.project)
		if err != tc.err || !slices.Equal(got, tc.want) {
			t.Errorf("scope %q/%q: got %v, %v; want %v, %v", tc.workspace, tc.project, got, err, tc.want, tc.err)
		}
	}
}

func TestMonitoringCSVScopedNames(t *testing.T) {
	data := reader.Result{AgentNames: map[m.AgentKey]string{
		{WorkspaceID: "w", SourceProjectID: "parent", AgentID: "a"}: "=sum(1,2)",
	}}
	text, err := monitoringCSVNames(&data, `groupBy,name,workspaceId,projectId,sourceProjectId,agentId,groupId
agent,a,w,child,parent,a,
agent,a,other,child,parent,a,
agent,a,w,child,other,a,
`)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil || len(rows) != 4 || rows[1][1] != "'=sum(1,2)" || rows[2][1] != "a" || rows[3][1] != "a" {
		t.Fatalf("scoped CSV: %q, %v", text, err)
	}
}
