package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
)

// KeyConsumer binds a trusted workspace resolver and per-client policy to
// identity's canonical project check. Policy cannot change the key's scope.
func KeyConsumer(store *identity.Store, directory Directory,
	workspace func(context.Context, string) (string, error),
	policy func(context.Context, identity.APIKey, string) (map[string]bool, bool, error),
) func(context.Context, string, string, string) (Caller, error) {
	return func(ctx context.Context, token, ref, operation string) (Caller, error) {
		w, err := workspace(ctx, token)
		if err != nil {
			return Caller{}, err
		}
		p, err := directory.Project(ctx, w, ref)
		if err != nil {
			return Caller{}, err
		}
		if p.WorkspaceID != w {
			return Caller{}, identity.ErrDenied
		}
		key, err := store.AuthenticateKey(ctx, identity.Scope{WorkspaceID: w, ProjectID: p.ProjectID}, token)
		if err != nil {
			return Caller{}, err
		}
		aliases, create, err := policy(ctx, key, operation)
		return Caller{ClientRef: key.ClientRef, KeyID: key.KeyID, ProjectID: p.ProjectID, Aliases: aliases, CanCreate: create}, err
	}
}

// CatalogOperations translates project drafts into catalog definitions.
// The resolver verifies the remote card and determines its execution endpoint.
func CatalogOperations(store catalog.Store, resolve func(context.Context, catalog.Scope, string) (string, json.RawMessage, error)) map[string]Operation {
	create := func(ctx context.Context, c Command) (any, error) {
		var draft struct {
			Alias, Name, CardURL, NodeID, ModelID string
			AgentIDs                              []string
		}
		if json.Unmarshal(c.Body, &draft) != nil || strings.TrimSpace(draft.Alias) == "" || strings.TrimSpace(draft.Name) == "" {
			return nil, status(400)
		}
		q := catalog.Scope{WorkspaceID: c.Path["workspaceId"], ProjectID: c.Path["projectId"]}
		id := uuid.NewString()
		agent := catalog.Agent{Scope: q, AgentID: id, Name: draft.Name, Capabilities: map[string]string{"alias": draft.Alias}}
		result := map[string]any{"id": id, "name": draft.Name, "alias": draft.Alias, "enabled": true, "revision": 1}
		switch c.Operation {
		case "createRemoteAgent":
			if resolve == nil {
				return nil, status(503)
			}
			endpoint, card, err := resolve(ctx, q, draft.CardURL)
			if err != nil {
				return nil, err
			}
			agent.Capabilities["cardUrl"] = draft.CardURL
			result["cardUrl"] = draft.CardURL
			return result, store.CreateRemoteAgent(ctx, catalog.RemoteAgent{Agent: agent, Endpoint: endpoint, Card: card})
		case "createManagedAgent":
			if draft.NodeID == "" || draft.ModelID == "" {
				return nil, status(400)
			}
			agent.Capabilities["nodeId"] = draft.NodeID
			agent.Capabilities["modelId"] = draft.ModelID
			result["nodeId"] = draft.NodeID
			result["modelId"] = draft.ModelID
			return result, store.CreateManagedAgent(ctx, catalog.ManagedAgent{Agent: agent})
		case "createAgentGroup":
			priorities := map[string]int{}
			for i, member := range draft.AgentIDs {
				priorities[member] = i
			}
			result["agentIds"] = draft.AgentIDs
			// Groups have no alias column. Use their project-scoped ID as the alias.
			result["id"] = draft.Alias
			return result, store.CreateGroup(ctx, catalog.AgentGroup{Scope: q, GroupID: draft.Alias, Name: draft.Name, Priorities: priorities})
		}
		return nil, status(404)
	}
	return map[string]Operation{"createRemoteAgent": create, "createManagedAgent": create, "createAgentGroup": create}
}

