package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/scheduler"
)

const budgetGateKey = "corgi.internal/pending-budget"

type ParentTask struct {
	WorkspaceID          string
	ProjectID            string
	PublicationProjectID string
	TaskID               string
	ClientID             string
	Tenant               string
	ContextID            string
	Alias                string
	Revision             int64
	Status               scheduler.Status
	AttemptID            string
}

type WorkerRecord struct {
	WorkspaceID    string
	ProjectID      string
	AgentID        string
	Alias          string
	Name           string
	ConnectionMode string
	Role           string
	Endpoint       string
	AuthType       string
	AuthConfig     json.RawMessage
	CredentialRef  string
	Capacity       int
	AgentCard      json.RawMessage
	RuntimeMeta    json.RawMessage
	LastSeenAt     *time.Time
	PubAlias       string
	PubRevision    int64
	Amount         string
	Currency       string
}

type ActiveAttemptInfo struct {
	AttemptID            string
	AgentID              string
	PublicationProjectID string
	ConnectionMode       string
}

type ChildTaskRef struct {
	scheduler.Task
}

type ChildTaskSnapshot struct {
	Task      scheduler.Task
	Artifacts []*a2a.Artifact
	AgentMsg  json.RawMessage
	Receipt   *scheduler.Receipt
	Usage     *billing.UsageReport
}

// Store isolates all PostgreSQL persistence for manager dispatch.
type Store interface {
	VerifyActiveParentAttempt(ctx context.Context, agent scheduler.AgentKey, parentTaskID string) (ParentTask, error)
	ListAuthorizedScopes(ctx context.Context, workspaceID, projectID string) ([]string, error)
	ListWorkersInScopes(ctx context.Context, workspaceID string, projectIDs []string) ([]WorkerRecord, error)
	InspectAncestorChain(ctx context.Context, workspaceID, projectID, parentTaskID string, maxDepth int) ([]string, int, error)
	AttemptExistsInChain(ctx context.Context, workspaceID, projectID string, chain []string, agentID string) (bool, error)
	AdmitBudgetGate(ctx context.Context, r billing.Reservation, gate string) error
	GetTaskState(ctx context.Context, key scheduler.TaskKey) (ChildState, error)
	GetTaskSnapshot(ctx context.Context, key scheduler.TaskKey) (ChildTaskSnapshot, error)
	ListDirectChildren(ctx context.Context, workspaceID, projectID, parentTaskID string) ([]scheduler.Task, error)
	GetActiveAttempt(ctx context.Context, key scheduler.TaskKey) (ActiveAttemptInfo, bool, error)
	GetLatestAttemptAgent(ctx context.Context, key scheduler.TaskKey) (string, error)
	ListOpenReservations(ctx context.Context, key scheduler.TaskKey) ([]billing.Reservation, error)
}

type pgStore struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) Store {
	return pgStore{pool: pool}
}

func (s pgStore) VerifyActiveParentAttempt(ctx context.Context, agent scheduler.AgentKey, parentTaskID string) (ParentTask, error) {
	var p ParentTask
	err := s.pool.QueryRow(ctx, `SELECT t.workspace_id, t.project_id, t.publication_project_id, t.task_id,
 t.client_id, t.tenant, t.context_id, t.alias, t.revision, t.status, a.attempt_id
 FROM scheduler_tasks t
 JOIN scheduler_task_attempts a
   ON (a.workspace_id, a.project_id, a.task_id) = (t.workspace_id, t.project_id, t.task_id)
 WHERE t.workspace_id = $1 AND t.task_id = $2
   AND a.publication_project_id = $3 AND a.agent_id = $4 AND a.finished_at IS NULL`,
		agent.WorkspaceID, parentTaskID, agent.ProjectID, agent.AgentID).
		Scan(&p.WorkspaceID, &p.ProjectID, &p.PublicationProjectID, &p.TaskID,
			&p.ClientID, &p.Tenant, &p.ContextID, &p.Alias, &p.Revision, &p.Status, &p.AttemptID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ParentTask{}, ErrForbidden
	}
	if err != nil {
		return ParentTask{}, err
	}
	if p.Status != scheduler.Working {
		return ParentTask{}, ErrForbidden
	}
	return p, nil
}

