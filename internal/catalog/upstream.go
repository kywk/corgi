package catalog

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/audit"
)

type UpstreamAgent struct {
	Agent
	Alias          string
	ConnectionMode string
	Role           string
	Endpoint       string
	AuthType       string
	AuthConfig     json.RawMessage
	CredentialRef  string
	Capacity       int
	AgentCard      json.RawMessage
	// CardURL is where a direct Agent publishes its card, and FetchedCard what it
	// served there when this version was recorded. AgentCard may name another
	// endpoint. Both are empty when the card was not read from the Agent.
	CardURL, FetchedCard string
	RuntimeMeta          json.RawMessage
	Enabled              bool
	LastSeenAt           *time.Time
	Version              int64
	// Mounts are written with a version. Reads leave them empty: see AgentMounts.
	Mounts []mount.Ref
}

type UpstreamAgentUpdate struct {
	Scope
	AgentID            string
	ExpectedVersion    int64
	Name               *string
	Endpoint           *string
	AuthType           *string
	AuthConfig         json.RawMessage
	CredentialRef      *string
	ClearCredentialRef bool
	Capacity           *int
	AgentCard          json.RawMessage
	// A non-empty CardURL replaces the card source together with FetchedCard.
	CardURL, FetchedCard string
	Enabled              *bool
	// Mounts replaces the whole list. Nil keeps it.
	Mounts *[]mount.Ref
}

const upstreamColumns = `workspace_id,project_id,agent_id,alias,name,connection_mode,role,endpoint,auth_type,auth_config,coalesce(credential_ref,''),capacity,agent_card,card_url,fetched_card,runtime_meta,enabled,last_seen_at,version`

// CredentialAAD binds a sealed upstream credential to the Agent and endpoint it
// was entered for.
func CredentialAAD(q Scope, agentID, endpoint string) []byte {
	return []byte("catalog_upstream_agents\x00" + q.WorkspaceID + "\x00" + q.ProjectID + "\x00" + agentID + "\x00" + endpoint)
}

func validAuthType(t string) bool {
	return t == "none" || t == "bearer" || t == "api_key_header" || t == "oauth2_client_credentials"
}

func normalizeUpstream(a *UpstreamAgent) error {
	if a.AgentID == "" || strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.Alias) == "" || a.Alias == "." || a.Alias == ".." {
		return ErrInvalid
	}
	if a.ConnectionMode != "direct" && a.ConnectionMode != "outbound" {
		return ErrInvalid
	}
	if a.ConnectionMode == "direct" && strings.TrimSpace(a.Endpoint) == "" {
		return ErrInvalid
	}
	if a.Role == "" {
		a.Role = "worker"
	}
	if a.Role != "manager" && a.Role != "worker" {
		return ErrInvalid
	}
	if a.AuthType == "" {
		a.AuthType = "none"
	}
	if !validAuthType(a.AuthType) {
		return ErrInvalid
	}
	if a.Capacity == 0 {
		a.Capacity = 1
	}
	if a.Capacity < 1 {
		return ErrInvalid
	}
	if len(a.AgentCard) == 0 {
		a.AgentCard = json.RawMessage(`{}`)
	}
	if len(a.AuthConfig) == 0 {
		a.AuthConfig = json.RawMessage(`{}`)
	}
	if len(a.RuntimeMeta) == 0 {
		a.RuntimeMeta = json.RawMessage(`{}`)
	}
	if !json.Valid(a.AgentCard) || !json.Valid(a.AuthConfig) || !json.Valid(a.RuntimeMeta) {
		return ErrInvalid
	}
	return nil
}

func scanUpstreamAgent(row pgx.Row) (UpstreamAgent, error) {
	var a UpstreamAgent
	err := row.Scan(
		&a.WorkspaceID, &a.ProjectID, &a.AgentID, &a.Alias, &a.Name,
		&a.ConnectionMode, &a.Role, &a.Endpoint, &a.AuthType, &a.AuthConfig,
		&a.CredentialRef, &a.Capacity, &a.AgentCard, &a.CardURL, &a.FetchedCard, &a.RuntimeMeta,
		&a.Enabled, &a.LastSeenAt, &a.Version,
	)
	return a, err
}

