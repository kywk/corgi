package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
)

type limits struct{ project, client int }
type limitReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (s Tasks) requestLimits(ctx context.Context, c a2a.Caller) (limits, error) {
	if s.Pool == nil {
		return limits{}, nil
	}
	var projRPS, projMax, keyRPS, keyMax int
	err := s.Pool.QueryRow(ctx, `SELECT
 coalesce(p.rate_limit_rps,0),coalesce(p.max_concurrency,0),
 coalesce(k.rate_limit_rps,0),coalesce(k.max_concurrency,0)
 FROM catalog_projects p
 LEFT JOIN identity_api_keys k ON k.workspace_id=p.workspace_id AND k.client_id=$3 AND k.key_id=$4
 WHERE p.workspace_id=$1 AND p.project_id=$2`,
		c.WorkspaceID, c.ProjectID, c.ClientID, c.KeyID).Scan(&projRPS, &projMax, &keyRPS, &keyMax)

	if errors.Is(err, pgx.ErrNoRows) {
		return limits{}, nil
	}
	if err != nil {
		return limits{}, err
	}
	if c.KeyID == "" {
		keyMax = 0
	}
	return limits{projMax, keyMax}, s.checkRPS(ctx, c, projRPS, keyRPS)
}

func (s Tasks) CheckSendLimit(ctx context.Context, c a2a.Caller, isNewTask bool) error {
	l, err := s.requestLimits(ctx, c)
	if err != nil || !isNewTask {
		return err
	}
	return l.check(ctx, s.Pool, c)
}

// PrepareInitial always accounts for the request rate. Only the winning
// submission checks capacity, under a transaction-scoped project lock.
// READ COMMITTED takes a fresh snapshot after waiting for the previous writer.
func (s Tasks) PrepareInitial(ctx context.Context, c a2a.Caller) (scheduler.Admission, error) {
	l, err := s.requestLimits(ctx, c)
	if err != nil || l == (limits{}) {
		return nil, err
	}
	return func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1),hashtext($2))`, c.WorkspaceID, c.ProjectID); err != nil {
			return err
		}
		return l.check(ctx, tx, c)
	}, nil
}

func (s Tasks) checkRPS(ctx context.Context, c a2a.Caller, projRPS, keyRPS int) error {
	if s.Redis == nil {
		return nil
	}
	if projRPS > 0 {
		ok, err := redis.Allow(ctx, s.Redis, s.Keys.Of("rate:task-rps:proj:"+c.WorkspaceID+":"+c.ProjectID), projRPS, time.Second)
		if err != nil {
			return err
		}
		if !ok {
			return &a2a.RateLimitError{Reason: "project rate limit exceeded", RetryAfter: 1}
		}
	}
	if keyRPS > 0 && c.KeyID != "" {
		ok, err := redis.Allow(ctx, s.Redis, s.Keys.Of("rate:task-rps:key:"+c.WorkspaceID+":"+c.KeyID), keyRPS, time.Second)
		if err != nil {
			return err
		}
		if !ok {
			return &a2a.RateLimitError{Reason: "api key rate limit exceeded", RetryAfter: 1}
		}
	}
	return nil
}

func (l limits) check(ctx context.Context, db limitReader, c a2a.Caller) error {
	if l == (limits{}) {
		return nil
	}
	var project, client int
	err := db.QueryRow(ctx, `SELECT count(*), count(*) FILTER(WHERE client_id=$3)
 FROM scheduler_tasks WHERE workspace_id=$1 AND project_id=$2
 AND status IN ('submitted','working','input-required')`, c.WorkspaceID, c.ProjectID, c.ClientID).Scan(&project, &client)
	if err != nil {
		return err
	}
	if l.project > 0 && project >= l.project {
		return &a2a.RateLimitError{Reason: "project concurrency limit exceeded", RetryAfter: 1}
	}
	if l.client > 0 && client >= l.client {
		return &a2a.RateLimitError{Reason: "api key concurrency limit exceeded", RetryAfter: 1}
	}
	return nil
}
