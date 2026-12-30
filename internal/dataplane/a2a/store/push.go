package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/protocol"
)

func (s Tasks) Push(ctx context.Context, alias, id, action string, c protocol.PushConfig) ([]protocol.PushConfig, error) {
	if _, err := s.Get(ctx, alias, id, false); err != nil {
		return nil, err
	}
	prefix := events.TaskTopic(id) + ":"
	if c.ID == "" && action == "create" {
		c.ID = rand.Text()
	}
	if c.ID == "" && action != "list" {
		return nil, protocol.ErrInvalid
	}
	key := prefix + base64.RawURLEncoding.EncodeToString([]byte(c.ID))
	switch action {
	case "create":
		return s.createPush(ctx, id, key, c)
	case "delete":
		return nil, events.Store{Pool: s.Pool}.Delete(ctx, s.WorkspaceID, s.ProjectID, key)
	case "list", "get":
		return s.readPush(ctx, prefix, key, action)
	}
	return nil, protocol.ErrInvalid
}

func (s Tasks) createPush(ctx context.Context, id, key string, c protocol.PushConfig) ([]protocol.PushConfig, error) {
	if s.Issue == nil {
		return nil, protocol.ErrDenied
	}
	ref, _, err := s.Issue(ctx, catalog.Scope{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID}, key)
	if err != nil {
		return nil, err
	}
	err = events.Store{Pool: s.Pool}.Create(ctx, events.EventSubscription{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID, ID: key, Endpoint: c.URL, SecretRef: ref, Enabled: true, EventTypes: []string{events.TaskTopic(id)}})
	return []protocol.PushConfig{c}, err
}

func (s Tasks) readPush(ctx context.Context, prefix, key, action string) ([]protocol.PushConfig, error) {
	rows, err := s.Pool.Query(ctx, `SELECT subscription_id,endpoint FROM events_event_subscriptions WHERE workspace_id=$1 AND project_id=$2 AND starts_with(subscription_id,$3) AND ($4='list' OR subscription_id=$5) AND enabled ORDER BY subscription_id`, s.WorkspaceID, s.ProjectID, prefix, action, key)
	if err != nil {
		return nil, err
	}
	configs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (protocol.PushConfig, error) {
		var cfg protocol.PushConfig
		if err := row.Scan(&cfg.ID, &cfg.URL); err != nil {
			return cfg, err
		}
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(cfg.ID, prefix))
		cfg.ID = string(raw)
		return cfg, err
	})
	if err == nil && action == "get" && len(configs) == 0 {
		return nil, protocol.ErrMissing
	}
	return configs, err
}
