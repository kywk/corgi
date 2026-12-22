package controlplane

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/scheduler"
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
		if err != nil {
			return Caller{}, err
		}
		if operation == "createSubproject" {
			create, err = store.CanCreateChild(ctx, identity.ProjectGrant{WorkspaceID: w, ClientID: key.ClientID, ProjectID: p.ProjectID}, create)
			if err != nil {
				return Caller{}, err
			}
		}
		if (operation == "listPublishedAgents" || operation == "getPublishedAgent") && !key.Allows("discover", "") {
			return Caller{}, identity.ErrDenied
		}
		for _, grant := range key.Policies {
			if grant != nil {
				create = create && grant.CreateSubproject
				aliases = restrictTargets(aliases, grant.Targets)
			}
		}
		return Caller{ClientRef: key.ClientRef, KeyID: key.KeyID, ProjectID: p.ProjectID, Aliases: aliases, CanCreate: create}, nil
	}
}

func restrictTargets(aliases map[string]bool, targets []string) map[string]bool {
	if len(targets) == 0 {
		return aliases
	}
	allowed := map[string]bool{}
	for _, name := range targets {
		if aliases == nil || aliases[name] {
			allowed[name] = true
		}
	}
	return allowed
}

// CatalogOperations translates project drafts into catalog definitions.
func CatalogOperations(store catalog.Store) map[string]Operation {
	createGroup := func(ctx context.Context, c Command) (any, error) {
		var draft struct {
			Alias, Name string
			AgentIDs    []string
		}
		if json.Unmarshal(c.Body, &draft) != nil || strings.TrimSpace(draft.Alias) == "" || strings.TrimSpace(draft.Name) == "" || len(draft.AgentIDs) == 0 {
			return nil, status(400)
		}
		q := catalog.Scope{WorkspaceID: c.Path["workspaceId"], ProjectID: c.Path["projectId"]}
		priorities := map[string]int{}
		for i, member := range draft.AgentIDs {
			priorities[member] = i
		}
		return map[string]any{"id": draft.Alias, "name": draft.Name, "alias": draft.Alias, "enabled": true, "published": false, "publicationRevision": 1, "publishableRevision": 1, "revision": 1, "agentIds": draft.AgentIDs},
			store.CreateGroup(ctx, catalog.AgentGroup{Scope: q, GroupID: draft.Alias, Name: draft.Name, Priorities: priorities})
	}
	return map[string]Operation{"createAgentGroup": createGroup}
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
		var body struct{ Reason string }
		if json.Unmarshal(c.Body, &body) != nil {
			return nil, status(400)
		}
		if err = store.Review(ctx, review.Target, governance.Decision{ID: id, Actor: c.Actor, Approve: approve, Reason: body.Reason}); err != nil {
			return nil, err
		}
		return map[string]any{"reviewId": id, "request": request, "requestedBy": review.RequestedBy, "status": decided.Status, "requestedAt": review.RequestedAt.UTC()}, nil
	}
}