func (s pgStore) ListAuthorizedScopes(ctx context.Context, workspaceID, projectID string) ([]string, error) {
	var parentID string
	err := s.pool.QueryRow(ctx, `SELECT coalesce(parent_project_id, '') FROM catalog_projects
 WHERE workspace_id = $1 AND project_id = $2 AND enabled AND archived_at IS NULL`,
		workspaceID, projectID).Scan(&parentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrForbidden
	}
	if err != nil {
		return nil, err
	}
	if parentID != "" && parentID != projectID {
		return []string{parentID, projectID}, nil
	}
	return []string{projectID}, nil
}

func (s pgStore) ListWorkersInScopes(ctx context.Context, workspaceID string, projectIDs []string) ([]WorkerRecord, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.workspace_id, a.project_id, a.agent_id, a.alias, a.name,
 a.connection_mode, a.role, a.endpoint, a.auth_type, a.auth_config,
 coalesce(a.credential_ref, ''), a.capacity, a.agent_card, a.runtime_meta, a.last_seen_at,
 coalesce(pt.alias, a.alias), coalesce(pv.revision, 0), coalesce(pv.agent_card, '{}'::jsonb)
 FROM catalog_upstream_agents a
 JOIN catalog_projects p ON p.workspace_id = a.workspace_id AND p.project_id = a.project_id
 LEFT JOIN catalog_published_targets pt
   ON pt.workspace_id = a.workspace_id AND pt.project_id = a.project_id AND pt.agent_id = a.agent_id
 LEFT JOIN LATERAL (
   SELECT v.revision, v.agent_card
   FROM catalog_publication_versions v
   WHERE v.workspace_id = a.workspace_id AND v.project_id = a.project_id AND v.alias = coalesce(pt.alias, a.alias)
   ORDER BY (v.revision = coalesce(pt.version, a.version)) DESC, v.revision DESC
   LIMIT 1
 ) pv ON true
 WHERE a.workspace_id = $1 AND a.project_id = ANY($2::text[]) AND a.role = 'worker' AND a.enabled
   AND p.enabled AND p.archived_at IS NULL
   AND NOT EXISTS (SELECT FROM catalog_publication_members m
     WHERE (m.workspace_id, m.project_id, m.agent_id) = (a.workspace_id, a.project_id, a.agent_id)
       AND m.alias = coalesce(pt.alias, a.alias) AND m.revision = pv.revision AND NOT `+catalog.UnrevokedMember+`)
 ORDER BY a.agent_id ASC`, workspaceID, projectIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkerRecord
	for rows.Next() {
		var w WorkerRecord
		var pubCard json.RawMessage
		if err := rows.Scan(&w.WorkspaceID, &w.ProjectID, &w.AgentID, &w.Alias, &w.Name,
			&w.ConnectionMode, &w.Role, &w.Endpoint, &w.AuthType, &w.AuthConfig,
			&w.CredentialRef, &w.Capacity, &w.AgentCard, &w.RuntimeMeta, &w.LastSeenAt,
			&w.PubAlias, &w.PubRevision, &pubCard); err != nil {
			return nil, err
		}
		var pricing struct {
			Amount   string `json:"amount"`
			Currency string `json:"currency"`
		}
		if len(pubCard) > 0 && json.Unmarshal(pubCard, &pricing) == nil {
			w.Amount = pricing.Amount
			w.Currency = pricing.Currency
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s pgStore) InspectAncestorChain(ctx context.Context, workspaceID, projectID, parentTaskID string, maxDepth int) ([]string, int, error) {
	rows, err := s.pool.Query(ctx, `WITH RECURSIVE chain AS (
 SELECT task_id, coalesce(parent_task_id, '') AS parent_task_id, 0 AS depth, ARRAY[task_id] AS path
 FROM scheduler_tasks
 WHERE workspace_id = $1 AND project_id = $2 AND task_id = $3
 UNION ALL
 SELECT t.task_id, coalesce(t.parent_task_id, ''), c.depth + 1, c.path || t.task_id
 FROM scheduler_tasks t
 JOIN chain c ON t.workspace_id = $1 AND t.project_id = $2 AND t.task_id = c.parent_task_id
 WHERE c.parent_task_id <> '' AND c.depth < $4 AND NOT (t.task_id = ANY(c.path))
)
SELECT task_id, depth FROM chain ORDER BY depth ASC`, workspaceID, projectID, parentTaskID, maxDepth)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var chain []string
	var maxSeen int
	for rows.Next() {
		var id string
		var depth int
		if err := rows.Scan(&id, &depth); err != nil {
			return nil, 0, err
		}
		chain = append(chain, id)
		if depth > maxSeen {
			maxSeen = depth
		}
	}
	return chain, maxSeen, rows.Err()
}

func (s pgStore) AttemptExistsInChain(ctx context.Context, workspaceID, projectID string, chain []string, agentID string) (bool, error) {
	if len(chain) == 0 || agentID == "" {
		return false, nil
	}
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM scheduler_task_attempts
 WHERE workspace_id = $1 AND project_id = $2 AND task_id = ANY($3::text[]) AND agent_id = $4
)`, workspaceID, projectID, chain, agentID).Scan(&exists)
	return exists, err
}

