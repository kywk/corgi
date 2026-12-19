// Package mcp connects a managed attempt to its deployment-owned MCP server.
// It has no access to the Gateway credential or the consumer's HTTP request.
package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const GrantMetaKey = "com.github.whippet.corgi/grant"

type Config struct {
	WorkspaceID, ProjectID string
	Endpoint, Token        string
	HTTPClient             *http.Client
	// Only include bindings selected by the task snapshot, keyed by Gateway tool ID.
	Tools map[string]Binding
}

type Binding struct {
	Name         string `json:"name"`
	FunctionName string `json:"function_name,omitempty"`
	// Empty only for review. Such a candidate cannot be called.
	SHA256 string `json:"binding_sha256,omitempty"`
}

type Definition struct {
	Description string
	Parameters  json.RawMessage
	// Review is the exact credential-free document covered by SHA256.
	Review json.RawMessage
	SHA256 string
}

type tool struct {
	name, digest  string
	input, output *jsonschema.Resolved
}

type Session struct {
	client             *sdk.ClientSession
	workspace, project string
	approved           map[string]tool
}

func (s *Session) Close() error { return s.client.Close() }

var (
	ErrBinding   = errors.New("unapproved or invalid MCP tool binding")
	ErrArguments = errors.New("invalid MCP arguments")
	ErrGrant     = errors.New("invalid MCP grant")
	ErrUpstream  = errors.New("MCP upstream failed")
)

// Discover returns the configured subset only. Reviewers can inspect the digest
// without authorizing execution. A pinned definition must match before use.
func Discover(ctx context.Context, cfg Config) (*Session, map[string]Definition, error) {
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		cfg.WorkspaceID == "" || cfg.ProjectID == "" || len(cfg.Tools) == 0 || strings.ContainsAny(cfg.Token, " \t\r\n\x00") {
		return nil, nil, ErrBinding
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := sdk.NewClient(&sdk.Implementation{Name: "corgi-runtime", Version: "1"}, &sdk.ClientOptions{
		MultiRoundTrip: &sdk.MultiRoundTripOptions{Disabled: true},
	})
	// CallTool retries CodeHeaderMismatch after refreshing the schema. A grant
	// permits one send only, even when the peer claims a header mismatch.
	client.AddSendingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			r, err := next(ctx, method, req)
			if method == "tools/call" && err != nil {
				return nil, ErrUpstream
			}
			return r, err
		}
	})
	hc := http.Client{}
	if cfg.HTTPClient != nil {
		hc = *cfg.HTTPClient
	}
	if hc.Timeout == 0 {
		hc.Timeout = 30 * time.Second
	}
	hc.Jar = nil
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if hc.Transport == nil {
		hc.Transport = http.DefaultTransport
	}
	hc.Transport = transport{hc.Transport, cfg.Token}
	cs, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint: cfg.Endpoint, HTTPClient: &hc, DisableStandaloneSSE: true, MaxRetries: -1,
	}, &sdk.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		return nil, nil, ErrUpstream
	}
	s := &Session{client: cs, workspace: cfg.WorkspaceID, project: cfg.ProjectID, approved: make(map[string]tool)}
	defs, err := s.list(ctx, cfg)
	if err != nil {
		cs.Close()
		return nil, nil, err
	}
	return s, defs, nil
}

