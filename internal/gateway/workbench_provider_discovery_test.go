package gateway

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const providerTestCredential = "fixture-provider-secret"

type providerRoundTrip func(*http.Request) (*http.Response, error)

func (f providerRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func providerHTTPResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(body))}
}

func newProviderDiscoveryFixture(t *testing.T, transport providerRoundTrip) (*Gateway, []byte) {
	t.Helper()
	block, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	g := &Gateway{cipher: sealer, modelHTTP: &http.Client{Transport: transport}}
	encrypted, err := g.sealCredential(providerCredentialScope, "boreal", providerTestCredential)
	if err != nil {
		t.Fatal(err)
	}
	return g, encrypted
}

func TestWorkbenchProviderOpenAIDiscovery(t *testing.T) {
	type page struct {
		status int
		cursor string
		body   string
	}
	for _, tc := range []struct {
		name  string
		pages []page
		want  []string
		code  string
	}{
		{"full catalog", []page{
			{200, "", `{"data":[{"id":"summary-v1"},{"id":"org/preview"}],"has_more":true,"last_id":"org/preview"}`},
			{200, "org/preview", `{"data":[{"id":"summary-v1"},{"id":"last"}],"has_more":false}`},
		}, []string{"last", "org/preview", "summary-v1"}, ""},
		{"empty catalog", []page{{200, "", `{"data":[]}`}}, []string{}, ""},
		{"authentication failure after first page", []page{
			{200, "", `{"data":[{"id":"summary-v1"}],"has_more":true}`},
			{401, "summary-v1", `{"error":"fixture-provider-secret"}`},
		}, nil, "provider_authentication_failed"},
		{"cursor repeats", []page{
			{200, "", `{"data":[{"id":"summary-v1"}],"has_more":true}`},
			{200, "summary-v1", `{"data":[{"id":"summary-v1"}],"has_more":true}`},
		}, nil, "provider_catalog_invalid"},
		{"missing collection", []page{{200, "", `{"error":"provider"}`}}, nil, "provider_catalog_invalid"},
		{"credential in model ID", []page{{200, "", `{"data":[{"id":"fixture-provider-secret"}]}`}}, nil, "provider_catalog_invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			g, credential := newProviderDiscoveryFixture(t, func(r *http.Request) (*http.Response, error) {
				if n >= len(tc.pages) {
					t.Fatal("unexpected provider request")
				}
				page := tc.pages[n]
				n++
				if r.Method != http.MethodGet || r.URL.Host != "provider.invalid" || r.URL.Path != "/v1/models" ||
					r.URL.Query().Get("after") != page.cursor || r.Header.Get("Authorization") != "Bearer "+providerTestCredential {
					t.Fatal("unexpected discovery method, endpoint, cursor or credential")
				}
				return providerHTTPResponse(page.status, page.body), nil
			})
			got := g.discoverProvider(context.Background(), providerSyncJob{
				id: "boreal", kind: providerOpenAI, endpoint: "https://provider.invalid/v1", credential: credential,
			})
			if n != len(tc.pages) || got.errorCode != tc.code || !slices.Equal(got.models, tc.want) {
				t.Fatalf("got %d requests and %+v", n, got)
			}
		})
	}
}

type managerTestRequest struct {
	ID      int    `json:"id"`
	Version string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  struct {
		ManagerID string `json:"manager_id"`
		Cursor    string `json:"cursor"`
		Revision  int64  `json:"revision"`
		Request   struct {
			Model string `json:"model"`
		} `json:"request"`
		Meta struct {
			Version      string `json:"io.modelcontextprotocol/protocolVersion"`
			Capabilities struct {
				Extensions map[string]struct {
					Version int `json:"version"`
				} `json:"extensions"`
			} `json:"io.modelcontextprotocol/clientCapabilities"`
		} `json:"_meta"`
	} `json:"params"`
}

const managerFixtureExtension = "com.github.whippet.corgi/model-provider"

func managerFixtureOffer(managerID string) map[string]any {
	return map[string]any{
		"resultType": "complete", "supportedVersions": []string{"2026-07-28"},
		"capabilities": map[string]any{"extensions": map[string]any{
			managerFixtureExtension: map[string]any{"version": 1, "manager_id": managerID},
		}},
	}
}

