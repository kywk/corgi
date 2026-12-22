package governance

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

// publishing drives the catalog and the review store like two administrators.
type publishing struct {
	t   *testing.T
	cat catalog.Store
	gov Store
	q   catalog.Scope
}

func newPublishing(t *testing.T) publishing {
	t.Helper()
	db, err := database.Open(t.Context(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	p := publishing{t: t, cat: catalog.Store{Pool: db}, gov: Store{Pool: db}, q: catalog.Scope{WorkspaceID: "w", ProjectID: "p"}}
	ids := identity.New(db)
	p.must(ids.PutWorkspace(t.Context(), identity.Workspace{ID: "w", Name: "W", Enabled: true}))
	p.must(p.cat.CreateProject(t.Context(), catalog.Project{Scope: p.q, Slug: "proj", Name: "Project", Enabled: true}))
	for _, actor := range []string{"req", "rev"} {
		p.must(ids.CreateAdmin(t.Context(), identity.AdminUser{ID: actor, Login: actor, Enabled: true}, ""))
	}
	return p
}

func (p publishing) must(err error) {
	p.t.Helper()
	if err != nil {
		p.t.Fatal(err)
	}
}

func (p publishing) direct(id, endpoint string) {
	p.t.Helper()
	p.must(p.cat.CreateUpstreamAgent(p.t.Context(), catalog.UpstreamAgent{
		Agent: catalog.Agent{Scope: p.q, AgentID: id, Name: id}, Alias: id, ConnectionMode: "direct",
		Endpoint: endpoint, AgentCard: json.RawMessage(`{"name":"` + id + `"}`),
	}))
}

func (p publishing) edit(u catalog.UpstreamAgentUpdate) int64 {
	p.t.Helper()
	cur, err := p.cat.GetUpstreamAgent(p.t.Context(), p.q, u.AgentID)
	p.must(err)
	u.Scope, u.ExpectedVersion = p.q, cur.Version
	next, err := p.cat.UpdateUpstreamAgent(p.t.Context(), u)
	p.must(err)
	return next.Version
}

func (p publishing) target(alias string, revision int64) Target {
	return Target{WorkspaceID: "w", ProjectID: "p", Alias: alias, Revision: revision}
}

func (p publishing) decide(alias string, revision int64, action string) {
	p.t.Helper()
	id := alias + action + string(rune('0'+revision))
	p.must(p.gov.SubmitAction(p.t.Context(), p.target(alias, revision), Submission{ID: id, Actor: "req", Action: action}))
	p.must(p.gov.Review(p.t.Context(), p.target(alias, revision), Decision{ID: id, Actor: "rev", Approve: true}))
}

func (p publishing) expect(alias string, want catalog.Publication, status string) {
	p.t.Helper()
	got, err := p.cat.Publications(p.t.Context(), p.q, alias)
	if err != nil || got[alias] != want {
		p.t.Fatalf("%s publication = %+v, want %+v, err=%v", alias, got[alias], want, err)
	}
	agents, _, err := p.cat.ListAvailableAgents(p.t.Context(), catalog.Access{WorkspaceID: "w", Projects: map[string]bool{"p": true}}, "proj", "https://gw.example")
	p.must(err)
	seen := ""
	for _, a := range agents {
		if a.Alias == alias {
			seen = a.Status
		}
	}
	if seen != status {
		p.t.Fatalf("%s is %q in discovery, want %q", alias, seen, status)
	}
}

func TestApprovedAgentServesUntilNewRevisionIsApproved(t *testing.T) {
	p, ctx := newPublishing(t), t.Context()
	p.direct("a", "https://one.example")
	p.expect("a", catalog.Publication{Revision: 1, Publishable: 1}, "")
	p.decide("a", 1, ActionPublish)
	p.expect("a", catalog.Publication{Revision: 1, Live: true}, "available")

	// Settings consumers never see need no new review and cause no outage.
	name, capacity, off, on := "Renamed", 4, false, true
	p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", Name: &name, Capacity: &capacity})
	p.expect("a", catalog.Publication{Revision: 1, Live: true}, "available")
	p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", Enabled: &off})
	p.expect("a", catalog.Publication{Revision: 1, Live: true}, "paused")
	p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", Enabled: &on})
	p.expect("a", catalog.Publication{Revision: 1, Live: true}, "available")

	// A new Card becomes a candidate next to the live revision.
	v5 := p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", AgentCard: json.RawMessage(`{"name":"a","version":"2"}`)})
	p.expect("a", catalog.Publication{Revision: 1, Publishable: v5, Live: true}, "available")
	p.must(p.gov.Submit(ctx, p.target("a", v5), "old", "req"))

	// The endpoint decides where credentials go, so moving it stops the old revision.
	endpoint := "https://two.example"
	v6 := p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", Endpoint: &endpoint})
	p.expect("a", catalog.Publication{Revision: 1, Publishable: v6, Live: true}, "paused")
	for _, revision := range []int64{2, v6 + 1} {
		if err := p.gov.Submit(ctx, p.target("a", revision), "none", "req"); !errors.Is(err, ErrTransition) {
			t.Fatalf("submitted revision %d without a snapshot: %v", revision, err)
		}
	}
	p.decide("a", v6, ActionPublish)
	p.expect("a", catalog.Publication{Revision: v6, Live: true}, "available")

	// The overtaken request can only be rejected.
	if err := p.gov.Review(ctx, p.target("a", v5), Decision{ID: "old", Actor: "rev", Approve: true}); !errors.Is(err, ErrTransition) {
		t.Fatalf("an old revision replaced a newer one: %v", err)
	}
	if _, _, err := p.gov.LoadReview(ctx, "w", "p", "old"); err != nil {
		t.Fatal(err)
	}
	p.must(p.gov.Review(ctx, p.target("a", v5), Decision{ID: "old", Actor: "rev"}))
	p.expect("a", catalog.Publication{Revision: v6, Live: true}, "available")

	p.decide("a", v6, ActionDisable)
	p.expect("a", catalog.Publication{Revision: v6}, "")
	p.decide("a", v6, ActionEnable)
	p.expect("a", catalog.Publication{Revision: v6, Live: true}, "available")
}

func TestGroupKeepsReviewedMembersUntilNewRevisionIsApproved(t *testing.T) {
	p, ctx := newPublishing(t), t.Context()
	p.direct("a", "https://a.example")
	p.direct("b", "https://b.example")
	p.must(p.cat.CreateGroup(ctx, catalog.AgentGroup{Scope: p.q, GroupID: "g", Name: "G", Priorities: map[string]int{"a": 0}}))
	p.decide("g", 1, ActionPublish)

	// Renaming the group or a member changes nothing for consumers.
	name := "Renamed"
	p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", Name: &name})
	if _, err := p.cat.UpdateGroup(ctx, p.q, "g", 1, catalog.GroupDraft{Alias: "g", Name: "G2", AgentIDs: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	p.expect("g", catalog.Publication{Revision: 1, Live: true}, "available")

	if _, err := p.cat.UpdateGroup(ctx, p.q, "g", 2, catalog.GroupDraft{Alias: "g", Name: "G2", AgentIDs: []string{"b", "a"}}); err != nil {
		t.Fatal(err)
	}
	p.expect("g", catalog.Publication{Revision: 1, Publishable: 3, Live: true}, "available")
	p.decide("g", 3, ActionPublish)
	p.expect("g", catalog.Publication{Revision: 3, Live: true}, "available")

	// Changing the order alone needs a review, because it decides who is asked first.
	if _, err := p.cat.UpdateGroup(ctx, p.q, "g", 3, catalog.GroupDraft{Alias: "g", Name: "G2", AgentIDs: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	p.expect("g", catalog.Publication{Revision: 3, Publishable: 4, Live: true}, "available")

	// A member's new endpoint gives its groups a version to review.
	endpoint := "https://b2.example"
	p.edit(catalog.UpstreamAgentUpdate{AgentID: "b", Endpoint: &endpoint})
	p.expect("g", catalog.Publication{Revision: 3, Publishable: 5, Live: true}, "available")
	group, err := p.cat.GetGroup(ctx, p.q, "g")
	if err != nil || group.Revision != 5 {
		t.Fatalf("group = %+v, err=%v", group, err)
	}
}

func TestRejectedDraftFollowsLaterEdits(t *testing.T) {
	p, ctx := newPublishing(t), t.Context()
	p.direct("a", "https://one.example")
	p.must(p.gov.Submit(ctx, p.target("a", 1), "first", "req"))
	name := "While pending"
	p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", Name: &name})
	p.expect("a", catalog.Publication{Revision: 1, Publishable: 1}, "")
	p.must(p.gov.Review(ctx, p.target("a", 1), Decision{ID: "first", Actor: "rev"}))
	name = "After rejection"
	next := p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", Name: &name})
	p.expect("a", catalog.Publication{Revision: next, Publishable: next}, "")
	p.decide("a", next, ActionPublish)
	p.expect("a", catalog.Publication{Revision: next, Live: true}, "available")

	err := p.cat.CreateGroup(ctx, catalog.AgentGroup{Scope: p.q, GroupID: "a", Name: "Taken", Priorities: map[string]int{"a": 0}})
	if !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("a group took over an alias in use: %v", err)
	}
}