func (s *Session) list(ctx context.Context, cfg Config) (map[string]Definition, error) {
	selected := map[string]*sdk.Tool{}
	for _, b := range cfg.Tools {
		selected[b.Name] = nil
	}
	seen := map[string]bool{}
	for cursor := ""; ; {
		if seen[cursor] || len(seen) >= 32 {
			return nil, ErrUpstream
		}
		seen[cursor] = true
		page, err := s.client.ListTools(ctx, &sdk.ListToolsParams{Cursor: cursor})
		if err != nil || page == nil {
			return nil, ErrUpstream
		}
		for _, t := range page.Tools {
			if prev, wanted := selected[t.Name]; wanted {
				if prev != nil {
					return nil, ErrBinding
				}
				selected[t.Name] = t
			}
		}
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	defs := map[string]Definition{}
	for id, b := range cfg.Tools {
		t := selected[b.Name]
		if t == nil || id == "" || b.Name == "" {
			return nil, ErrBinding
		}
		if b.FunctionName == "" {
			b.FunctionName = b.Name
		}
		data, err := json.Marshal(map[string]any{
			"workspace_id": cfg.WorkspaceID, "project_id": cfg.ProjectID, "tool_id": id,
			"endpoint": cfg.Endpoint, "function_name": b.FunctionName, "name": t.Name,
			"description": t.Description, "inputSchema": t.InputSchema, "outputSchema": t.OutputSchema,
			"annotations": t.Annotations,
		})
		if err != nil {
			return nil, ErrBinding
		}
		sum := sha256.Sum256(data)
		digest := hex.EncodeToString(sum[:])
		if b.SHA256 != "" && b.SHA256 != digest {
			return nil, ErrBinding
		}
		input, raw, err := compile(t.InputSchema, true)
		if err != nil {
			return nil, err
		}
		item := tool{name: t.Name, digest: digest, input: input}
		if t.OutputSchema != nil {
			item.output, _, err = compile(t.OutputSchema, false)
			if err != nil {
				return nil, err
			}
		}
		defs[id] = Definition{Description: t.Description, Parameters: raw, Review: data, SHA256: digest}
		if b.SHA256 != "" {
			s.approved[id] = item
		}
	}
	return defs, nil
}

func compile(value any, object bool) (*jsonschema.Resolved, json.RawMessage, error) {
	raw, err := json.Marshal(value)
	var schema jsonschema.Schema
	if err != nil || json.Unmarshal(raw, &schema) != nil || object && schema.Type != "object" {
		return nil, nil, ErrBinding
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil, nil, ErrBinding
	}
	return resolved, raw, nil
}

// jsonschema-go classifies json.Number as a string. Convert only the
// validation view, leaving the actual grant and wire values untouched.
func validValue(schema *jsonschema.Resolved, v any) bool {
	value, ok := schemaValue(v)
	return ok && schema.Validate(value) == nil
}

func schemaValue(v any) (any, bool) {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i, true
		}
		if u, err := strconv.ParseUint(x.String(), 10, 64); err == nil {
			return u, true
		}
		f, err := x.Float64()
		return f, err == nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, a := range x {
			value, ok := schemaValue(a)
			if !ok {
				return nil, false
			}
			out[k] = value
		}
		return out, true
	case []any:
		out := make([]any, len(x))
		for i, a := range x {
			value, ok := schemaValue(a)
			if !ok {
				return nil, false
			}
			out[i] = value
		}
		return out, true
	}
	return v, true
}

type Grant struct {
	ID          string    `json:"grant_id"`
	ProjectID   string    `json:"project_id"`
	WorkspaceID string    `json:"workspace_id"`
	UserID      string    `json:"user_id"`
	TaskID      string    `json:"task_id"`
	AttemptID   string    `json:"attempt_id"`
	ToolID      string    `json:"tool_id"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// Consume must atomically redeem the grant at the Gateway for this digest and
// these exact arguments. A local cache cannot fence replays across workers.
type Consume func(context.Context, Grant, json.RawMessage, string) (Grant, error)

func (s *Session) Call(ctx context.Context, g Grant, args json.RawMessage, consume Consume) (json.RawMessage, error) {
	t, ok := s.approved[g.ToolID]
	if !ok {
		return nil, ErrBinding
	}
	if consume == nil || g.ID == "" || g.TaskID == "" || g.AttemptID == "" || g.UserID == "" || g.WorkspaceID != s.workspace || g.ProjectID != s.project || !g.ExpiresAt.After(time.Now()) {
		return nil, ErrGrant
	}
	var values map[string]any
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	if !json.Valid(args) || dec.Decode(&values) != nil || values == nil || !validValue(t.input, values) {
		return nil, ErrArguments
	}
	normalized, err := json.Marshal(values)
	if err != nil {
		return nil, ErrArguments
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	used, err := consume(ctx, g, normalized, t.digest)
	if err != nil {
		return nil, err
	}
	if !used.ExpiresAt.Equal(g.ExpiresAt) || !used.ExpiresAt.After(time.Now()) {
		return nil, ErrGrant
	}
	used.ExpiresAt = g.ExpiresAt
	if used != g {
		return nil, ErrGrant
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r, err := s.client.CallTool(ctx, &sdk.CallToolParams{Name: t.name, Arguments: values, Meta: sdk.Meta{GrantMetaKey: used}})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || r == nil || r.IsError || r.NeedsInput() || r.Content == nil && r.StructuredContent == nil ||
		t.output != nil && !validValue(t.output, r.StructuredContent) {
		return nil, ErrUpstream
	}
	return json.Marshal(struct {
		Content    []sdk.Content `json:"content"`
		Structured any           `json:"structuredContent,omitempty"`
	}{r.Content, r.StructuredContent})
}

type transport struct {
	base  http.RoundTripper
	token string
}

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	if t.token != "" {
		req.Header.Set("Authorization", "Bearer "+t.token)
	}
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = http.MaxBytesReader(nil, resp.Body, 1<<20)
	return resp, nil
}
