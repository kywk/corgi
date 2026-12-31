package governance

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/explain"
)

func (p publishing) resource(slug, text string) mount.Ref {
	p.t.Helper()
	made, err := p.cat.CreateAdminResource(p.t.Context(), catalog.ResourceCommand{Scope: p.q, Kind: "skill", Actor: "req", ChangeReasonCode: "new", IdempotencyKey: slug,
		Settings: catalog.ResourceSettings{Slug: slug, Name: slug, ContentFormat: "text/plain", TextBody: text}})
	p.must(err)
	return p.publish(mount.Ref{ResourceID: made.Resource.ID}, 1)
}

func (p publishing) publish(r mount.Ref, draft int64) mount.Ref {
	p.t.Helper()
	v, err := p.cat.PublishResource(p.t.Context(), p.command(r, draft))
	p.must(err)
	r.Revision = v.Revision
	return r
}

func (p publishing) command(r mount.Ref, draft int64) catalog.ResourceCommand {
	return catalog.ResourceCommand{Scope: p.q, ResourceID: r.ResourceID, Actor: "req", ChangeReasonCode: "change", IdempotencyKey: fmt.Sprint("k", draft), BaseRevision: r.Revision, ExpectedDraftVersion: draft}
}

func (p publishing) nextVersion(r mount.Ref, text string) mount.Ref {
	p.t.Helper()
	c := p.command(r, r.Revision)
	c.Settings = catalog.ResourceSettings{Slug: "next", Name: "Next", ContentFormat: "text/plain", TextBody: text}
	c.ExpectedDraftVersion = 0
	d, err := p.cat.PutResourceDraft(p.t.Context(), c)
	p.must(err)
	return p.publish(r, d.Version)
}

func (p publishing) outbound(id string, mounts ...mount.Ref) error {
	return p.cat.CreateUpstreamAgent(p.t.Context(), catalog.UpstreamAgent{Agent: catalog.Agent{Scope: p.q, AgentID: id, Name: id}, Alias: id, ConnectionMode: "outbound", Mounts: mounts})
}

func (p publishing) refused(err error, code explain.Code, words string) {
	p.t.Helper()
	if why := explain.Of(err); !errors.Is(err, catalog.ErrInvalid) || why.Code != code || !strings.Contains(why.Detail, words) {
		p.t.Errorf("error = %v, want %s that mentions %q", err, code, words)
	}
}

func (p publishing) pinned(alias string, revision int64, agent string) []string {
	p.t.Helper()
	list, err := catalog.PinnedMounts(p.t.Context(), p.cat.Pool, catalog.Member{Scope: p.q, Alias: alias, Revision: revision, AgentID: agent})
	p.must(err)
	out := make([]string, len(list))
	for i, r := range list {
		out[i] = r.Text
	}
	return out
}

