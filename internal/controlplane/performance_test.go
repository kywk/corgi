package controlplane

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/catalog"
)

type listOnlyCatalog struct {
	UpstreamCatalog
	agents []catalog.UpstreamAgent
}

func (c listOnlyCatalog) ListUpstreamAgents(context.Context, catalog.Scope) ([]catalog.UpstreamAgent, error) {
	return c.agents, nil
}

func (c listOnlyCatalog) Publications(context.Context, catalog.Scope, string) (map[string]catalog.Publication, error) {
	return map[string]catalog.Publication{"alias-1": {Revision: 3, Live: true}}, nil
}

func TestUpstreamListReadsRuntimeOnce(t *testing.T) {
	cat, calls := listOnlyCatalog{}, 0
	for i := range 50 {
		mode := "outbound"
		if i%5 == 0 {
			mode = "direct"
		}
		cat.agents = append(cat.agents, catalog.UpstreamAgent{Agent: catalog.Agent{AgentID: fmt.Sprint("a", i)}, Alias: fmt.Sprint("alias-", i), ConnectionMode: mode, Enabled: true, Capacity: 2})
	}
	ops := UpstreamOperations(UpstreamConfig{Catalog: cat, Runtime: func(_ context.Context, _ catalog.Scope, ids []string) (map[string]RuntimeSnapshot, error) {
		calls++
		if len(ids) != 40 {
			t.Fatalf("asked for %d agents", len(ids))
		}
		// A partial failure must keep the readable entries.
		return map[string]RuntimeSnapshot{"a1": {AvailableSlots: 1, UpdatedAt: time.Now()}, "a2": {}}, context.DeadlineExceeded
	}})
	out, err := ops["listUpstreamAgents"](t.Context(), Command{})
	if err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	items := out.(map[string]any)["items"].([]map[string]any)
	for i, want := range []string{"online", "online", "busy", "offline"} {
		if items[i]["status"] != want {
			t.Fatalf("item %d is %v, want %s", i, items[i]["status"], want)
		}
	}
	if items[0]["published"] != false || items[1]["published"] != true || items[1]["publicationRevision"] != int64(3) {
		t.Fatalf("publication state: %v %v", items[0], items[1])
	}
}
