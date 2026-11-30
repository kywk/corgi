package gateway

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestNodeProjectModelReadiness(t *testing.T) {
	direct := Node{Agent: Agent{ModelRoute: routeNodeDirect}, ProjectIDs: []string{"alpha", "beta"}}
	legacy := Node{Agent: Agent{ModelRoute: routeGateway, ReadyModelIDs: []string{"assist"}}}
	model := schedulingModel{enabled: true, routes: []string{routeGateway, routeNodeDirect}}

	for _, report := range []nodeReadiness{
		{ReadyModelIDs: json.RawMessage(`["assist"]`)},
		{ReadyModels: json.RawMessage(`{"foreign":["assist"]}`)},
		{ReadyModels: json.RawMessage(`{"alpha":null}`)},
	} {
		if _, _, err := direct.parseReadiness(report); err == nil {
			t.Errorf("direct route accepted invalid readiness %+v", report)
		}
	}
	_, raw, err := direct.parseReadiness(nodeReadiness{ReadyModels: json.RawMessage(`{"alpha":["assist","assist"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if raw == nil {
		t.Fatal("direct readiness report was discarded")
	}
	if err := json.Unmarshal([]byte(*raw), &direct.ReadyModels); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(direct.reportedModels("alpha"), []string{"assist"}) ||
		!direct.readyForModel("alpha", "assist", model) || direct.readyForModel("beta", "assist", model) {
		t.Fatalf("node readiness did not stay within the reported project: %+v", direct.ReadyModels)
	}
	if legacy.readyForModel("alpha", "assist", model) {
		t.Fatal("Gateway route accepted a model without a credential")
	}
	model.credential = true
	model.routes = []string{routeGateway}
	if !legacy.readyForModel("alpha", "assist", model) || direct.readyForModel("alpha", "assist", model) {
		t.Fatal("model route allowlist did not fence readiness")
	}
}
