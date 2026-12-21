package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/platform/redis"
)

// CheckSendLimit enforces US-3 project and API-key rate_limit_rps and max_concurrency.
func (s Tasks) CheckSendLimit(ctx context.Context, c a2a.Caller, isNewTask bool) error {
	if s.Pool == nil {
		return nil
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
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.checkRPS(ctx, c, projRPS, keyRPS); err != nil {
		return err
	}
	if isNewTask {
		return s.checkConcurrency(ctx, c, projMax, keyMax)
	}
	return nil
}

func (s Tasks) checkRPS(ctx context.Context, c a2a.Caller, projRPS, keyRPS int) error {
	if s.Redis == nil {
		return nil
	}
	if projRPS > 0 {
		ok, err := redis.Allow(ctx, s.Redis, "task-rps:proj:"+c.WorkspaceID+":"+c.ProjectID, projRPS, time.Second)
		if err != nil {
			return err
		}
		if !ok {
			return &a2a.RateLimitError{Reason: "project rate limit exceeded", RetryAfter: 1}
		}
	}
	if keyRPS > 0 && c.KeyID != "" {
		ok, err := redis.Allow(ctx, s.Redis, "task-rps:key:"+c.WorkspaceID+":"+c.KeyID, keyRPS, time.Second)
		if err != nil {
			return err
		}
		if !ok {
			return &a2a.RateLimitError{Reason: "api key rate limit exceeded", RetryAfter: 1}
		}
	}
	return nil
}

func (s Tasks) checkConcurrency(ctx context.Context, c a2a.Caller, projMax, keyMax int) error {
	if projMax > 0 {
		var active int
		if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM scheduler_tasks
 WHERE workspace_id=$1 AND project_id=$2 AND status IN ('submitted','working','input-required')`,
			c.WorkspaceID, c.ProjectID).Scan(&active); err != nil {
			return err
		}
		if active >= projMax {
			return &a2a.RateLimitError{Reason: "project concurrency limit exceeded", RetryAfter: 1}
		}
	}
	if keyMax > 0 && c.KeyID != "" {
		var active int
		if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM scheduler_tasks
 WHERE workspace_id=$1 AND project_id=$2 AND client_id=$3 AND status IN ('submitted','working','input-required')`,
			c.WorkspaceID, c.ProjectID, c.ClientID).Scan(&active); err != nil {
			return err
		}
		if active >= keyMax {
			return &a2a.RateLimitError{Reason: "api key concurrency limit exceeded", RetryAfter: 1}
		}
	}
	return nil
}
