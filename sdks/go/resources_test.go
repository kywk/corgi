package corgi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Later v1 releases may add fields and enum values, which must not break clients.
func TestResourcesAndUnknownFields(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/projects/p/agents/bot" {
			io.WriteString(w, `{"alias":"bot","kind":"later","status":"available","cardUrl":"http://`+r.Host+`/v1/projects/p/agents/bot/.well-known/agent-card.json","businessContractSchema":null,"later":{"x":1},
"resources":[{"kind":"skill","slug":"summary","name":"Summary","revision":3,"later":true}]}`)
			return
		}
		if r.Header.Get("A2A-Extensions") != ReceiptURI+", "+ResourcesURI+", "+UsageURI {
			t.Error("missing extensions")
		}
		io.WriteString(w, `{"id":"t","later":1,"metadata":{"`+ResourcesURI+`":{"later":[],"harnesses":[],
"skills":[{"resourceId":"r","slug":"summary","revision":3,"sha256":"ab","confirmed":true,"later":1},{"resourceId":"q","slug":"other","revision":1,"sha256":"cd"}]}}}`)
	}))
	defer s.Close()
	c := NewClient(s.URL, "token")
	a, err := c.GetAgent(context.Background(), "p", "bot")
	if err != nil || a.Kind != "later" || a.Status != "available" || len(a.Resources) != 1 || a.Resources[0] != (AgentResource{"skill", "summary", "Summary", 3}) {
		t.Fatal(a, err)
	}
	task, err := c.GetTask(context.Background(), a, "t")
	if err != nil {
		t.Fatal(err)
	}
	used := UsedResources(task)
	if used == nil || len(used.Harnesses) != 0 || len(used.Skills) != 2 || used.Skills[0] != (TaskResource{"r", "summary", 3, "ab", true}) || used.Skills[1].Confirmed {
		t.Fatal(used)
	}
	for _, task := range []Object{nil, {}, {"metadata": map[string]any{ResourcesURI: "x"}}, {"metadata": map[string]any{ResourcesURI: map[string]any{"skills": 1}}}} {
		if UsedResources(task) != nil {
			t.Fatalf("read a record from %v", task)
		}
	}
}
