package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/identity"
)

// deliveryLimit bounds the history returned for one subscription.
const deliveryLimit = 200

// SubscriptionConfig connects event subscriptions to the caller's projects and
// to the deployment's secret store.
type SubscriptionConfig struct {
	Store  events.Store
	Scopes func(context.Context, string) ([]catalog.Scope, error)
	Issue  func(context.Context, catalog.Scope, string) (ref, secret string, err error)
}

// SubscriptionOperations never exposes the secret reference. Every operation
// that names a subscription or delivery only finds it in the caller's projects.
func SubscriptionOperations(cfg SubscriptionConfig) map[string]Operation {
	return map[string]Operation{
		"listEventSubscriptions":       cfg.list,
		"putConsumerEventSubscription": cfg.put,
		"rotateConsumerEventSecret":    cfg.rotate,
		"listConsumerEventDeliveries":  cfg.deliveries,
		"redeliverConsumerEvent":       cfg.redeliver,
	}
}

func subscription(s events.EventSubscription) map[string]any {
	return map[string]any{"id": s.ID, "workspaceId": s.WorkspaceID, "projectId": s.ProjectID, "url": s.Endpoint, "enabled": s.Enabled, "eventTypes": s.EventTypes}
}

func (cfg SubscriptionConfig) projects(ctx context.Context, actor string) ([]events.ProjectRef, error) {
	allowed, err := cfg.Scopes(ctx, actor)
	if err != nil {
		return nil, err
	}
	refs := make([]events.ProjectRef, len(allowed))
	for i, q := range allowed {
		refs[i] = events.ProjectRef(q)
	}
	return refs, nil
}

func (cfg SubscriptionConfig) list(ctx context.Context, c Command) (any, error) {
	refs, err := cfg.projects(ctx, c.Actor)
	if err != nil {
		return nil, err
	}
	list, err := cfg.Store.ListProjects(ctx, refs)
	out := []any{}
	for _, s := range list {
		if !strings.HasPrefix(s.ID, "a2a:") {
			out = append(out, subscription(s))
		}
	}
	return map[string]any{"items": out}, err
}

func (cfg SubscriptionConfig) put(ctx context.Context, c Command) (any, error) {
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
	s, err := cfg.Store.Get(ctx, req.WorkspaceID, req.ProjectID, id)
	create := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !create {
		return nil, err
	}
	if create {
		s = events.EventSubscription{WorkspaceID: req.WorkspaceID, ProjectID: req.ProjectID, ID: id}
	}
	s.Endpoint, s.Enabled, s.EventTypes = req.URL, req.Enabled, req.EventTypes
	if !create {
		return subscription(s), cfg.Store.Update(ctx, s)
	}
	return cfg.create(ctx, s)
}

func (cfg SubscriptionConfig) create(ctx context.Context, s events.EventSubscription) (any, error) {
	if err := events.ValidateEndpoint(ctx, s.Endpoint); err != nil {
		return nil, err
	}
	ref, secret, err := cfg.Issue(ctx, catalog.Scope{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID}, s.ID)
	if err != nil {
		return nil, err
	}
	s.SecretRef = ref
	out := subscription(s)
	out["secret"] = secret
	return out, cfg.Store.Create(ctx, s)
}

func (cfg SubscriptionConfig) find(ctx context.Context, c Command) (events.EventSubscription, error) {
	refs, err := cfg.projects(ctx, c.Actor)
	if err != nil {
		return events.EventSubscription{}, err
	}
	return cfg.Store.Find(ctx, refs, c.Path["id"])
}

func (cfg SubscriptionConfig) rotate(ctx context.Context, c Command) (any, error) {
	s, err := cfg.find(ctx, c)
	if err != nil {
		return nil, err
	}
	ref, secret, err := cfg.Issue(ctx, catalog.Scope{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID}, s.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"secret": secret}, cfg.Store.RotateSecret(ctx, s, ref)
}

func (cfg SubscriptionConfig) deliveries(ctx context.Context, c Command) (any, error) {
	s, err := cfg.find(ctx, c)
	if err != nil {
		return nil, err
	}
	list, err := cfg.Store.Deliveries(ctx, s, deliveryLimit)
	out := make([]any, 0, len(list))
	for _, d := range list {
		out = append(out, deliveryDTO(d))
	}
	return map[string]any{"deliveries": out}, err
}

func (cfg SubscriptionConfig) redeliver(ctx context.Context, c Command) (any, error) {
	refs, err := cfg.projects(ctx, c.Actor)
	if err != nil {
		return nil, err
	}
	d, err := cfg.Store.Redeliver(ctx, refs, c.Path["id"])
	return deliveryDTO(d), err
}

func deliveryDTO(d events.DeliveryRecord) map[string]any {
	out := map[string]any{"id": d.ID, "eventId": d.EventID, "status": d.Status, "attempts": d.Attempts, "lastStatus": d.LastStatus, "nextAttemptAt": nil}
	if d.NextAttemptAt != nil {
		out["nextAttemptAt"] = d.NextAttemptAt.UTC()
	}
	return out
}
