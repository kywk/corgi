package gateway

import (
	"database/sql"
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/whippet/corgi/internal/protocol"
)

func validPushURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(raw) > 2048 || strings.ContainsAny(raw, "?#@") || u.String() != raw {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip == nil || publicPushIP(ip)
}

// pushAvailable is also the per-publication discovery check. The caller
// must already have resolved the effective publication.
func (op *operation) pushAvailable(alias string) (bool, error) {
	p := op.actor
	if !p.allows("read", alias) {
		return false, nil
	}
	rows, err := op.rows(`SELECT d.url FROM gateway_push_destinations d
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(d.workspace_id,d.project_id,d.publication_id)
 WHERE d.workspace_id=$1 AND d.project_id=$2 AND d.consumer_id=$3 AND p.alias=$4
 AND p.enabled AND d.enabled AND d.expires_at>clock_timestamp()`, p.WorkspaceID, p.ProjectID, p.consumerID, alias)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return false, err
		}
		if validPushURL(raw) {
			if route, _ := op.gateway.connectors.pushRoute(raw); route != "" && !op.gateway.connectors.Ready(op.ctx, route) {
				continue
			}
			return true, nil
		}
	}
	return false, rows.Err()
}

func (op *operation) protocolPush(alias, id, action string, cfg protocol.PushConfig) ([]protocol.PushConfig, error) {
	p := op.actor
	if p.consumerID == "" || p.principalID == "" || p.UserID != p.principalID {
		return nil, protocol.ErrAuth
	}
	if !slices.Contains(p.consumerActions, "read") {
		return nil, protocol.ErrDenied
	}
	if !p.allows("read", alias) {
		return nil, protocol.ErrMissing
	}
	switch action {
	case "create":
		if cfg.ID != "" || !validPushURL(cfg.URL) {
			return nil, protocol.ErrInvalid
		}
	case "get", "delete":
		if cfg.ID == "" {
			return nil, protocol.ErrInvalid
		}
	case "list":
		cfg.ID = ""
	default:
		return nil, protocol.ErrInvalid
	}
	entries, err := op.effectivePublications(Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ProjectID}, alias)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, protocol.ErrMissing
	}
	var pub, status string
	err = op.row(`SELECT t.publication_id,t.status FROM gateway_tasks t
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(t.workspace_id,t.project_id,t.publication_id)
 WHERE t.id=$1 AND t.workspace_id=$2 AND t.project_id=$3 AND t.consumer_id=$4
 AND t.principal_id=$5 AND t.user_id=$5 AND p.alias=$6 AND p.enabled FOR UPDATE OF t`,
		id, p.WorkspaceID, p.ProjectID, p.consumerID, p.principalID, alias).Scan(&pub, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, protocol.ErrMissing
	}
	if err != nil {
		return nil, err
	}
	if action == "create" {
		if (protocol.Task{Status: status}).Terminal() {
			return nil, protocol.ErrState
		}
		return op.createPush(id, pub, cfg.URL)
	}
	if action == "delete" {
		// Let the owner retire a registration even after destination expiry.
		var deleted string
		err = op.row(`WITH removed AS (
 UPDATE gateway_task_subscriptions SET cancelled_at=clock_timestamp()
 WHERE task_id=$1 AND id::text=$2 AND consumer_id=$3 AND principal_id=$4 AND user_id=$4
 AND workspace_id=$5 AND project_id=$6 AND cancelled_at IS NULL RETURNING id
 ), stopped AS (
 UPDATE gateway_task_deliveries SET state='cancelled',reason='cancelled',lease=NULL
 WHERE subscription_id IN (SELECT id FROM removed) AND state='pending')
 SELECT id FROM removed`, id, cfg.ID, p.consumerID, p.principalID, p.WorkspaceID, p.ProjectID).Scan(&deleted)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, protocol.ErrMissing
		}
		return nil, err
	}
	rows, err := op.rows(`SELECT id,url FROM gateway_active_push
 WHERE task_id=$1 AND workspace_id=$2 AND project_id=$3 AND consumer_id=$4 AND principal_id=$5
 AND user_id=$5 AND publication_id=$6 AND ($7='' OR id::text=$7) ORDER BY id`,
		id, p.WorkspaceID, p.ProjectID, p.consumerID, p.principalID, pub, cfg.ID)
	if err != nil {
		return nil, err
	}
	result, err := collect(rows, func(row scanner) (protocol.PushConfig, error) {
		var c protocol.PushConfig
		err := row.Scan(&c.ID, &c.URL)
		return c, err
	})
	if err == nil && action == "get" && len(result) == 0 {
		return nil, protocol.ErrMissing
	}
	return result, err
}

// event.Store.Subscribe and Cancel open independent transactions. Keep
// registration, initial outbox entry and resolveConsumer in the caller's tx,
// using the same task row lock and subscription limit as internal/event.
func (op *operation) createPush(id, pub, raw string) ([]protocol.PushConfig, error) {
	p := op.actor
	var dest string
	err := op.row(`SELECT id FROM gateway_push_destinations WHERE workspace_id=$1 AND project_id=$2
 AND consumer_id=$3 AND publication_id=$4 AND url=$5 AND enabled AND expires_at>clock_timestamp() FOR SHARE`,
		p.WorkspaceID, p.ProjectID, p.consumerID, pub, raw).Scan(&dest)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, protocol.ErrDenied
	}
	if err != nil {
		return nil, err
	}
	_, err = op.exec(`WITH retired AS (
 UPDATE gateway_task_subscriptions s SET cancelled_at=clock_timestamp()
 WHERE task_id=$1 AND cancelled_at IS NULL AND NOT EXISTS
 (SELECT FROM gateway_active_push a WHERE a.id=s.id) RETURNING id)
 UPDATE gateway_task_deliveries SET state='cancelled',reason='cancelled',lease=NULL
 WHERE subscription_id IN (SELECT id FROM retired) AND state='pending'`, id)
	if err != nil {
		return nil, err
	}
	var count int
	c := protocol.PushConfig{URL: raw}
	err = op.row(`SELECT count(*),coalesce(max(id::text) FILTER (WHERE destination_id=$2
 AND consumer_id=$3 AND principal_id=$4),'') FROM gateway_task_subscriptions
 WHERE task_id=$1 AND cancelled_at IS NULL`, id, dest, p.consumerID, p.principalID).Scan(&count, &c.ID)
	if err != nil {
		return nil, err
	}
	if c.ID != "" {
		return []protocol.PushConfig{c}, nil
	}
	if count >= 32 {
		return nil, protocol.ErrState
	}
	err = op.row(`INSERT INTO gateway_task_subscriptions
 (task_id,workspace_id,project_id,user_id,consumer_id,principal_id,destination_id,push_key_id)
 VALUES($1,$2,$3,$4,$5,$4,$6,nullif($7,'')) RETURNING id`,
		id, p.WorkspaceID, p.ProjectID, p.principalID, p.consumerID, dest, p.keyID).Scan(&c.ID)
	if err != nil {
		return nil, err
	}
	_, err = op.exec(`INSERT INTO gateway_task_deliveries(subscription_id,task_id,seq,event_id)
 SELECT $1,task_id,seq,event_id FROM gateway_task_events WHERE task_id=$2 ORDER BY seq DESC LIMIT 1`, c.ID, id)
	if err != nil {
		return nil, err
	}
	return []protocol.PushConfig{c}, nil
}