// ReviewDecision reads the original immutable request from the review
// repository. The reviewer cannot replace its alias, action or revision.
func ReviewDecision(store governance.Store, load func(context.Context, catalog.Scope, string) (governance.DualReview, json.RawMessage, error)) Operation {
	return func(ctx context.Context, c Command) (any, error) {
		q := catalog.Scope{WorkspaceID: c.Path["workspaceId"], ProjectID: c.Path["projectId"]}
		id := c.Path["reviewId"]
		review, request, err := load(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if review.WorkspaceID != q.WorkspaceID || review.ProjectID != q.ProjectID || review.ReviewID != id {
			return nil, identity.ErrDenied
		}
		approve := c.Operation == "approveReleaseReview"
		if !approve && c.Operation != "rejectReleaseReview" {
			return nil, status(400)
		}
		decided, err := review.Decide(c.Actor, approve)
		if err != nil {
			return nil, err
		}
		if err = store.Review(ctx, review.Target, id, c.Actor, approve); err != nil {
			return nil, err
		}
		return map[string]any{"reviewId": id, "request": request, "requestedBy": review.RequestedBy, "status": decided.Status}, nil
	}
}

func AuditEvents(store governance.Store) Operation {
	return func(ctx context.Context, c Command) (any, error) {
		w, p := c.Query.Get("workspaceId"), c.Query.Get("projectId")
		if w == "" || c.Query.Has("afterId") {
			return nil, status(400)
		}
		limit := 100
		if c.Query.Has("limit") {
			n, err := strconv.Atoi(c.Query.Get("limit"))
			if err != nil || n < 1 || n > 1000 {
				return nil, status(400)
			}
			limit = n
		}
		logs, err := store.AuditLogs(ctx, w, p, limit)
		if err != nil {
			return nil, err
		}
		items := make([]any, 0, len(logs))
		for _, l := range logs {
			row := map[string]any{"id": l.AuditID, "workspaceId": l.WorkspaceID, "at": l.CreatedAt, "action": l.Action, "outcome": "success", "actor": map[string]string{"kind": "human", "id": l.Actor}}
			if l.ProjectID != "" {
				row["projectId"] = l.ProjectID
			}
			items = append(items, row)
		}
		return map[string]any{"events": items}, nil
	}
}

func subscription(s events.EventSubscription) map[string]any {
	return map[string]any{"id": s.ID, "workspaceId": s.WorkspaceID, "projectId": s.ProjectID, "url": s.Endpoint, "enabled": s.Enabled, "eventTypes": s.EventTypes}
}

// SubscriptionOperations never exposes the secret reference. Secret creation
// is delegated to the deployment's event secret store.
func SubscriptionOperations(store events.Store, scopes func(context.Context, string) ([]catalog.Scope, error), issue func(context.Context, catalog.Scope, string) (ref, secret string, err error)) map[string]Operation {
	return map[string]Operation{
		"listEventSubscriptions": func(ctx context.Context, c Command) (any, error) {
			allowed, err := scopes(ctx, c.Actor)
			if err != nil {
				return nil, err
			}
			out := []any{}
			for _, q := range allowed {
				list, err := store.List(ctx, q.WorkspaceID, q.ProjectID)
				if err != nil {
					return nil, err
				}
				for _, s := range list {
					if !strings.HasPrefix(s.ID, "a2a:") {
						out = append(out, subscription(s))
					}
				}
			}
			return out, nil
		},
		"putConsumerEventSubscription": func(ctx context.Context, c Command) (any, error) {
			var req struct {
				WorkspaceID, ProjectID, URL string
				Enabled                     bool
				EventTypes                  []string
			}
			if json.Unmarshal(c.Body, &req) != nil || req.WorkspaceID == "" || req.ProjectID == "" || len(req.EventTypes) == 0 {
				return nil, status(400)
			}
			id := c.Path["id"]
			if strings.HasPrefix(id, "a2a:") {
				return nil, identity.ErrDenied
			}
			s, err := store.Get(ctx, req.WorkspaceID, req.ProjectID, id)
			create := errors.Is(err, pgx.ErrNoRows)
			if err != nil && !create {
				return nil, err
			}
			var secret string
			if create {
				if err = events.ValidateEndpoint(ctx, req.URL); err != nil {
					return nil, status(400)
				}
				s = events.EventSubscription{WorkspaceID: req.WorkspaceID, ProjectID: req.ProjectID, ID: id}
				s.SecretRef, secret, err = issue(ctx, catalog.Scope{WorkspaceID: req.WorkspaceID, ProjectID: req.ProjectID}, id)
				if err != nil {
					return nil, err
				}
			}
			s.Endpoint = req.URL
			s.Enabled = req.Enabled
			s.EventTypes = req.EventTypes
			if create {
				err = store.Create(ctx, s)
			} else {
				err = store.Update(ctx, s)
			}
			if err != nil {
				return nil, err
			}
			out := subscription(s)
			if create {
				out["secret"] = secret
			}
			return out, nil
		},
	}
}

// GrantWriter is implemented by identity.Store. Scope metadata (including
// alias and action restrictions) must be checked by the policy service.
type GrantWriter interface {
	ReplaceGrants(context.Context, identity.ClientRef, []string) error
	ReplaceKeyProjects(context.Context, identity.ClientRef, string, []string) error
}

// ReplaceProjects synchronizes identity scopes after resolving the lineage
// and checking the requested revision. Never infer a client from a key ID.
func (c Command) ReplaceProjects(ctx context.Context, store GrantWriter, client identity.ClientRef, keyID string) error {
	if client.WorkspaceID == "" || client.WorkspaceID != c.Path["workspaceId"] || client.ClientID == "" {
		return identity.ErrDenied
	}
	projects := make([]string, 0, len(c.Grants))
	for _, g := range c.Grants {
		if g.Enabled {
			projects = append(projects, g.ProjectID)
		}
	}
	switch c.Operation {
	case "putAccessClient":
		if client.ClientID != c.Path["accessClient"] || keyID != "" {
			return identity.ErrDenied
		}
		if c.Grants == nil {
			return identity.ErrInvalid
		}
		return store.ReplaceGrants(ctx, client, projects)
	case "updateGovernedWorkspaceKey":
		if keyID == "" {
			return identity.ErrInvalid
		}
		if c.Grants == nil {
			return nil
		}
		return store.ReplaceKeyProjects(ctx, client, keyID, projects)
	default:
		return identity.ErrInvalid
	}
}