func managerFixtureReply(id int, result map[string]any) string {
	wire, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	return string(wire)
}

func TestWorkbenchProviderManagerProtocol(t *testing.T) {
	for _, tc := range []struct {
		name, managerID string
		secondRevision  int64
		chatManagerID   string
		wantCatalog     string
		wantModel       string
	}{
		{"two-page catalog and chat", "boreal", 2, "boreal", "", modelSucceeded},
		{"foreign Manager", "other", 2, "", "provider_catalog_invalid", ""},
		{"revision changes within catalog", "boreal", 3, "", "provider_catalog_invalid", ""},
		{"unknown outcome from mismatched chat result", "boreal", 2, "other", "", modelUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var methods []string
			g, credential := newProviderDiscoveryFixture(t, func(r *http.Request) (*http.Response, error) {
				var req managerTestRequest
				if json.NewDecoder(r.Body).Decode(&req) != nil || r.Method != http.MethodPost ||
					req.Version != "2.0" || r.Header.Get("Mcp-Method") != req.Method ||
					r.Header.Get("MCP-Protocol-Version") != "2026-07-28" || req.Params.Meta.Version != "2026-07-28" ||
					req.Params.Meta.Capabilities.Extensions[managerFixtureExtension].Version != 1 ||
					r.Header.Get("Authorization") != "Bearer "+providerTestCredential {
					t.Fatal("invalid Manager transport")
				}
				methods = append(methods, req.Method)
				var result map[string]any
				switch req.Method {
				case "server/discover":
					result = managerFixtureOffer(tc.managerID)
				case "corgi/models/list":
					if req.Params.ManagerID != "boreal" {
						t.Fatal("missing Manager identity")
					}
					result = map[string]any{"resultType": "complete", "manager_id": "boreal", "revision": 2, "models": []string{"summary-v1"}}
					if req.Params.Cursor == "" {
						result["max_workers"], result["busy_workers"] = 4, 1
						result["nextCursor"] = "second"
					} else {
						result["revision"], result["models"] = tc.secondRevision, []string{"second"}
					}
				case "corgi/models/chat":
					if req.Params.ManagerID != "boreal" || req.Params.Revision != 2 || req.Params.Request.Model != "summary-v1" || r.GetBody != nil {
						t.Fatal("chat must pin Manager, revision and model and disable replay")
					}
					result = map[string]any{"resultType": "complete", "manager_id": tc.chatManagerID, "revision": 2,
						"response": map[string]any{"choices": []any{}, "usage": map[string]int{"prompt_tokens": 2, "completion_tokens": 1}}}
				default:
					t.Fatalf("unexpected Manager method %q", req.Method)
				}
				return providerHTTPResponse(200, managerFixtureReply(req.ID, result)), nil
			})
			catalog := g.discoverProvider(context.Background(), providerSyncJob{
				id: "boreal", kind: providerManager, endpoint: "https://manager.invalid/mcp", credential: credential,
			})
			if catalog.errorCode != tc.wantCatalog {
				t.Fatalf("catalog error: %+v", catalog)
			}
			if tc.wantCatalog != "" {
				return
			}
			if catalog.capacity == nil || catalog.capacity.MaxWorkers != 4 || catalog.capacity.BusyWorkers != 1 || catalog.revision != 2 || !slices.Equal(catalog.models, []string{"second", "summary-v1"}) {
				t.Fatalf("catalog: %+v", catalog)
			}
			wire := []byte(`{"model":"summary-v1","messages":[{"role":"user","content":"fixture"}]}`)
			raw, obs := g.invokeModel(context.Background(), &modelDispatch{
				endpoint: "https://manager.invalid/mcp", providerID: "boreal", providerKind: providerManager, managerRevision: 2,
				credential: providerTestCredential, body: wire,
			})
			if obs.Status != tc.wantModel || obs.Status == modelSucceeded && (len(raw) == 0 || obs.Usage.InputTokens == nil) ||
				obs.Status == modelUnknown && raw != nil ||
				!slices.Equal(methods, []string{"server/discover", "corgi/models/list", "corgi/models/list", "corgi/models/chat"}) {
				t.Fatalf("model observation: %+v, methods: %v", obs, methods)
			}
		})
	}
}
