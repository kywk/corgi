package catalog

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/jackc/pgx/v5"
)

// Publication is the revision consumers reach through an alias. Later edits
// never move a reviewed target. Publishable is the revision a publish review
// must name, or zero when the current content is already approved.
type Publication struct {
	Revision, Publishable int64
	Live                  bool
}

// Publications returns the publish state of a project's targets by alias. An
// empty alias selects every target.
func (s Store) Publications(ctx context.Context, q Scope, alias string) (map[string]Publication, error) {
	if q.WorkspaceID == "" || q.ProjectID == "" {
		return nil, ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, `SELECT t.alias,t.version,t.enabled,
 CASE WHEN latest.revision>t.version THEN latest.revision
 WHEN EXISTS(SELECT FROM governance_publish_reviews r WHERE (r.workspace_id,r.project_id,r.alias,r.revision)=(t.workspace_id,t.project_id,t.alias,t.version) AND r.status='approved') THEN 0
 ELSE t.version END
 FROM catalog_published_targets t CROSS JOIN LATERAL (
  SELECT max(v.revision) AS revision FROM catalog_publication_versions v
  WHERE v.workspace_id=t.workspace_id AND v.project_id=t.project_id AND v.alias=t.alias) latest
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND ($3='' OR t.alias=$3)`, q.WorkspaceID, q.ProjectID, alias)
	if err != nil {
		return nil, err
	}
	out := map[string]Publication{}
	var key string
	var p Publication
	_, err = pgx.ForEachRow(rows, []any{&key, &p.Revision, &p.Live, &p.Publishable}, func() error {
		out[key] = p
		return nil
	})
	return out, err
}

// targetMembers lists what target t would serve if it were published now.
const targetMembers = `SELECT a.agent_id,a.endpoint,a.agent_card,a.card_url,a.fetched_card,` + mountList + ` AS mounts,a.version,coalesce(gm.priority,0) AS priority
 FROM catalog_upstream_agents a LEFT JOIN catalog_agent_group_members gm
 ON (gm.workspace_id,gm.project_id,gm.agent_id,gm.group_id)=(a.workspace_id,a.project_id,a.agent_id,t.group_id)
 WHERE a.workspace_id=t.workspace_id AND a.project_id=t.project_id AND (a.agent_id=t.agent_id OR gm.group_id IS NOT NULL)`

const pinnedMembers = `SELECT m.agent_id,a.endpoint,a.agent_card,a.card_url,a.fetched_card,` + mountList + ` AS mounts,m.priority
 FROM catalog_publication_members m JOIN catalog_upstream_agent_versions a
 ON (a.workspace_id,a.project_id,a.agent_id,a.version)=(m.workspace_id,m.project_id,m.agent_id,m.agent_version)
 WHERE (m.workspace_id,m.project_id,m.alias,m.revision)=(t.workspace_id,t.project_id,t.alias,latest.revision)`

// publicationState describes one target after its Agent or group was edited.
type publicationState struct {
	Alias string
	Card  json.RawMessage
	// Draft targets were never submitted or were rejected.
	Draft bool
	// Changed reports content that differs from the newest snapshot.
	Changed bool
}