// CreateUpstreamAgent atomically registers an upstream agent, records v1,
// and prepares an unpublished target/revision/member draft.
func (s Store) CreateUpstreamAgent(ctx context.Context, a UpstreamAgent) error {
	if err := normalizeUpstream(&a); err != nil {
		return err
	}
	if err := checkMountSupport(a); err != nil {
		return err
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		if err := checkMounts(ctx, tx, a, nil); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO catalog_upstream_agents
 (workspace_id,project_id,agent_id,alias,name,connection_mode,role,endpoint,auth_type,auth_config,credential_ref,capacity,agent_card,runtime_meta,card_url,fetched_card)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,nullif($11,''),$12,$13,$14,$15,$16)`,
			a.WorkspaceID, a.ProjectID, a.AgentID, a.Alias, a.Name, a.ConnectionMode, a.Role, a.Endpoint, a.AuthType, a.AuthConfig, a.CredentialRef, a.Capacity, a.AgentCard, a.RuntimeMeta, a.CardURL, a.FetchedCard)
		if err != nil {
			return err
		}
		a.Version = 1
		if err = insertAgentVersion(ctx, tx, a); err != nil {
			return err
		}
		for k, v := range a.Capabilities {
			if _, err = tx.Exec(ctx, "INSERT INTO catalog_agent_capabilities(workspace_id,project_id,agent_id,capability,value) VALUES($1,$2,$3,$4,$5)", a.WorkspaceID, a.ProjectID, a.AgentID, k, v); err != nil {
				return err
			}
		}
		if err = ensureDraftTarget(ctx, tx, PublishedTarget{Scope: a.Scope, Alias: a.Alias, AgentID: a.AgentID, Card: a.AgentCard}); err != nil {
			return err
		}
		a.Enabled = true
		return recordAgent(ctx, tx, a)
	})
}

// insertAgentVersion snapshots the Agent together with its mounts.
func insertAgentVersion(ctx context.Context, tx pgx.Tx, a UpstreamAgent) error {
	_, err := tx.Exec(ctx, `INSERT INTO catalog_upstream_agent_versions
 (workspace_id,project_id,agent_id,version,connection_mode,role,endpoint,agent_card,runtime_meta,card_url,fetched_card)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		a.WorkspaceID, a.ProjectID, a.AgentID, a.Version, a.ConnectionMode, a.Role, a.Endpoint, a.AgentCard, a.RuntimeMeta, a.CardURL, a.FetchedCard)
	if err != nil {
		return err
	}
	return insertMounts(ctx, tx, a)
}

// recordAgent reports whether a credential is stored, never its value.
func recordAgent(ctx context.Context, tx pgx.Tx, a UpstreamAgent) error {
	details := map[string]any{
		"agentId": a.AgentID, "name": a.Name, "connectionMode": a.ConnectionMode, "role": a.Role, "endpoint": a.Endpoint, "cardUrl": a.CardURL,
		"authType": a.AuthType, "credentialConfigured": a.CredentialRef != "", "capacity": a.Capacity, "enabled": a.Enabled, "revision": a.Version,
	}
	if a.Mounts != nil {
		details["resources"] = a.Mounts
	}
	return audit.Record(ctx, tx, audit.Change{WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID, Subject: a.Alias, Details: details})
}

func (s Store) GetUpstreamAgent(ctx context.Context, q Scope, agentID string) (UpstreamAgent, error) {
	if q.WorkspaceID == "" || q.ProjectID == "" || agentID == "" {
		return UpstreamAgent{}, ErrInvalid
	}
	a, err := scanUpstreamAgent(s.Pool.QueryRow(ctx, "SELECT "+upstreamColumns+" FROM catalog_upstream_agents WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3", q.WorkspaceID, q.ProjectID, agentID))
	if err != nil {
		return UpstreamAgent{}, err
	}
	rows, err := s.Pool.Query(ctx, "SELECT capability,value FROM catalog_agent_capabilities WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3", q.WorkspaceID, q.ProjectID, agentID)
	if err != nil {
		return UpstreamAgent{}, err
	}
	defer rows.Close()
	for rows.Next() {
		if a.Capabilities == nil {
			a.Capabilities = map[string]string{}
		}
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return UpstreamAgent{}, err
		}
		a.Capabilities[k] = v
	}
	return a, rows.Err()
}

