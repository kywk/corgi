package contracts

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/dataplane/mcp"
	"github.com/whippet/corgi/internal/protocol"
)

type catalog struct{ protocol.TargetService }

func (catalog) Discover(context.Context, string) ([]protocol.Publication, error) {
	return []protocol.Publication{{Alias: "notes", Version: "2", Capability: "Summarize", ToolName: "notes_summary", Input: json.RawMessage(`{"type":"object"}`)}}, nil
}

// bind serves the catalog through the same handlers as the Gateway.
func bind(*http.Request, string) (a2a.Session, error) {
	return a2a.Session{ProjectID: "demo", Service: catalog{}}, nil
}

func TestA2A10Card(t *testing.T) {
	const base = "https://example.invalid/gateway"
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	h, err := a2a.Handler(bind, base, "key", key)
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{"notes", "hidden"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/projects/demo/agents/"+alias+"/.well-known/agent-card.json", nil)
		h.ServeHTTP(rec, req)
		if alias == "hidden" {
			if rec.Code != http.StatusNotFound {
				t.Fatalf("hidden agent: HTTP %d", rec.Code)
			}
			continue
		}
		var card struct {
			SupportedInterfaces []struct{ ProtocolVersion, ProtocolBinding, URL string }
		}
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("card: HTTP %d %v", rec.Code, rec.Header())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"HTTP+JSON": base + "/v1/projects/demo/agents/notes/http/v1", "JSONRPC": base + "/v1/projects/demo/agents/notes/a2a"}
		for _, iface := range card.SupportedInterfaces {
			url, ok := want[iface.ProtocolBinding]
			if !ok || iface.ProtocolVersion != "1.0" || iface.URL != url {
				t.Errorf("unexpected interface %+v", iface)
			}
			delete(want, iface.ProtocolBinding)
		}
		if len(want) > 0 {
			t.Errorf("missing interfaces %v", want)
		}
	}
}

func TestMCPStreamableHTTP(t *testing.T) {
	const version = "2026-07-28"
	server := httptest.NewServer(mcp.Handler(bind))
	defer server.Close()
	client := sdk.NewClient(&sdk.Implementation{Name: "contract", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &sdk.StreamableClientTransport{Endpoint: server.URL + "/v1/projects/demo/mcp", DisableStandaloneSSE: true}, &sdk.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	init := session.InitializeResult()
	if init.ProtocolVersion != version || init.Capabilities.Tools == nil {
		t.Fatalf("initialize: %+v", init)
	}
	list, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 1 || list.Tools[0].Name != "notes_summary" || list.Tools[0].InputSchema == nil {
		t.Fatalf("tools/list: %+v", list)
	}
}
