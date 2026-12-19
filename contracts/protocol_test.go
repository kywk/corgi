package contracts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/protocol/a2a"
	"github.com/whippet/corgi/internal/protocol/mcp"
)

type catalog struct{ protocol.TargetService }

func (catalog) Discover(context.Context, string) ([]protocol.Publication, error) {
	return []protocol.Publication{{Alias: "notes", Version: "2", Capability: "Summarize", ToolName: "notes_summary", Input: json.RawMessage(`{"type":"object"}`)}}, nil
}

func TestA2A10Card(t *testing.T) {
	const base = "https://example.invalid/gateway/v1/projects/demo"
	for _, alias := range []string{"notes", "hidden"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/agents/"+alias+"/.well-known/agent-card.json", nil)
		a2a.Handler(catalog{}, base, alias).ServeHTTP(rec, req)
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
		want := map[string]string{"HTTP+JSON": base + "/agents/notes/http", "JSONRPC": base + "/agents/notes/a2a"}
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
	server := httptest.NewServer(mcp.Handler(catalog{}))
	defer server.Close()
	client := sdk.NewClient(&sdk.Implementation{Name: "contract", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &sdk.StreamableClientTransport{Endpoint: server.URL + "/mcp", DisableStandaloneSSE: true}, &sdk.ClientSessionOptions{ProtocolVersion: version})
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
