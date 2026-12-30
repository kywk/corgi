package catalog

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

func TestSubproject(t *testing.T) {
	parent := Project{Scope: Scope{"workspace", "parent"}, Enabled: true}
	child, err := parent.Subproject("child", "Case.1", "child-slug", "子案")
	if err != nil || child.PolicyScope() != parent.Scope || child.ExternalProjectID != "Case.1" || child.Enabled {
		t.Fatalf("child: %+v, %v", child, err)
	}
	if _, err = child.Subproject("other", "other", "other", "孫案"); err == nil {
		t.Fatal("nested subproject accepted")
	}
}

func TestDirectory(t *testing.T) {
	a := Access{"w", map[string]bool{"p": true}, map[string]bool{"a": true, "b": true}}
	b := candidate{Scope: Scope{"w", "p"}, alias: "b", kind: "managed", ready: true}
	first := b
	first.alias = "a"
	hidden := b
	hidden.alias = "hidden"
	foreign := b
	foreign.WorkspaceID = "another"
	denied := b
	denied.ProjectID = "another"
	list, tag, err := directory("", a, []candidate{b, hidden, foreign, denied, first})
	if err != nil || len(list) != 2 || list[0].Alias != "a" || list[1].Alias != "b" || tag == "" {
		t.Fatalf("%+v %s %v", list, tag, err)
	}
	const root = "/v1/projects/p/agents/a"
	v := list[0]
	if v.CardURL != root+"/.well-known/agent-card.json" || v.A2AHTTPURL != root+"/http" || v.A2AJSONRPCURL != root+"/a2a" || v.MCPURL != "/v1/projects/p/mcp" {
		t.Fatal(v)
	}
	_, same, err := directory("", a, []candidate{first, b})
	if err != nil || same != tag {
		t.Fatal("order or hidden entries affected ETag")
	}
	b.ready = false
	_, changed, err := directory("", a, []candidate{first, b})
	if err != nil || changed == tag {
		t.Fatal("availability did not change ETag")
	}
}

func TestUpstreamValidationAndUpdate(t *testing.T) {
	q := Scope{"w", "p"}
	bad := []UpstreamAgent{
		{Agent: Agent{Scope: q, AgentID: "", Name: "n"}, Alias: "a", ConnectionMode: "outbound"},
		{Agent: Agent{Scope: q, AgentID: "id", Name: "n"}, Alias: "..", ConnectionMode: "outbound"},
		{Agent: Agent{Scope: q, AgentID: "id", Name: "n"}, Alias: "a", ConnectionMode: "direct", Endpoint: ""},
		{Agent: Agent{Scope: q, AgentID: "id", Name: "n"}, Alias: "a", ConnectionMode: "invalid"},
		{Agent: Agent{Scope: q, AgentID: "id", Name: "n"}, Alias: "a", ConnectionMode: "outbound", Role: "boss"},
		{Agent: Agent{Scope: q, AgentID: "id", Name: "n"}, Alias: "a", ConnectionMode: "outbound", AuthType: "magic"},
		{Agent: Agent{Scope: q, AgentID: "id", Name: "n"}, Alias: "a", ConnectionMode: "outbound", Capacity: -1},
		{Agent: Agent{Scope: q, AgentID: "id", Name: "n"}, Alias: "a", ConnectionMode: "outbound", AgentCard: json.RawMessage(`{`)},
	}
	for i, tc := range bad {
		if err := normalizeUpstream(&tc); !errors.Is(err, ErrInvalid) {
			t.Fatalf("case %d got %v want ErrInvalid", i, err)
		}
	}
	cur := UpstreamAgent{
		Agent: Agent{Scope: q, AgentID: "id", Name: "old"}, Alias: "a",
		ConnectionMode: "direct", Role: "worker", Endpoint: "https://a.example",
		AuthType: "bearer", CredentialRef: "v1:secret", Capacity: 1, Enabled: true,
	}
	newName := "new"
	newCap := 3
	off := false
	err := applyUpstreamUpdate(&cur, UpstreamAgentUpdate{
		Name: &newName, Capacity: &newCap, Enabled: &off, ClearCredentialRef: true,
	})
	if err != nil || cur.Name != "new" || cur.Capacity != 3 || cur.Enabled || cur.CredentialRef != "" {
		t.Fatalf("unexpected update result: %+v err=%v", cur, err)
	}
}

