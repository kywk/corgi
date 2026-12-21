package catalog

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

func adminStore(t *testing.T) (Store, Scope) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	s, q := Store{Pool: db}, Scope{"w", "parent"}
	if err = identity.New(db).PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "Workspace", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err = s.CreateProject(ctx, Project{Scope: q, Slug: "parent", Name: "Parent", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	return s, q
}

func TestChildAdminScopeAndRevision(t *testing.T) {
	ctx := t.Context()
	s, q := adminStore(t)
	c := ChildChange{Revision: 1, Name: "Changed"}
	if _, err := s.ChangeChild(ctx, q, c); err != ErrConflict {
		t.Fatal(err)
	}
	if err := s.CreateSubproject(ctx, q, "child", "case", "child", "Child"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangeChild(ctx, Scope{"other", "child"}, c); err != ErrConflict {
		t.Fatal(err)
	}
	limit := 1
	policy := ChildPolicy{Revision: 1, Limit: &limit, Audit: func(pgx.Tx) error { return ErrDenied }}
	if _, err := s.ChangeChildPolicy(ctx, q, policy); err != ErrDenied {
		t.Fatal(err)
	}
	o, err := s.AdminSubprojects(ctx, q, nil)
	if err != nil || o.Limit != 100 || o.Revision != 1 {
		t.Fatalf("%+v %v", o, err)
	}
}

func childTestClient(t *testing.T, s Store, q Scope) string {
	ctx := t.Context()
	ids := identity.New(s.Pool)
	client := identity.ClientRef{WorkspaceID: "w", ClientID: "ac_test"}
	if err := ids.PutClient(ctx, identity.AccessClient{WorkspaceID: "w", ClientID: "ac_test", Name: "Test", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := ids.ReplaceGrants(ctx, client, []string{q.ProjectID}); err != nil {
		t.Fatal(err)
	}
	token, err := ids.IssueKey(ctx, identity.APIKey{ClientRef: client, KeyID: "test", Projects: []string{q.ProjectID}})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestChildPolicyEnforcement(t *testing.T) {
	ctx := t.Context()
	s, q := adminStore(t)
	token := childTestClient(t, s, q)
	ids := identity.New(s.Pool)
	limit := 1
	var err error
	policy := ChildPolicy{Revision: 1, Limit: &limit, Audit: func(pgx.Tx) error { return nil }}
	if _, err = s.ChangeChildPolicy(ctx, q, policy); err != nil {
		t.Fatal(err)
	}
	caller := SubprojectCaller{WorkspaceID: "w", ClientID: "ac_test", ProjectID: q.ProjectID, KeyID: "test", CanCreate: true}
	x, _, err := s.Subprojects().Create(ctx, caller, "one", "case", "Child")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Subprojects().Create(ctx, caller, "two", "case2", "Second"); err != ErrConflict {
		t.Fatal(err)
	}
	grants, err := s.ChildAccess(ctx, x.Scope)
	if err != nil || len(grants) != 1 || !grants[0].Derived {
		t.Fatalf("%v %v", grants, err)
	}
	grants[0].Denied = true
	if _, err = s.ChangeChildAccess(ctx, x.Scope, GrantChange{grants[0], "revoked"}); err != nil {
		t.Fatal(err)
	}
	if _, err = ids.AuthenticateKey(ctx, identity.Scope(x.Scope), token); err != identity.ErrDenied {
		t.Fatal(err)
	}
	if _, err = s.Subprojects().Get(ctx, caller, x.ProjectID); err != pgx.ErrNoRows {
		t.Fatal(err)
	}
}
