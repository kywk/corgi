package scheduler

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	r "github.com/redis/go-redis/v9"
)

type NodeKey struct{ WorkspaceID, NodeID string }
type Node struct {
	NodeKey
	Name         string
	Capacity     int
	Projects     []string
	Capabilities map[string]string
}

// RegisterNode provisions a new node. Heartbeats cannot change grants or capacity.
func (e *Engine) RegisterNode(ctx context.Context, n Node) error {
	if n.NodeID == "" || n.WorkspaceID == "" || n.Capacity < 1 {
		return ErrInvalid
	}
	return e.transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO scheduler_nodes(workspace_id,node_id,name,capacity,last_seen_at)
 VALUES ($1,$2,$3,$4,clock_timestamp())`, n.WorkspaceID, n.NodeID, n.Name, n.Capacity)
		if err != nil {
			return err
		}
		for _, project := range n.Projects {
			_, err = tx.Exec(ctx, `INSERT INTO scheduler_node_projects(workspace_id,project_id,node_id) VALUES ($1,$2,$3)`, n.WorkspaceID, project, n.NodeID)
			if err != nil {
				return err
			}
		}
		for cap, value := range n.Capabilities {
			_, err = tx.Exec(ctx, `INSERT INTO scheduler_node_capabilities(workspace_id,node_id,capability,value)
 VALUES ($1,$2,$3,$4)`, n.WorkspaceID, n.NodeID, cap, value)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (n NodeKey) route() string {
	b, _ := json.Marshal(n)
	return string(b)
}

func (e *Engine) Heartbeat(ctx context.Context, n NodeKey, instance string, ttl time.Duration) error {
	if instance == "" || ttl < time.Millisecond || e.Sessions.Client == nil {
		return ErrInvalid
	}
	tag, err := e.DB.Exec(ctx, `UPDATE scheduler_nodes SET last_seen_at=clock_timestamp()
 WHERE workspace_id=$1 AND node_id=$2 AND enabled`, n.WorkspaceID, n.NodeID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return e.Sessions.Register(ctx, n.route(), instance, ttl)
}

func (e *Engine) Listen(ctx context.Context, instance string, wake func(NodeKey), report func(error)) error {
	if instance == "" || e.Sessions.Client == nil || wake == nil || report == nil {
		return ErrInvalid
	}
	return e.Sessions.Listen(ctx, instance, func(id string) {
		var n NodeKey
		if err := json.Unmarshal([]byte(id), &n); err != nil {
			report(err)
			return
		}
		wake(n)
	}, report)
}

// Both dispatch and wakeup require every normalized key/value pair.
const eligible = `n.enabled AND n.workspace_id=t.workspace_id
 AND EXISTS (SELECT 1 FROM scheduler_node_projects p
 WHERE p.workspace_id=t.workspace_id AND p.project_id=t.publication_project_id AND p.node_id=n.node_id)
 AND NOT EXISTS (
 SELECT 1 FROM scheduler_task_requirements q
 WHERE q.workspace_id=t.workspace_id AND q.project_id=t.project_id AND q.task_id=t.task_id
 AND NOT EXISTS (SELECT 1 FROM scheduler_node_capabilities c
 WHERE c.workspace_id=n.workspace_id AND c.node_id=n.node_id
 AND c.capability=q.capability AND c.value=q.value))
 AND n.capacity > (SELECT count(*) FROM scheduler_task_attempts a
 WHERE a.workspace_id=n.workspace_id AND a.node_id=n.node_id AND a.finished_at IS NULL)`

// WakeOne is a hint. Consumers also poll after reconnects and missed publications.
func (e *Engine) WakeOne(ctx context.Context, k TaskKey) error {
	if e.Sessions.Client == nil {
		return ErrInvalid
	}
	rows, err := e.DB.Query(ctx, `SELECT n.node_id FROM scheduler_nodes n JOIN scheduler_tasks t ON `+eligible+`
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.task_id=$3 AND t.status='submitted'
 ORDER BY n.last_seen_at DESC NULLS LAST, n.node_id LIMIT 16`, k.WorkspaceID, k.ProjectID, k.TaskID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		route := NodeKey{k.WorkspaceID, id}.route()
		owner, err := e.Sessions.Owner(ctx, route)
		if errors.Is(err, r.Nil) {
			continue
		}
		if err != nil {
			return err
		}
		return e.Sessions.Wake(ctx, owner, route)
	}
	return nil
}

func (e *Engine) notify(ctx context.Context, k TaskKey) {
	if e.Sessions.Client == nil {
		return
	}
	if err := e.WakeOne(ctx, k); err != nil {
		slog.WarnContext(ctx, "scheduler wake failed", "error", err)
	}
}

const claimSQL = `SELECT ` + taskFields + ` FROM scheduler_tasks t JOIN scheduler_nodes n ON ` + eligible + `
 WHERE t.workspace_id=$1 AND n.node_id=$2 AND t.status='submitted'
 AND t.created_at > clock_timestamp()-$3::bigint * interval '1 microsecond'
 ORDER BY t.created_at,t.task_id LIMIT 1 FOR UPDATE OF t SKIP LOCKED`

// ClaimNextTask returns pgx.ErrNoRows when no work is available.
// Lock only this node before taking a fresh READ COMMITTED snapshot for capacity.
func (e *Engine) ClaimNextTask(ctx context.Context, n NodeKey, lease time.Duration) (Attempt, error) {
	if lease < time.Second || lease > 600*time.Second {
		return Attempt{}, ErrInvalid
	}
	var a Attempt
	err := e.transaction(ctx, func(tx pgx.Tx) error {
		return e.claim(ctx, tx, n, lease, &a)
	})
	if err != nil {
		return Attempt{}, err
	}
	return a, nil
}

func (e *Engine) claim(ctx context.Context, tx pgx.Tx, n NodeKey, lease time.Duration, a *Attempt) error {
	var id string
	if err := tx.QueryRow(ctx, `SELECT node_id FROM scheduler_nodes WHERE workspace_id=$1 AND node_id=$2
 AND enabled FOR NO KEY UPDATE SKIP LOCKED`, n.WorkspaceID, n.NodeID).Scan(&id); err != nil {
		return err
	}
	var err error
	a.Task, err = readTask(tx.QueryRow(ctx, claimSQL, n.WorkspaceID, n.NodeID, e.TaskTimeout.Microseconds()))
	if err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, `SELECT parts FROM scheduler_task_messages
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND role='user'
 ORDER BY created_at DESC,message_id DESC LIMIT 1`, a.WorkspaceID, a.ProjectID, a.TaskID).Scan(&a.Input); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalid
		}
		return err
	}
	if err = advance(ctx, tx, &a.Task, a.Version, Working); err != nil {
		return err
	}
	a.AttemptID, a.NodeID = rand.Text(), id
	return tx.QueryRow(ctx, `INSERT INTO scheduler_task_attempts
 (workspace_id,project_id,task_id,attempt_id,node_id,publication_project_id,lease_expires_at)
 VALUES ($1,$2,$3,$4,$5,$7,clock_timestamp()+$6::bigint * interval '1 microsecond') RETURNING lease_expires_at`,
		a.WorkspaceID, a.ProjectID, a.TaskID, a.AttemptID, id, lease.Microseconds(), a.PublicationProjectID).Scan(&a.LeaseExpiresAt)
}