// publicationStates locks the targets first, so a review submitted at the same
// time is visible to the query that follows.
func publicationStates(ctx context.Context, tx pgx.Tx, q Scope, agentID, groupID string) ([]publicationState, error) {
	const owned = `t.workspace_id=$1 AND t.project_id=$2 AND (t.agent_id=nullif($3,'') OR t.group_id=nullif($4,''))`
	args := []any{q.WorkspaceID, q.ProjectID, agentID, groupID}
	if _, err := tx.Exec(ctx, "SELECT FROM catalog_published_targets t WHERE "+owned+" ORDER BY t.alias FOR UPDATE", args...); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT t.alias,latest.agent_card,
 NOT t.enabled AND NOT EXISTS(SELECT FROM governance_publish_reviews r
  WHERE (r.workspace_id,r.project_id,r.alias)=(t.workspace_id,t.project_id,t.alias) AND r.revision>=t.version AND r.status IN ('pending','approved')),
 EXISTS((SELECT agent_id,endpoint,agent_card,card_url,fetched_card,mounts,priority FROM (`+targetMembers+`) next EXCEPT `+pinnedMembers+`)
  UNION ALL (`+pinnedMembers+` EXCEPT SELECT agent_id,endpoint,agent_card,card_url,fetched_card,mounts,priority FROM (`+targetMembers+`) next))
 FROM catalog_published_targets t CROSS JOIN LATERAL (
  SELECT v.revision,v.agent_card FROM catalog_publication_versions v
  WHERE (v.workspace_id,v.project_id,v.alias)=(t.workspace_id,t.project_id,t.alias) ORDER BY v.revision DESC LIMIT 1) latest
 WHERE `+owned+` ORDER BY t.alias`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[publicationState])
}

func insertSnapshot(ctx context.Context, tx pgx.Tx, q Scope, alias string, revision int64, card json.RawMessage) error {
	if _, err := tx.Exec(ctx, `INSERT INTO catalog_publication_versions(workspace_id,project_id,alias,revision,agent_card)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, q.WorkspaceID, q.ProjectID, alias, revision, card); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO catalog_publication_members(workspace_id,project_id,alias,revision,agent_id,agent_version,priority)
 SELECT t.workspace_id,t.project_id,t.alias,$4,next.agent_id,next.version,next.priority
 FROM catalog_published_targets t CROSS JOIN LATERAL (`+targetMembers+`) next
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.alias=$3 ON CONFLICT DO NOTHING`, q.WorkspaceID, q.ProjectID, alias, revision)
	return err
}

// snapshotPublications records what the edited Agent or group would publish as
// revision next. Drafts follow every edit. A reviewed target keeps serving its
// own revision and gains a candidate only when its content changed.
func snapshotPublications(ctx context.Context, tx pgx.Tx, q Scope, states []publicationState, next int64) error {
	for _, t := range states {
		if !t.Draft && !t.Changed {
			continue
		}
		if err := insertSnapshot(ctx, tx, q, t.Alias, next, t.Card); err != nil {
			return err
		}
		if !t.Draft {
			continue
		}
		if _, err := tx.Exec(ctx, "UPDATE catalog_published_targets SET version=$4 WHERE workspace_id=$1 AND project_id=$2 AND alias=$3",
			q.WorkspaceID, q.ProjectID, t.Alias, next); err != nil {
			return err
		}
	}
	return nil
}

func refreshAgentPublications(ctx context.Context, tx pgx.Tx, a UpstreamAgent) error {
	states, err := publicationStates(ctx, tx, a.Scope, a.AgentID, "")
	if err != nil {
		return err
	}
	for i := range states {
		states[i].Card = a.AgentCard
	}
	if err := snapshotPublications(ctx, tx, a.Scope, states, a.Version); err != nil {
		return err
	}
	return refreshMemberGroups(ctx, tx, a.Scope, a.AgentID)
}

// refreshMemberGroups gives every group whose content changed with one of its
// members a new version. Groups are locked in ID order.
func refreshMemberGroups(ctx context.Context, tx pgx.Tx, q Scope, agentID string) error {
	rows, err := tx.Query(ctx, `SELECT g.group_id FROM catalog_agent_groups g WHERE g.workspace_id=$1 AND g.project_id=$2
 AND EXISTS(SELECT FROM catalog_agent_group_members m WHERE (m.workspace_id,m.project_id,m.group_id)=(g.workspace_id,g.project_id,g.group_id) AND m.agent_id=$3)
 ORDER BY g.group_id FOR NO KEY UPDATE`, q.WorkspaceID, q.ProjectID, agentID)
	if err != nil {
		return err
	}
	groups, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range groups {
		states, err := publicationStates(ctx, tx, q, "", id)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(states, func(t publicationState) bool { return t.Changed }) {
			continue
		}
		var next int64
		if err := tx.QueryRow(ctx, "UPDATE catalog_agent_groups SET version=version+1 WHERE workspace_id=$1 AND project_id=$2 AND group_id=$3 RETURNING version",
			q.WorkspaceID, q.ProjectID, id).Scan(&next); err != nil {
			return err
		}
		if err := snapshotPublications(ctx, tx, q, states, next); err != nil {
			return err
		}
	}
	return nil
}
