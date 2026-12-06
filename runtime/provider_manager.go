package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
)

const (
	mcpModelProviderExtension = "com.github.whippet.corgi/model-provider"
	mcpModelCatalog           = "corgi/models/list"
	mcpModelChat              = "corgi/models/chat"
	mcpModelProviderVersion   = 1
)

var (
	ErrMCPModelProviderAuth    = errors.New("MCP model provider authentication failed")
	ErrMCPModelProviderCatalog = errors.New("invalid MCP model provider catalog")
)

// MCPModelProvider connects Gateway to a deployment-configured Manager. It
// uses the current stateless MCP transport and a separate extension and token.
type MCPModelProvider struct {
	server *mcpServer
}

func NewMCPModelProvider(endpoint, token string, client *http.Client) *MCPModelProvider {
	return &MCPModelProvider{server: &mcpServer{endpoint: endpoint, token: token, client: noRedirectClient(client)}}
}

func (p *MCPModelProvider) session() *mcpSession {
	return &mcpSession{
		server: p.server, protocol: mcpCurrentVersion,
		extensions: map[string]any{mcpModelProviderExtension: map[string]int{"version": mcpModelProviderVersion}},
	}
}

func mcpModelProviderError(err error) error {
	var status *mcpHTTPError
	if errors.As(err, &status) && (status.status == http.StatusUnauthorized || status.status == http.StatusForbidden) {
		return ErrMCPModelProviderAuth
	}
	return err
}

// Catalog reads one complete revision. The configured Provider ID must be
// declared by the Manager and remain consistent on every page.
func (p *MCPModelProvider) Catalog(ctx context.Context, managerID string) (int64, []string, error) {
	revision, models, _, err := p.CatalogWithCapacity(ctx, managerID)
	return revision, models, err
}

type ManagerCapacity struct {
	MaxWorkers  int64
	BusyWorkers int64
}

func (p *MCPModelProvider) CatalogWithCapacity(ctx context.Context, managerID string) (int64, []string, *ManagerCapacity, error) {
	s := p.session()
	var offer struct {
		Supported    []string `json:"supportedVersions"`
		Capabilities struct {
			Extensions map[string]struct {
				Version   int    `json:"version"`
				ManagerID string `json:"manager_id"`
			} `json:"extensions"`
		} `json:"capabilities"`
	}
	if err := s.rpc(ctx, mcpRequest{Method: "server/discover"}, &offer); err != nil {
		return 0, nil, nil, mcpModelProviderError(err)
	}
	capability := offer.Capabilities.Extensions[mcpModelProviderExtension]
	if !slices.Contains(offer.Supported, s.protocol) || capability.Version != mcpModelProviderVersion ||
		capability.ManagerID != managerID {
		return 0, nil, nil, ErrMCPModelProviderCatalog
	}

	var models []string
	var revision int64
	var capacity *ManagerCapacity
	var cursor string
	seen := make(map[string]bool)
	for page := 0; page < 32; page++ {
		params := map[string]any{"manager_id": managerID}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var result struct {
			ManagerID   string   `json:"manager_id"`
			Revision    int64    `json:"revision"`
			Models      []string `json:"models"`
			MaxWorkers  *int64   `json:"max_workers"`
			BusyWorkers *int64   `json:"busy_workers"`
			NextCursor  string   `json:"nextCursor"`
		}
		if err := s.rpc(ctx, mcpRequest{Method: mcpModelCatalog, Params: params}, &result); err != nil {
			return 0, nil, nil, mcpModelProviderError(err)
		}
		if result.ManagerID != managerID || result.Revision <= 0 || revision != 0 && result.Revision != revision ||
			result.Models == nil || len(models)+len(result.Models) > 4096 {
			return 0, nil, nil, ErrMCPModelProviderCatalog
		}
		if result.MaxWorkers != nil || result.BusyWorkers != nil {
			if result.MaxWorkers == nil || result.BusyWorkers == nil || *result.MaxWorkers <= 0 || *result.BusyWorkers < 0 || *result.BusyWorkers > *result.MaxWorkers {
				return 0, nil, nil, ErrMCPModelProviderCatalog
			}
			capacity = &ManagerCapacity{*result.MaxWorkers, *result.BusyWorkers}
		}
		revision = result.Revision
		models = append(models, result.Models...)
		cursor = result.NextCursor
		if cursor == "" {
			return revision, models, capacity, nil
		}
		if len(cursor) > 1024 || strings.ContainsRune(cursor, 0) || seen[cursor] {
			return 0, nil, nil, ErrMCPModelProviderCatalog
		}
		seen[cursor] = true
	}
	return 0, nil, nil, ErrMCPModelProviderCatalog
}

// Chat sends a permitted completion once. The Manager must check the supplied
// identity and revision before forwarding the request.
func (p *MCPModelProvider) Chat(ctx context.Context, managerID string, revision int64, request json.RawMessage) (json.RawMessage, error) {
	var result struct {
		ManagerID string          `json:"manager_id"`
		Revision  int64           `json:"revision"`
		Response  json.RawMessage `json:"response"`
	}
	params := map[string]any{"manager_id": managerID, "revision": revision, "request": request}
	err := p.session().rpc(ctx, mcpRequest{Method: mcpModelChat, Params: params}, &result)
	if err != nil {
		return nil, mcpModelProviderError(err)
	}
	if result.ManagerID != managerID || result.Revision != revision || !jsonObject(result.Response) {
		return nil, errors.New("invalid MCP model provider result")
	}
	return result.Response, nil
}