func TestMountRules(t *testing.T) {
	p, ctx := newPublishing(t), t.Context()
	one, big := p.resource("one", "one"), []mount.Ref{}
	for i := range 9 {
		big = append(big, p.resource(fmt.Sprint("big-", i), strings.Repeat("x", 32768)))
	}
	p.refused(p.outbound("a", make([]mount.Ref, mount.MaxItems+1)...), explain.MountLimitExceeded, "最多")
	p.refused(p.outbound("a", one, one), explain.MountDuplicated, "一個版本")
	p.refused(p.outbound("a", mount.Ref{ResourceID: one.ResourceID, Revision: 2}), explain.MountVersionNotFound, "沒有已發布")
	p.refused(p.outbound("a", big...), explain.MountTooLarge, "超過上限")
	p.must(p.outbound("a", big[:8]...))

	p.must(p.cat.CreateProject(ctx, catalog.Project{Scope: catalog.Scope{WorkspaceID: "w", ProjectID: "other"}, Slug: "other", Name: "Other", Enabled: true}))
	foreign := p
	foreign.q.ProjectID = "other"
	p.refused(foreign.outbound("b", one), explain.MountVersionNotFound, "沒有已發布")

	direct := catalog.UpstreamAgent{Agent: catalog.Agent{Scope: p.q, AgentID: "d", Name: "d"}, Alias: "d", ConnectionMode: "direct", Endpoint: "https://d.example", Mounts: []mount.Ref{one}}
	p.refused(p.cat.CreateUpstreamAgent(ctx, direct), explain.MountUnsupported, mount.URI)
	direct.AgentCard = json.RawMessage(`{"capabilities":{"extensions":[{"uri":"` + mount.URI + `"}]}}`)
	p.must(p.cat.CreateUpstreamAgent(ctx, direct))
	_, err := p.cat.UpdateUpstreamAgent(ctx, catalog.UpstreamAgentUpdate{Scope: p.q, AgentID: "d", ExpectedVersion: 1, AgentCard: json.RawMessage(`{"name":"plain"}`)})
	p.refused(err, explain.MountUnsupported, mount.URI)

	// Archiving keeps what is mounted and refuses new mounts.
	_, err = p.cat.ArchiveResource(ctx, p.command(one, 9))
	p.must(err)
	p.edit(catalog.UpstreamAgentUpdate{AgentID: "d", Mounts: &[]mount.Ref{one, big[0]}})
	p.refused(p.outbound("late", one), explain.MountResourceArchived, "封存")
	if list, err := p.cat.AgentMounts(ctx, p.q, "d", 2); err != nil || len(list) != 2 || !list[0].Archived || list[0].Ref != one || list[1].Archived {
		t.Fatalf("mounts = %+v, %v", list, err)
	}
	name := "Renamed"
	p.edit(catalog.UpstreamAgentUpdate{AgentID: "d", Name: &name})
	if list, err := p.cat.AgentMounts(ctx, p.q, "d", 3); err != nil || len(list) != 2 {
		t.Fatalf("a rename lost the mounts: %+v, %v", list, err)
	}
	p.edit(catalog.UpstreamAgentUpdate{AgentID: "d", Mounts: &[]mount.Ref{}})
	if list, err := p.cat.AgentMounts(ctx, p.q, "d", 4); err != nil || len(list) != 0 {
		t.Fatalf("mounts were not removed: %+v, %v", list, err)
	}
}

func TestMountsChangeOnlyAfterReview(t *testing.T) {
	p, ctx := newPublishing(t), t.Context()
	first, extra := p.resource("rules", "first"), p.resource("extra", "extra")
	p.must(p.outbound("a", first, extra))
	p.must(p.cat.CreateGroup(ctx, catalog.AgentGroup{Scope: p.q, GroupID: "g", Name: "G", Priorities: map[string]int{"a": 0}}))
	p.decide("a", 1, ActionPublish)
	p.decide("g", 1, ActionPublish)

	second := p.nextVersion(first, "second")
	p.expect("a", catalog.Publication{Revision: 1, Live: true}, "available")
	next := p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", Mounts: &[]mount.Ref{second, extra}})
	p.expect("a", catalog.Publication{Revision: 1, Publishable: next, Live: true}, "available")
	p.expect("g", catalog.Publication{Revision: 1, Publishable: 2, Live: true}, "available")
	if got := p.pinned("a", 1, "a"); !slices.Equal(got, []string{"first", "extra"}) {
		t.Fatalf("the live revision mounts %v", got)
	}

	changes, err := p.cat.MountChanges(ctx, p.q, []catalog.Snapshot{{Alias: "a", Revision: next}, {Alias: "g", Revision: 1}})
	p.must(err)
	if c := changes[catalog.Snapshot{Alias: "a", Revision: next}]; len(c) != 1 || c[0].Proposed[0].Revision != 2 || c[0].Current[0].Revision != 1 || c[0].Proposed[0].Name != "Next" {
		t.Fatalf("changes = %+v", changes)
	}
	usage, err := p.cat.ResourceUsages(ctx, p.command(first, 1), 0)
	p.must(err)
	want := []catalog.ResourceUsage{{AgentID: "a", Alias: "a", AgentName: "a", Revision: 2, Current: true}, {AgentID: "a", Alias: "a", AgentName: "a", Revision: 1, Serving: true}}
	if !slices.Equal(usage, want) {
		t.Fatalf("usage = %+v", usage)
	}
	if usage, err = p.cat.ResourceUsages(ctx, p.command(first, 1), 1); err != nil || !slices.Equal(usage, want[1:]) {
		t.Fatalf("usage of version 1 = %+v, %v", usage, err)
	}

	p.decide("a", next, ActionPublish)
	if got := p.pinned("a", next, "a"); !slices.Equal(got, []string{"second", "extra"}) {
		t.Fatalf("the approved revision mounts %v", got)
	}
	agents, _, err := p.cat.ListAvailableAgents(ctx, catalog.Access{WorkspaceID: "w", Projects: map[string]bool{"p": true}}, "p", "https://gw.example")
	p.must(err)
	if len(agents) != 2 || len(agents[0].Resources) != 2 || strings.Contains(fmt.Sprint(agents), "second") {
		t.Fatalf("discovery = %+v", agents)
	}

	// The order of the list is part of the content, because it is sent in order.
	last := p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", Mounts: &[]mount.Ref{extra, second}})
	p.expect("a", catalog.Publication{Revision: next, Publishable: last, Live: true}, "available")
}