func AuditEvents(store governance.Store) Operation {
	return func(ctx context.Context, c Command) (any, error) {
		w, p := c.Query.Get("workspaceId"), c.Query.Get("projectId")
		if w == "" {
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
		items := make([]any, 0, len(logs))
		for _, l := range logs {
			row := map[string]any{"id": l.AuditID, "workspaceId": l.WorkspaceID, "at": l.CreatedAt.UTC(), "action": l.Action, "subject": l.Subject, "outcome": "success", "actor": map[string]string{"kind": "human", "id": l.Actor}}
			if l.ProjectID != "" {
				row["projectId"] = l.ProjectID
			}
			items = append(items, row)
		}
		return map[string]any{"events": items}, err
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
			refs := make([]events.ProjectRef, len(allowed))
			for i, q := range allowed {
				refs[i] = events.ProjectRef(q)
			}
			list, err := store.ListProjects(ctx, refs)
			out := []any{}
			for _, s := range list {
				if !strings.HasPrefix(s.ID, "a2a:") {
					out = append(out, subscription(s))
				}
			}
			return out, err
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
				if err := events.ValidateEndpoint(ctx, req.URL); err != nil {
					return nil, err
				}
				s = events.EventSubscription{WorkspaceID: req.WorkspaceID, ProjectID: req.ProjectID, ID: id}
				if s.SecretRef, secret, err = issue(ctx, catalog.Scope{WorkspaceID: req.WorkspaceID, ProjectID: req.ProjectID}, id); err != nil {
					return nil, err
				}
			}
			s.Endpoint, s.Enabled, s.EventTypes = req.URL, req.Enabled, req.EventTypes
			if create {
				err = store.Create(ctx, s)
			} else {
				err = store.Update(ctx, s)
			}
			out := subscription(s)
			if create {
				out["secret"] = secret
			}
			return out, err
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

func credentialOperations(cfg UpstreamConfig) map[string]Operation {
	wrap := func(fn Operation) Operation {
		return func(ctx context.Context, c Command) (any, error) {
			if cfg.Credentials == nil {
				return nil, status(503)
			}
			return fn(ctx, c)
		}
	}
	issueOrRotate := func(rotate bool) Operation {
		return wrap(func(ctx context.Context, c Command) (any, error) {
			exp := time.Now().UTC().Add(365 * 24 * time.Hour)
			if len(c.Body) > 0 {
				var req struct{ ExpiresAt *time.Time }
				if json.Unmarshal(c.Body, &req) != nil {
					return nil, status(400)
				}
				if req.ExpiresAt != nil {
					exp = req.ExpiresAt.UTC()
				}
			}
			q, agentID := agentScope(c), c.Path["agentId"]
			key := scheduler.AgentKey{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, AgentID: agentID}
			var cr scheduler.AgentCredential
			var tok string
			var err error
			if rotate {
				cr, tok, err = cfg.Credentials.RotateAgentCredential(ctx, key, c.Path["credentialId"], "", exp)
			} else if _, err = cfg.Catalog.GetUpstreamAgent(ctx, q, agentID); err == nil {
				cr, tok, err = cfg.Credentials.IssueAgentCredential(ctx, key, "", exp)
			}
			return map[string]any{"credential": credDTO(cr), "token": tok}, err
		})
	}
	return map[string]Operation{
		"listUpstreamAgentCredentials": wrap(func(ctx context.Context, c Command) (any, error) {
			q, agentID := agentScope(c), c.Path["agentId"]
			if _, err := cfg.Catalog.GetUpstreamAgent(ctx, q, agentID); err != nil {
				return nil, err
			}
			creds, err := cfg.Credentials.ListAgentCredentials(ctx, scheduler.AgentKey{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, AgentID: agentID})
			items := make([]map[string]any, 0, len(creds))
			for _, cr := range creds {
				items = append(items, credDTO(cr))
			}
			return map[string]any{"items": items}, err
		}),
		"issueUpstreamAgentCredential": issueOrRotate(false), "rotateUpstreamAgentCredential": issueOrRotate(true),
		"revokeUpstreamAgentCredential": wrap(func(ctx context.Context, c Command) (any, error) {
			return nil, cfg.Credentials.RevokeAgentCredential(ctx, scheduler.AgentKey{WorkspaceID: c.Path["workspaceId"], ProjectID: c.Path["projectId"], AgentID: c.Path["agentId"]}, c.Path["credentialId"])
		}),
	}
}
func credDTO(c scheduler.AgentCredential) map[string]any {
	var rev *time.Time
	if c.RevokedAt != nil {
		t := c.RevokedAt.UTC()
		rev = &t
	}
	return map[string]any{"credentialId": c.CredentialID, "expiresAt": c.ExpiresAt.UTC(), "revokedAt": rev, "createdAt": c.CreatedAt.UTC()}
}

type AgentGroupDraft struct {
	Alias    string   `json:"alias"`
	Name     string   `json:"name"`
	AgentIDs []string `json:"agentIds"`
}
type AgentGroupDTO struct {
	ID                  string   `json:"id"`
	Revision            int64    `json:"revision"`
	Enabled             bool     `json:"enabled"`
	Published           bool     `json:"published"`
	PublicationRevision int64    `json:"publicationRevision"`
	PublishableRevision int64    `json:"publishableRevision,omitempty"`
	Alias               string   `json:"alias"`
	Name                string   `json:"name"`
	AgentIDs            []string `json:"agentIds"`
}
type GroupStore interface {
	ListGroups(context.Context, catalog.Scope) ([]AgentGroupDTO, error)
	GetGroup(context.Context, catalog.Scope, string) (AgentGroupDTO, error)
	UpdateGroup(context.Context, catalog.Scope, string, int64, AgentGroupDraft) (AgentGroupDTO, error)
}
type ReviewRequestDTO struct {
	TargetType string `json:"targetType"`
	TargetID   string `json:"targetId"`
	Revision   int64  `json:"revision"`
	Action     string `json:"action"`
	Reason     string `json:"reason"`
}
type ReleaseReviewDTO struct {
	ReviewID    string           `json:"reviewId"`
	Request     ReviewRequestDTO `json:"request"`
	RequestedBy string           `json:"requestedBy"`
	Status      string           `json:"status"`
	RequestedAt time.Time        `json:"requestedAt"`
	ReviewedBy  string           `json:"reviewedBy,omitempty"`
	ReviewedAt  *time.Time       `json:"reviewedAt,omitempty"`
	Decision    string           `json:"decisionReason,omitempty"`
}
type ReviewRepository interface {
	ResolveTargetAlias(context.Context, catalog.Scope, string, string) (string, error)
	ListReviews(context.Context, catalog.Scope) ([]ReleaseReviewDTO, error)
}
type CostBudgetStore interface {
	ListCosts(context.Context, string, url.Values) (any, error)
	GetTaskBudget(context.Context, string, url.Values) (any, error)
	PutTaskBudget(context.Context, string, json.RawMessage) (any, error)
	PutCostBudget(context.Context, catalog.Scope, string, json.RawMessage) (any, error)
}

func GroupOperations(store GroupStore) map[string]Operation {
	return map[string]Operation{
		"listAgentGroups": func(ctx context.Context, c Command) (any, error) {
			items, err := store.ListGroups(ctx, agentScope(c))
			if err == nil && items == nil {
				items = []AgentGroupDTO{}
			}
			return items, err
		},
		"getAgentGroup": func(ctx context.Context, c Command) (any, error) {
			return store.GetGroup(ctx, agentScope(c), c.Path["groupId"])
		},
		"updateAgentGroup": func(ctx context.Context, c Command) (any, error) {
			var req struct {
				ExpectedRevision int64
				Draft            AgentGroupDraft
			}
			if json.Unmarshal(c.Body, &req) != nil || req.ExpectedRevision < 1 || strings.TrimSpace(req.Draft.Alias) == "" || strings.TrimSpace(req.Draft.Name) == "" || len(req.Draft.AgentIDs) == 0 {
				return nil, status(400)
			}
			return store.UpdateGroup(ctx, agentScope(c), c.Path["groupId"], req.ExpectedRevision, req.Draft)
		},
	}
}
func ReviewOperations(gov governance.Store, repo ReviewRepository) map[string]Operation {
	return map[string]Operation{
		"requestReleaseReview": func(ctx context.Context, c Command) (any, error) {
			var req ReviewRequestDTO
			if json.Unmarshal(c.Body, &req) != nil || req.Revision < 1 {
				return nil, status(400)
			}
			q := agentScope(c)
			alias, err := repo.ResolveTargetAlias(ctx, q, req.TargetType, req.TargetID)
			if err != nil {
				return nil, err
			}
			id := rand.Text()
			err = gov.SubmitAction(ctx, governance.Target{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, Alias: alias, Revision: req.Revision}, governance.Submission{ID: id, Actor: c.Actor, Action: req.Action, Reason: req.Reason})
			return ReleaseReviewDTO{ReviewID: id, Request: req, RequestedBy: c.Actor, Status: "pending", RequestedAt: time.Now().UTC()}, err
		},
		"listReleaseReviews": func(ctx context.Context, c Command) (any, error) {
			items, err := repo.ListReviews(ctx, agentScope(c))
			if err == nil && items == nil {
				items = []ReleaseReviewDTO{}
			}
			return items, err
		},
	}
}
func CostBudgetOperations(store CostBudgetStore) map[string]Operation {
	return map[string]Operation{
		"listCosts": func(ctx context.Context, c Command) (any, error) { return store.ListCosts(ctx, c.Actor, c.Query) },
		"getTaskBudget": func(ctx context.Context, c Command) (any, error) {
			return store.GetTaskBudget(ctx, c.Path["workspaceId"], c.Query)
		},
		"putTaskBudget": func(ctx context.Context, c Command) (any, error) {
			return store.PutTaskBudget(ctx, c.Path["workspaceId"], c.Body)
		},
		"putCostBudget": func(ctx context.Context, c Command) (any, error) {
			return store.PutCostBudget(ctx, agentScope(c), c.Path["currency"], c.Body)
		},
	}
}
