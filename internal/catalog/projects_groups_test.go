package catalog

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

func TestProjectLifecycleAndSubprojects(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ids := identity.New(db)
	if err := ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "W", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	cat := Store{Pool: db}
	rps, conc := 50, 10
	p1 := Project{
		Scope: Scope{WorkspaceID: "w", ProjectID: "p1"}, Slug: "proj-one", Name: "Project One",
		RateLimitRPS: &rps, MaxConcurrency: &conc, Enabled: true,
	}
	if err := cat.CreateProject(ctx, p1); err != nil {
		t.Fatal(err)
	}
	if err := cat.CreateProject(ctx, Project{Scope: Scope{WorkspaceID: "w", ProjectID: "p2"}, Slug: "proj-two", Name: "Project Two", Enabled: false}); err != nil {
		t.Fatal(err)
	}

	menu, err := cat.ListProjects(ctx, "w", true)
	if err != nil || len(menu) != 2 || menu[0].Status != "" || menu[0].CreatedAt != nil || menu[0].Slug != "proj-one" {
		t.Fatalf("menu ListProjects: %+v err=%v", menu, err)
	}
	full, err := cat.ListProjects(ctx, "w", false)
	if err != nil || len(full) != 2 || full[0].Status != "active" || full[1].Status != "suspended" || *full[0].RateLimitRPS != 50 || *full[0].MaxConcurrency != 10 || full[0].Version != 1 || full[0].CreatedAt == nil {
		t.Fatalf("full ListProjects: %+v err=%v", full, err)
	}

	newName, newSlug, zero := "Renamed One", "proj-one-v2", 0
	upd, err := cat.UpdateProject(ctx, ProjectUpdate{Scope: Scope{WorkspaceID: "w", ProjectID: "p1"}, Name: &newName, Slug: &newSlug, RateLimitRPS: &zero})
	if err != nil || upd.Name != newName || upd.Slug != newSlug || upd.RateLimitRPS != nil || upd.Version != 2 {
		t.Fatalf("UpdateProject: %+v err=%v", upd, err)
	}
	dupSlug := "proj-two"
	if _, err := cat.UpdateProject(ctx, ProjectUpdate{Scope: Scope{WorkspaceID: "w", ProjectID: "p1"}, Slug: &dupSlug}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on duplicate slug, got %v", err)
	}

	// SubprojectStore lifecycle and parent archive blocking.
	if err := ids.PutClient(ctx, identity.AccessClient{WorkspaceID: "w", ClientID: "c1", Name: "C1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := ids.ReplaceGrants(ctx, identity.ClientRef{WorkspaceID: "w", ClientID: "c1"}, []string{"p1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ids.IssueKey(ctx, identity.APIKey{ClientRef: identity.ClientRef{WorkspaceID: "w", ClientID: "c1"}, KeyID: "k1", Projects: []string{"p1"}}); err != nil {
		t.Fatal(err)
	}
	caller := SubprojectCaller{WorkspaceID: "w", ClientID: "c1", ProjectID: "p1", KeyID: "k1", CanCreate: true}
	subs := cat.Subprojects()
	sub, created, err := subs.Create(ctx, caller, "idem-1", "ext-1", "Sub One")
	if err != nil || !created || sub.Status() != "PENDING_CONFIGURATION" {
		t.Fatalf("Subprojects.Create: %+v created=%v err=%v", sub, created, err)
	}
	if _, createdAgain, err := subs.Create(ctx, caller, "idem-1", "ext-1", "Sub One"); err != nil || createdAgain {
		t.Fatalf("idempotent Subprojects.Create: created=%v err=%v", createdAgain, err)
	}
	if _, err := cat.ArchiveProject(ctx, Scope{WorkspaceID: "w", ProjectID: "p1"}, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid on empty reason, got %v", err)
	}
	if _, err := cat.ArchiveProject(ctx, Scope{WorkspaceID: "w", ProjectID: "p1"}, "closing"); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict when active subproject exists, got %v", err)
	}

	sub, err = subs.Rename(ctx, caller, sub.ProjectID, sub.Version, "Sub Renamed")
	if err != nil || sub.Name != "Sub Renamed" || sub.Version != 2 {
		t.Fatalf("Subprojects.Rename: %+v err=%v", sub, err)
	}
	if _, err := subs.Rename(ctx, caller, sub.ProjectID, 1, "stale"); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on stale rename, got %v", err)
	}
	listed, next, err := subs.List(ctx, caller, SubprojectFilter{ExternalProjectID: "ext-1", Status: "PENDING_CONFIGURATION", Limit: 10})
	if err != nil || next != "" || len(listed) != 1 || listed[0].ProjectID != sub.ProjectID {
		t.Fatalf("Subprojects.List: %+v next=%q err=%v", listed, next, err)
	}
	sub, err = subs.Archive(ctx, caller, sub.ProjectID, sub.Version, "done")
	if err != nil || sub.Status() != "ARCHIVED" || sub.Rename || sub.Archive {
		t.Fatalf("Subprojects.Archive: %+v err=%v", sub, err)
	}
	other := caller
	other.ClientID = "other"
	if _, err := subs.Get(ctx, other, sub.ProjectID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected ErrNoRows for ungranted client, got %v", err)
	}

	arch, err := cat.ArchiveProject(ctx, Scope{WorkspaceID: "w", ProjectID: "p1"}, "retire")
	if err != nil || arch.Status() != "archived" || arch.Enabled || arch.ArchivedAt == nil {
		t.Fatalf("ArchiveProject: %+v err=%v", arch, err)
	}
	if _, err := cat.UpdateProject(ctx, ProjectUpdate{Scope: Scope{WorkspaceID: "w", ProjectID: "p1"}, Name: &newName}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict updating archived project, got %v", err)
	}
}

