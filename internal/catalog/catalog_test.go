package catalog

import "testing"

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
	if v.AgentCardURL != root+"/.well-known/agent-card.json" || v.A2AHTTPURL != root+"/http" || v.A2AJSONRPCURL != root+"/a2a" || v.MCPURL != "/v1/projects/p/mcp" {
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