func (s pgStore) AdmitBudgetGate(ctx context.Context, r billing.Reservation, gate string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM scheduler_task_requirements q USING scheduler_tasks t
 WHERE t.workspace_id = $1 AND t.project_id = $2 AND t.task_id = $3 AND t.status = 'submitted'
 AND (q.workspace_id, q.project_id, q.task_id) = (t.workspace_id, t.project_id, t.task_id)
 AND q.capability = $4 AND q.value = $5 AND EXISTS (
   SELECT 1 FROM billing_budget_reservations b
   WHERE (b.workspace_id, b.project_id, b.task_id) = (t.workspace_id, t.project_id, t.task_id)
   AND b.reservation_id = $6 AND b.settled_at IS NULL AND b.expires_at > clock_timestamp()
 )`, r.WorkspaceID, r.ProjectID, r.TaskID, budgetGateKey, gate, r.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrBudgetExceeded
	}
	return nil
}

func (s pgStore) GetTaskSnapshot(ctx context.Context, key scheduler.TaskKey) (ChildTaskSnapshot, error) {
	var snap ChildTaskSnapshot
	err := s.pool.QueryRow(ctx, `SELECT workspace_id, project_id, task_id, coalesce(parent_task_id, ''),
 publication_project_id, client_id, tenant, context_id, alias, revision, version, status
 FROM scheduler_tasks WHERE workspace_id = $1 AND project_id = $2 AND task_id = $3`,
		key.WorkspaceID, key.ProjectID, key.TaskID).
		Scan(&snap.Task.WorkspaceID, &snap.Task.ProjectID, &snap.Task.TaskID, &snap.Task.ParentTaskID,
			&snap.Task.PublicationProjectID, &snap.Task.ClientID, &snap.Task.Tenant, &snap.Task.ContextID,
			&snap.Task.Alias, &snap.Task.Revision, &snap.Task.Version, &snap.Task.Status)
	if err != nil {
		return snap, err
	}
	arts, err := s.loadArtifacts(ctx, key)
	if err != nil {
		return snap, err
	}
	snap.Artifacts = arts
	snap.AgentMsg = s.loadLastAgentMessage(ctx, key)
	snap.Receipt = s.loadReceipt(ctx, key)
	snap.Usage = s.loadUsage(ctx, key)
	return snap, nil
}

func (s pgStore) loadArtifacts(ctx context.Context, key scheduler.TaskKey) ([]*a2a.Artifact, error) {
	rows, err := s.pool.Query(ctx, `SELECT artifact_id, part_kind, coalesce(object_key, ''),
 coalesce(parts, 'null'::jsonb), coalesce(media_type, '')
 FROM scheduler_task_artifacts
 WHERE workspace_id = $1 AND project_id = $2 AND task_id = $3
 ORDER BY created_at ASC, artifact_id ASC`, key.WorkspaceID, key.ProjectID, key.TaskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*a2a.Artifact
	for rows.Next() {
		var id, kind, objKey, media string
		var raw json.RawMessage
		if err := rows.Scan(&id, &kind, &objKey, &raw, &media); err != nil {
			return nil, err
		}
		if part := buildArtifactPart(kind, objKey, media, raw); part != nil {
			out = append(out, &a2a.Artifact{ID: a2a.ArtifactID(id), Parts: a2a.ContentParts{part}})
		}
	}
	return out, rows.Err()
}

func (s pgStore) loadLastAgentMessage(ctx context.Context, key scheduler.TaskKey) json.RawMessage {
	var msg json.RawMessage
	_ = s.pool.QueryRow(ctx, `SELECT parts FROM scheduler_task_messages
 WHERE workspace_id = $1 AND project_id = $2 AND task_id = $3 AND role = 'agent'
 ORDER BY created_at DESC, message_id DESC LIMIT 1`, key.WorkspaceID, key.ProjectID, key.TaskID).Scan(&msg)
	return msg
}

func (s pgStore) loadReceipt(ctx context.Context, key scheduler.TaskKey) *scheduler.Receipt {
	var r scheduler.Receipt
	err := s.pool.QueryRow(ctx, `SELECT receipt_id, task_id, attempt_id, agent_id, output_sha256, issued_at, jws
 FROM scheduler_execution_receipts
 WHERE workspace_id = $1 AND project_id = $2 AND task_id = $3
 ORDER BY issued_at DESC LIMIT 1`, key.WorkspaceID, key.ProjectID, key.TaskID).
		Scan(&r.ReceiptID, &r.TaskID, &r.AttemptID, &r.AgentID, &r.OutputSHA256, &r.IssuedAt, &r.JWS)
	if err != nil {
		return nil
	}
	return &r
}

func (s pgStore) loadUsage(ctx context.Context, key scheduler.TaskKey) *billing.UsageReport {
	var u billing.UsageReport
	err := s.pool.QueryRow(ctx, `SELECT coalesce(model_profile, ''), coalesce(input_tokens, 0),
 coalesce(output_tokens, 0), amount::text, currency
 FROM billing_cost_ledger
 WHERE workspace_id = $1 AND project_id = $2 AND task_id = $3
 ORDER BY created_at DESC LIMIT 1`, key.WorkspaceID, key.ProjectID, key.TaskID).
		Scan(&u.ModelProfile, &u.InputTokens, &u.OutputTokens, &u.EstimatedCost, &u.Currency)
	if err != nil {
		return nil
	}
	return &u
}

func (s pgStore) ListDirectChildren(ctx context.Context, workspaceID, projectID, parentTaskID string) ([]scheduler.Task, error) {
	rows, err := s.pool.Query(ctx, `SELECT workspace_id, project_id, task_id, coalesce(parent_task_id, ''),
 publication_project_id, client_id, tenant, context_id, alias, revision, version, status
 FROM scheduler_tasks
 WHERE workspace_id = $1 AND project_id = $2 AND parent_task_id = $3
 ORDER BY created_at ASC, task_id ASC`, workspaceID, projectID, parentTaskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []scheduler.Task
	for rows.Next() {
		var t scheduler.Task
		if err := rows.Scan(&t.WorkspaceID, &t.ProjectID, &t.TaskID, &t.ParentTaskID,
			&t.PublicationProjectID, &t.ClientID, &t.Tenant, &t.ContextID,
			&t.Alias, &t.Revision, &t.Version, &t.Status); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s pgStore) GetActiveAttempt(ctx context.Context, key scheduler.TaskKey) (ActiveAttemptInfo, bool, error) {
	var info ActiveAttemptInfo
	err := s.pool.QueryRow(ctx, `SELECT a.attempt_id, a.agent_id, a.publication_project_id, u.connection_mode
 FROM scheduler_task_attempts a
 JOIN catalog_upstream_agents u
   ON (u.workspace_id, u.project_id, u.agent_id) = (a.workspace_id, a.publication_project_id, a.agent_id)
 WHERE a.workspace_id = $1 AND a.project_id = $2 AND a.task_id = $3 AND a.finished_at IS NULL
 LIMIT 1`, key.WorkspaceID, key.ProjectID, key.TaskID).
		Scan(&info.AttemptID, &info.AgentID, &info.PublicationProjectID, &info.ConnectionMode)
	if errors.Is(err, pgx.ErrNoRows) {
		return ActiveAttemptInfo{}, false, nil
	}
	return info, err == nil, err
}

func (s pgStore) GetLatestAttemptAgent(ctx context.Context, key scheduler.TaskKey) (string, error) {
	var agentID string
	err := s.pool.QueryRow(ctx, `SELECT agent_id FROM scheduler_task_attempts
 WHERE workspace_id = $1 AND project_id = $2 AND task_id = $3
 ORDER BY (finished_at IS NULL) DESC, created_at DESC, finished_at DESC NULLS LAST, attempt_id DESC
 LIMIT 1`, key.WorkspaceID, key.ProjectID, key.TaskID).Scan(&agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoWorkerAvailable
	}
	return agentID, err
}

func (s pgStore) ListOpenReservations(ctx context.Context, key scheduler.TaskKey) ([]billing.Reservation, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT reservation_id
 FROM billing_budget_reservations
 WHERE workspace_id = $1 AND project_id = $2 AND task_id = $3 AND settled_at IS NULL`,
		key.WorkspaceID, key.ProjectID, key.TaskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []billing.Reservation
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, billing.Reservation{Task: billing.Task{WorkspaceID: key.WorkspaceID, ProjectID: key.ProjectID, TaskID: key.TaskID}, ID: id})
	}
	return out, rows.Err()
}