func (s Store) ListUpstreamAgents(ctx context.Context, q Scope) ([]UpstreamAgent, error) {
	if q.WorkspaceID == "" || q.ProjectID == "" {
		return nil, ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, "SELECT "+upstreamColumns+" FROM catalog_upstream_agents WHERE workspace_id=$1 AND project_id=$2 ORDER BY created_at ASC, agent_id ASC", q.WorkspaceID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UpstreamAgent
	for rows.Next() {
		a, err := scanUpstreamAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func applyUpstreamUpdate(cur *UpstreamAgent, u UpstreamAgentUpdate) error {
	if u.Name != nil {
		if strings.TrimSpace(*u.Name) == "" {
			return ErrInvalid
		}
		cur.Name = *u.Name
	}
	if u.Endpoint != nil {
		if cur.ConnectionMode == "direct" && strings.TrimSpace(*u.Endpoint) == "" {
			return ErrInvalid
		}
		cur.Endpoint = *u.Endpoint
	}
	if u.AuthType != nil {
		if !validAuthType(*u.AuthType) {
			return ErrInvalid
		}
		cur.AuthType = *u.AuthType
	}
	if len(u.AuthConfig) > 0 {
		if !json.Valid(u.AuthConfig) {
			return ErrInvalid
		}
		cur.AuthConfig = u.AuthConfig
	}
	if u.ClearCredentialRef {
		cur.CredentialRef = ""
	} else if u.CredentialRef != nil {
		cur.CredentialRef = *u.CredentialRef
	}
	if u.Capacity != nil {
		if *u.Capacity < 1 {
			return ErrInvalid
		}
		cur.Capacity = *u.Capacity
	}
	if len(u.AgentCard) > 0 {
		if !json.Valid(u.AgentCard) {
			return ErrInvalid
		}
		cur.AgentCard = u.AgentCard
	}
	if u.CardURL != "" {
		cur.CardURL, cur.FetchedCard = u.CardURL, u.FetchedCard
	}
	if u.Enabled != nil {
		cur.Enabled = *u.Enabled
	}
	return nil
}

// UpdateUpstreamAgent leaves group rows free for concurrent membership checks,
// which take key-share locks on the Agent.
func (s Store) UpdateUpstreamAgent(ctx context.Context, u UpstreamAgentUpdate) (UpstreamAgent, error) {
	if u.WorkspaceID == "" || u.ProjectID == "" || u.AgentID == "" || u.ExpectedVersion < 1 {
		return UpstreamAgent{}, ErrInvalid
	}
	var updated UpstreamAgent
	err := s.write(ctx, func(tx pgx.Tx) error {
		cur, err := scanUpstreamAgent(tx.QueryRow(ctx, "SELECT "+upstreamColumns+" FROM catalog_upstream_agents WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3 FOR NO KEY UPDATE", u.WorkspaceID, u.ProjectID, u.AgentID))
		if err != nil {
			return err
		}
		if cur.Version != u.ExpectedVersion {
			return ErrConflict
		}
		if err := applyUpstreamUpdate(&cur, u); err != nil {
			return err
		}
		if err := updateMounts(ctx, tx, &cur, u.Mounts); err != nil {
			return err
		}
		nextVer := cur.Version + 1
		tag, err := tx.Exec(ctx, `UPDATE catalog_upstream_agents SET name=$4,endpoint=$5,auth_type=$6,auth_config=$7,credential_ref=nullif($8,''),capacity=$9,agent_card=$10,enabled=$11,version=$12,card_url=$14,fetched_card=$15
 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3 AND version=$13`,
			u.WorkspaceID, u.ProjectID, u.AgentID, cur.Name, cur.Endpoint, cur.AuthType, cur.AuthConfig, cur.CredentialRef, cur.Capacity, cur.AgentCard, cur.Enabled, nextVer, u.ExpectedVersion, cur.CardURL, cur.FetchedCard)
		if err := changed(tag.RowsAffected(), err); err != nil {
			return err
		}
		cur.Version = nextVer
		if err := insertAgentVersion(ctx, tx, cur); err != nil {
			return err
		}
		if err := refreshAgentPublications(ctx, tx, cur); err != nil {
			return err
		}
		updated = cur
		return recordAgent(ctx, tx, cur)
	})
	return updated, err
}

func (s Store) DeleteUpstreamAgent(ctx context.Context, q Scope, agentID string) error {
	if q.WorkspaceID == "" || q.ProjectID == "" || agentID == "" {
		return ErrInvalid
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		var alias string
		if err := tx.QueryRow(ctx, "SELECT alias FROM catalog_upstream_agents WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3 FOR UPDATE", q.WorkspaceID, q.ProjectID, agentID).Scan(&alias); err != nil {
			return err
		}
		var conflict bool
		err := tx.QueryRow(ctx, `SELECT
 EXISTS(SELECT 1 FROM scheduler_task_attempts WHERE workspace_id=$1 AND publication_project_id=$2 AND agent_id=$3)
 OR EXISTS(SELECT 1 FROM catalog_agent_group_members WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3)
 OR EXISTS(SELECT 1 FROM catalog_publication_members m JOIN catalog_published_targets t USING(workspace_id,project_id,alias)
  WHERE m.workspace_id=$1 AND m.project_id=$2 AND m.agent_id=$3
  AND (t.enabled OR EXISTS(SELECT 1 FROM governance_publish_reviews r WHERE r.workspace_id=m.workspace_id AND r.project_id=m.project_id AND r.alias=m.alias AND r.revision=m.revision AND r.status='approved')))`,
			q.WorkspaceID, q.ProjectID, agentID).Scan(&conflict)
		if err != nil {
			return err
		}
		if conflict {
			return ErrConflict
		}
		if err := purgeUpstreamAgent(ctx, tx, q, agentID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Change{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, Subject: alias, Details: map[string]any{"agentId": agentID}})
	})
}

func purgeUpstreamAgent(ctx context.Context, tx pgx.Tx, q Scope, agentID string) error {
	stmts := []string{
		`DELETE FROM governance_publish_reviews r USING catalog_published_targets t WHERE r.workspace_id=t.workspace_id AND r.project_id=t.project_id AND r.alias=t.alias AND t.workspace_id=$1 AND t.project_id=$2 AND t.agent_id=$3`,
		`DELETE FROM catalog_publication_members WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`,
		`DELETE FROM catalog_publication_versions v USING catalog_published_targets t WHERE v.workspace_id=t.workspace_id AND v.project_id=t.project_id AND v.alias=t.alias AND t.workspace_id=$1 AND t.project_id=$2 AND t.agent_id=$3`,
		`DELETE FROM catalog_published_targets WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`,
		`DELETE FROM catalog_agent_capabilities WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`,
		`DELETE FROM catalog_agent_version_resources WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`,
		`DELETE FROM scheduler_agent_credentials WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`,
		`DELETE FROM catalog_upstream_agent_versions WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`,
		`DELETE FROM catalog_upstream_agents WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(ctx, stmt, q.WorkspaceID, q.ProjectID, agentID); err != nil {
			return err
		}
	}
	return nil
}

func (s Store) UpdateAgentRuntime(ctx context.Context, q Scope, agentID string, card, runtimeMeta json.RawMessage, seenAt time.Time) error {
	if q.WorkspaceID == "" || q.ProjectID == "" || agentID == "" {
		return ErrInvalid
	}
	if len(card) > 0 && !json.Valid(card) {
		return ErrInvalid
	}
	if len(runtimeMeta) > 0 && !json.Valid(runtimeMeta) {
		return ErrInvalid
	}
	if seenAt.IsZero() {
		seenAt = time.Now().UTC()
	}
	var cardArg, metaArg any
	if len(card) > 0 {
		cardArg = card
	}
	if len(runtimeMeta) > 0 {
		metaArg = runtimeMeta
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE catalog_upstream_agents
 SET last_seen_at=$4, agent_card=coalesce($5,agent_card), runtime_meta=coalesce($6,runtime_meta)
 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`,
		q.WorkspaceID, q.ProjectID, agentID, seenAt, cardArg, metaArg)
	return changed(tag.RowsAffected(), err)
}

func (s Store) SetAgentEnabled(ctx context.Context, q Scope, id string, on bool) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		a, err := scanUpstreamAgent(tx.QueryRow(ctx, "UPDATE catalog_upstream_agents SET enabled=$4 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3 RETURNING "+upstreamColumns, q.WorkspaceID, q.ProjectID, id, on))
		if err != nil {
			return err
		}
		return recordAgent(ctx, tx, a)
	})
}
