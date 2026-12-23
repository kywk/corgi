package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

var ErrConflict = errors.New("catalog conflict or referenced resource")

type Agent struct {
	Scope
	AgentID, Name string
	Capabilities  map[string]string
}

type AgentGroup struct {
	Scope
	GroupID, Name string
	Priorities    map[string]int
}

type AgentResource struct {
	Scope
	AgentID, ResourceID string
	Version             int64
}

type Resource struct {
	Scope
	ResourceID, Kind, Name, ObjectKey, SHA256 string
}

type ResourcePolicy struct {
	Scope
	ResourceID           string
	Enabled, Inheritable bool
	Version              int64
}

type Alias = string
type PublishedTarget struct {
	Scope
	Alias            Alias
	AgentID, GroupID string
	Card             json.RawMessage
}

func (s Store) CreateGroup(ctx context.Context, g AgentGroup) error {
	if g.GroupID == "" || g.GroupID == "." || g.GroupID == ".." || strings.TrimSpace(g.Name) == "" || len(g.Priorities) == 0 {
		return ErrInvalid
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO catalog_agent_groups(workspace_id,project_id,group_id,name) VALUES($1,$2,$3,$4)", g.WorkspaceID, g.ProjectID, g.GroupID, g.Name)
		if err != nil {
			return err
		}
		for id, priority := range g.Priorities {
			if _, err = tx.Exec(ctx, "INSERT INTO catalog_agent_group_members(workspace_id,project_id,group_id,agent_id,priority) VALUES($1,$2,$3,$4,$5)", g.WorkspaceID, g.ProjectID, g.GroupID, id, priority); err != nil {
				return err
			}
		}
		if err = ensureDraftTarget(ctx, tx, PublishedTarget{Scope: g.Scope, Alias: g.GroupID, GroupID: g.GroupID, Card: json.RawMessage(`{}`)}); err != nil {
			return err
		}
		members := slices.SortedFunc(maps.Keys(g.Priorities), func(a, b string) int { return g.Priorities[a] - g.Priorities[b] })
		return recordGroup(ctx, tx, g.Scope, GroupInfo{ID: g.GroupID, Revision: 1, Name: g.Name, AgentIDs: members})
	})
}

// ensureDraftTarget reserves the alias. An alias already used by another Agent
// or group is a conflict.
func ensureDraftTarget(ctx context.Context, tx pgx.Tx, t PublishedTarget) error {
	tag, err := tx.Exec(ctx, `INSERT INTO catalog_published_targets(workspace_id,project_id,alias,agent_id,group_id,enabled)
 VALUES($1,$2,$3,nullif($4,''),nullif($5,''),false) ON CONFLICT DO NOTHING`, t.WorkspaceID, t.ProjectID, t.Alias, t.AgentID, t.GroupID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return insertSnapshot(ctx, tx, t.Scope, t.Alias, 1, t.Card)
}

// CreateTarget freezes the initial member versions. Governance enables it after review.
func (s Store) CreateTarget(ctx context.Context, t PublishedTarget) error {
	if strings.TrimSpace(t.Alias) == "" || t.Alias == "." || t.Alias == ".." || !json.Valid(t.Card) || (t.AgentID == "") == (t.GroupID == "") {
		return ErrInvalid
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		var curAgent, curGroup string
		var ver int64
		var enabled, reviewed bool
		err := tx.QueryRow(ctx, `SELECT coalesce(agent_id,''),coalesce(group_id,''),version,enabled,
 EXISTS(SELECT 1 FROM governance_publish_reviews r WHERE r.workspace_id=t.workspace_id AND r.project_id=t.project_id AND r.alias=t.alias AND r.revision=1)
 FROM catalog_published_targets t WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 FOR UPDATE`,
			t.WorkspaceID, t.ProjectID, t.Alias).Scan(&curAgent, &curGroup, &ver, &enabled, &reviewed)
		if err == nil {
			if enabled || reviewed || ver != 1 || curAgent != t.AgentID || curGroup != t.GroupID {
				return ErrConflict
			}
			tag, err := tx.Exec(ctx, `UPDATE catalog_publication_versions SET agent_card=$4
 WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 AND revision=1`, t.WorkspaceID, t.ProjectID, t.Alias, t.Card)
			if err != nil {
				return err
			}
			return changed(tag.RowsAffected(), err)
		}
		if err != pgx.ErrNoRows {
			return err
		}
		return ensureDraftTarget(ctx, tx, t)
	})
}
