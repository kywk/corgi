package catalog

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/audit"
)

type GroupDraft struct {
	Alias    string   `json:"alias"`
	Name     string   `json:"name"`
	AgentIDs []string `json:"agentIds"`
}

type GroupInfo struct {
	ID       string   `json:"id"`
	Revision int64    `json:"revision"`
	Enabled  bool     `json:"enabled"`
	Alias    string   `json:"alias"`
	Name     string   `json:"name"`
	AgentIDs []string `json:"agentIds"`
}

func (s Store) ListGroups(ctx context.Context, q Scope) ([]GroupInfo, error) {
	if strings.TrimSpace(q.WorkspaceID) == "" || strings.TrimSpace(q.ProjectID) == "" {
		return nil, ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, `SELECT g.group_id,g.version,g.enabled,g.group_id,g.name,
 coalesce(array_agg(m.agent_id ORDER BY m.priority ASC,m.agent_id ASC) FILTER (WHERE m.agent_id IS NOT NULL),'{}')
 FROM catalog_agent_groups g LEFT JOIN catalog_agent_group_members m USING(workspace_id,project_id,group_id)
 WHERE g.workspace_id=$1 AND g.project_id=$2
 GROUP BY g.workspace_id,g.project_id,g.group_id,g.version,g.enabled,g.name,g.created_at
 ORDER BY g.created_at ASC,g.group_id ASC`, q.WorkspaceID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[GroupInfo])
	if err == nil && items == nil {
		items = []GroupInfo{}
	}
	return items, err
}

func (s Store) GetGroup(ctx context.Context, q Scope, id string) (GroupInfo, error) {
	if strings.TrimSpace(q.WorkspaceID) == "" || strings.TrimSpace(q.ProjectID) == "" || strings.TrimSpace(id) == "" {
		return GroupInfo{}, ErrInvalid
	}
	var g GroupInfo
	err := s.Pool.QueryRow(ctx, `SELECT g.group_id,g.version,g.enabled,g.group_id,g.name,
 coalesce(array_agg(m.agent_id ORDER BY m.priority ASC,m.agent_id ASC) FILTER (WHERE m.agent_id IS NOT NULL),'{}')
 FROM catalog_agent_groups g LEFT JOIN catalog_agent_group_members m USING(workspace_id,project_id,group_id)
 WHERE g.workspace_id=$1 AND g.project_id=$2 AND g.group_id=$3
 GROUP BY g.workspace_id,g.project_id,g.group_id,g.version,g.enabled,g.name`, q.WorkspaceID, q.ProjectID, id).
		Scan(&g.ID, &g.Revision, &g.Enabled, &g.Alias, &g.Name, &g.AgentIDs)
	return g, err
}

func validateGroupUpdate(q Scope, id string, expectedRev int64, draft GroupDraft) error {
	if strings.TrimSpace(q.WorkspaceID) == "" || strings.TrimSpace(q.ProjectID) == "" || strings.TrimSpace(id) == "" || expectedRev < 1 {
		return ErrInvalid
	}
	if strings.TrimSpace(draft.Name) == "" || len(draft.AgentIDs) == 0 {
		return ErrInvalid
	}
	seen := make(map[string]struct{}, len(draft.AgentIDs))
	for _, aid := range draft.AgentIDs {
		if strings.TrimSpace(aid) == "" {
			return ErrInvalid
		}
		if _, dup := seen[aid]; dup {
			return ErrInvalid
		}
		seen[aid] = struct{}{}
	}
	return nil
}

func replaceGroupMembers(ctx context.Context, tx pgx.Tx, q Scope, id string, agentIDs []string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM catalog_agent_group_members WHERE workspace_id=$1 AND project_id=$2 AND group_id=$3`, q.WorkspaceID, q.ProjectID, id); err != nil {
		return err
	}
	for i, aid := range agentIDs {
		if _, err := tx.Exec(ctx, `INSERT INTO catalog_agent_group_members(workspace_id,project_id,group_id,agent_id,priority) VALUES($1,$2,$3,$4,$5)`,
			q.WorkspaceID, q.ProjectID, id, aid, i); err != nil {
			return err
		}
	}
	return nil
}

func (s Store) UpdateGroup(ctx context.Context, q Scope, id string, expectedRev int64, draft GroupDraft) (GroupInfo, error) {
	if err := validateGroupUpdate(q, id, expectedRev, draft); err != nil {
		return GroupInfo{}, err
	}
	var out GroupInfo
	err := s.write(ctx, func(tx pgx.Tx) error {
		var curVer int64
		var enabled bool
		if err := tx.QueryRow(ctx, `SELECT version,enabled FROM catalog_agent_groups WHERE workspace_id=$1 AND project_id=$2 AND group_id=$3 FOR UPDATE`,
			q.WorkspaceID, q.ProjectID, id).Scan(&curVer, &enabled); err != nil {
			return err
		}
		if curVer != expectedRev {
			return ErrConflict
		}
		nextVer := curVer + 1
		if _, err := tx.Exec(ctx, `UPDATE catalog_agent_groups SET name=$4,version=$5 WHERE workspace_id=$1 AND project_id=$2 AND group_id=$3`,
			q.WorkspaceID, q.ProjectID, id, draft.Name, nextVer); err != nil {
			return err
		}
		if err := replaceGroupMembers(ctx, tx, q, id, draft.AgentIDs); err != nil {
			return err
		}
		states, err := publicationStates(ctx, tx, q, "", id)
		if err != nil {
			return err
		}
		if err := snapshotPublications(ctx, tx, q, states, nextVer); err != nil {
			return err
		}
		out = GroupInfo{ID: id, Revision: nextVer, Enabled: enabled, Alias: id, Name: draft.Name, AgentIDs: append([]string(nil), draft.AgentIDs...)}
		return recordGroup(ctx, tx, q, out)
	})
	return out, err
}

func recordGroup(ctx context.Context, tx pgx.Tx, q Scope, g GroupInfo) error {
	return audit.Record(ctx, tx, audit.Change{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, Subject: g.ID,
		Details: map[string]any{"name": g.Name, "agentIds": g.AgentIDs, "revision": g.Revision}})
}

func (s Store) ResolveTargetAlias(ctx context.Context, q Scope, targetType, targetID string) (string, error) {
	if strings.TrimSpace(q.WorkspaceID) == "" || strings.TrimSpace(q.ProjectID) == "" || strings.TrimSpace(targetID) == "" {
		return "", ErrInvalid
	}
	var query string
	switch targetType {
	case "upstreamAgent":
		query = `SELECT alias FROM catalog_published_targets WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`
	case "group":
		query = `SELECT alias FROM catalog_published_targets WHERE workspace_id=$1 AND project_id=$2 AND group_id=$3`
	default:
		return "", ErrInvalid
	}
	var alias string
	err := s.Pool.QueryRow(ctx, query, q.WorkspaceID, q.ProjectID, targetID).Scan(&alias)
	return alias, err
}