func TestRevokedVersionPausesItsTargets(t *testing.T) {
	p, ctx := newPublishing(t), t.Context()
	rules := p.resource("rules", "first")
	p.must(p.outbound("a", rules))
	p.must(p.outbound("b"))
	p.must(p.cat.CreateGroup(ctx, catalog.AgentGroup{Scope: p.q, GroupID: "g", Name: "G", Priorities: map[string]int{"a": 0, "b": 1}}))
	p.decide("a", 1, ActionPublish)
	p.decide("g", 1, ActionPublish)

	c := p.command(rules, 1)
	v, err := p.cat.RevokeResourceVersion(ctx, c, 1)
	if err != nil || v.Status != "revoked" || v.Revocation == nil || v.Revocation.Actor.ID != "req" {
		t.Fatalf("revoked = %+v, %v", v, err)
	}
	c.Actor, c.ChangeReasonCode = "rev", "again"
	if again, err := p.cat.RevokeResourceVersion(ctx, c, 1); err != nil || *again.Revocation != *v.Revocation {
		t.Fatalf("a repeated request changed the record: %+v, %v", again.Revocation, err)
	}
	if got, err := p.cat.ResourceVersion(ctx, c, 1); err != nil || got.Status != "revoked" || got.Settings.TextBody != "first" {
		t.Fatalf("version = %+v, %v", got, err)
	}
	p.expect("a", catalog.Publication{Revision: 1, Live: true}, "paused")
	p.expect("g", catalog.Publication{Revision: 1, Live: true}, "available")
	if _, err := catalog.PinnedMounts(ctx, p.cat.Pool, catalog.Member{Scope: p.q, Alias: "g", Revision: 1, AgentID: "a"}); !errors.Is(err, mount.ErrRevoked) {
		t.Fatalf("mounts of a revoked member: %v", err)
	}
	p.refused(p.outbound("late", rules), explain.MountVersionRevoked, "撤銷")

	// Other settings stay editable. The target recovers with the next approval.
	name := "Renamed"
	p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", Name: &name})
	next := p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", Mounts: &[]mount.Ref{p.nextVersion(rules, "second")}})
	p.expect("a", catalog.Publication{Revision: 1, Publishable: next, Live: true}, "paused")
	p.decide("a", next, ActionPublish)
	p.expect("a", catalog.Publication{Revision: next, Live: true}, "available")
}