func TestUpstreamAgentLifecycleAndDiscovery(t *testing.T) {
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
	if err := cat.CreateProject(ctx, Project{Scope: q, Slug: "proj", Name: "Project", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	out := UpstreamAgent{
		Agent:          Agent{Scope: q, AgentID: "agt-out", Name: "Worker"},
		Alias:          "worker-out",
		ConnectionMode: "outbound",
		Role:           "worker",
		Capacity:       2,
		AgentCard:      json.RawMessage(`{"businessContractSchema":{"type":"object"}}`),
	}
	if err := cat.CreateUpstreamAgent(ctx, out); err != nil {
		t.Fatal(err)
	}
	dir := UpstreamAgent{
		Agent:          Agent{Scope: q, AgentID: "agt-dir", Name: "Direct", Capabilities: map[string]string{"tier": "gold"}},
		Alias:          "worker-dir",
		ConnectionMode: "direct",
		Role:           "manager",
		Endpoint:       "https://agent.example/a2a",
		AuthType:       "bearer",
		CredentialRef:  "v1:abc",
		AgentCard:      json.RawMessage(`{"businessContractSchema":{"type":"object"}}`),
	}
	if err := cat.CreateUpstreamAgent(ctx, dir); err != nil {
		t.Fatal(err)
	}

	got, err := cat.GetUpstreamAgent(ctx, q, "agt-dir")
	if err != nil || got.Version != 1 || got.CredentialRef != "v1:abc" || got.Capabilities["tier"] != "gold" || !got.Enabled {
		t.Fatalf("GetUpstreamAgent: %+v err=%v", got, err)
	}
	list, err := cat.ListUpstreamAgents(ctx, q)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListUpstreamAgents: %+v err=%v", list, err)
	}

	// Optimistic lock conflict + explicit credential_ref clearing.
	if _, err := cat.UpdateUpstreamAgent(ctx, UpstreamAgentUpdate{Scope: q, AgentID: "agt-dir", ExpectedVersion: 99}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
	newName := "Direct v2"
	updated, err := cat.UpdateUpstreamAgent(ctx, UpstreamAgentUpdate{
		Scope: q, AgentID: "agt-dir", ExpectedVersion: 1, Name: &newName, ClearCredentialRef: true,
	})
	if err != nil || updated.Version != 2 || updated.Name != "Direct v2" || updated.CredentialRef != "" {
		t.Fatalf("UpdateUpstreamAgent: %+v err=%v", updated, err)
	}

	// Runtime update preserves version and updates last_seen_at + runtime_meta.
	seen := time.Now().UTC().Truncate(time.Microsecond)
	if err := cat.UpdateAgentRuntime(ctx, q, "agt-out", nil, json.RawMessage(`{"availableSlots":2}`), seen); err != nil {
		t.Fatal(err)
	}
	gotOut, err := cat.GetUpstreamAgent(ctx, q, "agt-out")
	if err != nil || gotOut.Version != 1 || gotOut.LastSeenAt == nil || string(gotOut.RuntimeMeta) != `{"availableSlots": 2}` && string(gotOut.RuntimeMeta) != `{"availableSlots":2}` {
		t.Fatalf("UpdateAgentRuntime: %+v err=%v", gotOut, err)
	}

	// Group creates draft target too.
	if err := cat.CreateGroup(ctx, AgentGroup{Scope: q, GroupID: "grp-1", Name: "Group", Priorities: map[string]int{"agt-out": 0}}); err != nil {
		t.Fatal(err)
	}

	// Approve targets for discovery kind check.
	if err := ids.CreateAdmin(ctx, identity.AdminUser{ID: "u1", Login: "u1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := ids.CreateAdmin(ctx, identity.AdminUser{ID: "u2", Login: "u2", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, pub := range []struct {
		alias string
		rev   int64
	}{{"worker-out", 1}, {"worker-dir", 2}, {"grp-1", 1}} {
		if _, err := db.Exec(ctx, `UPDATE catalog_published_targets SET enabled=true WHERE workspace_id='w' AND project_id='p' AND alias=$1`, pub.alias); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `INSERT INTO governance_publish_reviews(review_id,workspace_id,project_id,alias,revision,requested_by,reviewed_by,status,reviewed_at)
 VALUES($1,'w','p',$2,$3,'u1','u2','approved',now())`, "rev-"+pub.alias, pub.alias, pub.rev); err != nil {
			t.Fatal(err)
		}
	}

	avail, _, err := cat.ListAvailableAgents(ctx, Access{WorkspaceID: "w", Projects: map[string]bool{"p": true}}, "proj", "https://gw.example")
	if err != nil || len(avail) != 3 {
		t.Fatalf("ListAvailableAgents: %+v err=%v", avail, err)
	}
	ready, err := cat.AvailableAliases(ctx, q, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range avail {
		one, err := cat.AvailableAliases(ctx, q, a.Alias)
		if want := a.Status == "available"; err != nil || ready[a.Alias] != want || one[a.Alias] != want || len(one) > 1 {
			t.Fatalf("%s is %s, but AvailableAliases says %v and %v, %v", a.Alias, a.Status, ready, one, err)
		}
	}

	// A live target keeps the approved revision when the Agent changes later.
	before, err := cat.Publications(ctx, q, "")
	if err != nil || len(before) != 3 || before["worker-out"] != (Publication{Revision: 1, Live: true}) {
		t.Fatalf("Publications: %+v err=%v", before, err)
	}
	if _, err := cat.UpdateUpstreamAgent(ctx, UpstreamAgentUpdate{Scope: q, AgentID: "agt-out", ExpectedVersion: 1, Name: &newName}); err != nil {
		t.Fatal(err)
	}
	after, err := cat.Publications(ctx, q, "worker-out")
	if err != nil || len(after) != 1 || after["worker-out"].Revision != 1 {
		t.Fatalf("Publications after edit: %+v err=%v", after, err)
	}

	kinds := map[string]string{}
	for _, item := range avail {
		kinds[item.Alias] = item.Kind
	}
	if kinds["worker-out"] != "managed" || kinds["worker-dir"] != "remote" || kinds["grp-1"] != "group" {
		t.Fatalf("unexpected kinds: %+v", kinds)
	}

	// Referenced agent cannot be deleted.
	if err := cat.DeleteUpstreamAgent(ctx, q, "agt-dir"); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on published agent delete, got %v", err)
	}

	// Unreferenced agent can be deleted cleanly.
	unused := UpstreamAgent{
		Agent: Agent{Scope: q, AgentID: "agt-tmp", Name: "Temp"}, Alias: "temp-agt", ConnectionMode: "outbound",
	}
	if err := cat.CreateUpstreamAgent(ctx, unused); err != nil {
		t.Fatal(err)
	}
	if err := cat.DeleteUpstreamAgent(ctx, q, "agt-tmp"); err != nil {
		t.Fatal(err)
	}
	if _, err := cat.GetUpstreamAgent(ctx, q, "agt-tmp"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected ErrNoRows after delete, got %v", err)
	}
}