func TestGroupsUpdateAndResolveTargetAlias(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ids := identity.New(db)
	if err := ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "W", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	cat := Store{Pool: db}
	q := Scope{WorkspaceID: "w", ProjectID: "p"}
	if err := cat.CreateProject(ctx, Project{Scope: q, Slug: "proj", Name: "Proj", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, aid := range []string{"a1", "a2"} {
		if err := cat.CreateUpstreamAgent(ctx, UpstreamAgent{
			Agent: Agent{Scope: q, AgentID: aid, Name: aid}, Alias: "alias-" + aid, ConnectionMode: "outbound",
			AgentCard: json.RawMessage(`{"name":"` + aid + `"}`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := cat.CreateGroup(ctx, AgentGroup{Scope: q, GroupID: "g1", Name: "Group 1", Priorities: map[string]int{"a1": 0}}); err != nil {
		t.Fatal(err)
	}

	groups, err := cat.ListGroups(ctx, q)
	if err != nil || len(groups) != 1 || groups[0].ID != "g1" || len(groups[0].AgentIDs) != 1 || groups[0].AgentIDs[0] != "a1" {
		t.Fatalf("ListGroups: %+v err=%v", groups, err)
	}
	got, err := cat.GetGroup(ctx, q, "g1")
	if err != nil || got.Revision != 1 || got.Alias != "g1" {
		t.Fatalf("GetGroup: %+v err=%v", got, err)
	}
	if _, err := cat.UpdateGroup(ctx, q, "g1", 9, GroupDraft{Alias: "g1", Name: "Bad", AgentIDs: []string{"a1"}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
	if _, err := cat.UpdateGroup(ctx, q, "g1", 1, GroupDraft{Alias: "g1", Name: "Dup", AgentIDs: []string{"a1", "a1"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid on duplicate agentIds, got %v", err)
	}
	upd, err := cat.UpdateGroup(ctx, q, "g1", 1, GroupDraft{Alias: "g1", Name: "Group 1 v2", AgentIDs: []string{"a2", "a1"}})
	if err != nil || upd.Revision != 2 || upd.Name != "Group 1 v2" || len(upd.AgentIDs) != 2 || upd.AgentIDs[0] != "a2" {
		t.Fatalf("UpdateGroup: %+v err=%v", upd, err)
	}

	// Draft publication version should have refreshed to 2 with both members.
	var pubVer int64
	var memberCount int
	if err := db.QueryRow(ctx, `SELECT version FROM catalog_published_targets WHERE workspace_id='w' AND project_id='p' AND alias='g1'`).Scan(&pubVer); err != nil || pubVer != 2 {
		t.Fatalf("published target version=%d err=%v", pubVer, err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM catalog_publication_members WHERE workspace_id='w' AND project_id='p' AND alias='g1' AND revision=2`).Scan(&memberCount); err != nil || memberCount != 2 {
		t.Fatalf("publication members=%d err=%v", memberCount, err)
	}

	alias, err := cat.ResolveTargetAlias(ctx, q, "upstreamAgent", "a1")
	if err != nil || alias != "alias-a1" {
		t.Fatalf("ResolveTargetAlias agent=%q err=%v", alias, err)
	}
	alias, err = cat.ResolveTargetAlias(ctx, q, "group", "g1")
	if err != nil || alias != "g1" {
		t.Fatalf("ResolveTargetAlias group=%q err=%v", alias, err)
	}
	if _, err := cat.ResolveTargetAlias(ctx, q, "project", "p"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for project targetType, got %v", err)
	}
	if _, err := cat.ResolveTargetAlias(ctx, q, "group", "missing"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected ErrNoRows for missing target, got %v", err)
	}
}
