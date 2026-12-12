package protocol_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCP(t *testing.T) {
	const version = "2026-07-28"
	type payload struct {
		Text string `json:"text"`
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "notes", Version: "1.0.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "echo"}, func(_ context.Context, _ *mcp.CallToolRequest, in payload) (*mcp.CallToolResult, payload, error) {
		return nil, payload{Text: "收到：" + in.Text}, nil
	})
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))

	client := mcp.NewClient(&mcp.Implementation{Name: "consumer", Version: "1.0.0"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:             "https://example.com/mcp",
		HTTPClient:           &http.Client{Transport: loopback{mux}},
		DisableStandaloneSSE: true,
	}, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if got := session.InitializeResult().ProtocolVersion; got != version {
		t.Fatalf("MCP version = %s", got)
	}
	list, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 1 || list.Tools[0].Name != "echo" {
		t.Fatalf("tools/list = %+v", list)
	}
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: list.Tools[0].Name, Arguments: payload{Text: "測試"}})
	if err != nil {
		t.Fatal(err)
	}
	out, ok := result.StructuredContent.(map[string]any)
	if result.IsError || !ok || out["text"] != "收到：測試" {
		t.Fatalf("tools/call = %+v", result)
	}
}
