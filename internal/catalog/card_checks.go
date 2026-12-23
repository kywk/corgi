package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/audit"
)

const (
	cardDrifted  = "upstreamAgent.cardDrifted"
	cardRestored = "upstreamAgent.cardRestored"
)

// CardCheck is the last comparison between the card a direct Agent serves and
// the newest version approved for consumers.
type CardCheck struct {
	Version   int64
	CheckedAt time.Time
	// Changes lists the card fields that differ. It survives a failed check.
	Changes []string
	Failure string
}

// DueCard is one card to compare. The approved fields come from the reviewed
// version, the others from the Agent as currently configured.
type DueCard struct {
	Scope
	AgentID, Alias, CardURL, ApprovedCard, ApprovedEndpoint string
	Version                                                 int64
	Endpoint, AuthType                                      string
	AuthConfig                                              json.RawMessage
	CredentialRef                                           string
}

// CardResult reports either a failure code or the comparison itself.
type CardResult struct {
	Digest, Failure string
	Changes         []string
}

// servedVersions finds the newest approved version of each Agent, whether it is
// published on its own or as a group member.
const servedVersions = `SELECT m.workspace_id,m.project_id,m.agent_id,max(m.agent_version) AS version
 FROM catalog_published_targets t JOIN catalog_publication_members m
 ON (m.workspace_id,m.project_id,m.alias,m.revision)=(t.workspace_id,t.project_id,t.alias,t.version)
 WHERE t.enabled`

// A newly approved version starts over, because earlier results describe
// another card. The conflict clause rechecks the row after waiting for a
// concurrent worker, so each card is claimed once.
const claimCards = `WITH due AS MATERIALIZED (
 SELECT a.workspace_id,a.project_id,a.agent_id,a.alias,v.card_url,v.fetched_card,v.endpoint AS approved_endpoint,v.version,
 a.endpoint,a.auth_type,a.auth_config,coalesce(a.credential_ref,'') AS credential_ref
 FROM (` + servedVersions + ` GROUP BY 1,2,3) served
 JOIN catalog_upstream_agent_versions v USING(workspace_id,project_id,agent_id,version)
 JOIN catalog_upstream_agents a USING(workspace_id,project_id,agent_id)
 JOIN catalog_projects p USING(workspace_id,project_id)
 JOIN identity_workspaces w USING(workspace_id)
 LEFT JOIN catalog_upstream_card_checks c USING(workspace_id,project_id,agent_id)
 WHERE a.connection_mode='direct' AND a.enabled AND v.card_url<>'' AND w.enabled AND p.enabled AND p.archived_at IS NULL
 AND (c.agent_id IS NULL OR c.next_check_at<=now() OR c.agent_version<>v.version)
 ORDER BY c.next_check_at NULLS FIRST,a.workspace_id,a.project_id,a.agent_id LIMIT $1
), claimed AS (
 INSERT INTO catalog_upstream_card_checks AS c(workspace_id,project_id,agent_id,agent_version,next_check_at)
 SELECT workspace_id,project_id,agent_id,version,now()+make_interval(secs=>$2) FROM due ORDER BY workspace_id,project_id,agent_id
 ON CONFLICT(workspace_id,project_id,agent_id) DO UPDATE SET next_check_at=excluded.next_check_at,agent_version=excluded.agent_version,
 checked_at=CASE WHEN c.agent_version=excluded.agent_version THEN c.checked_at END,
 digest=CASE WHEN c.agent_version=excluded.agent_version THEN c.digest ELSE '' END,
 changes=CASE WHEN c.agent_version=excluded.agent_version THEN c.changes ELSE '{}' END,
 failure=CASE WHEN c.agent_version=excluded.agent_version THEN c.failure ELSE '' END
 WHERE c.next_check_at<=now() OR c.agent_version<>excluded.agent_version
 RETURNING c.workspace_id,c.project_id,c.agent_id
)
SELECT workspace_id,project_id,agent_id,alias,card_url,fetched_card,approved_endpoint,version,endpoint,auth_type,auth_config,credential_ref
FROM due JOIN claimed USING(workspace_id,project_id,agent_id)`

// ClaimCards reserves up to limit cards for lease. A card whose worker dies is
// due again when the lease ends.
func (s Store) ClaimCards(ctx context.Context, limit int, lease time.Duration) ([]DueCard, error) {
	rows, err := s.Pool.Query(ctx, claimCards, limit, lease.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DueCard, error) {
		var d DueCard
		err := row.Scan(&d.WorkspaceID, &d.ProjectID, &d.AgentID, &d.Alias, &d.CardURL, &d.ApprovedCard, &d.ApprovedEndpoint, &d.Version,
			&d.Endpoint, &d.AuthType, &d.AuthConfig, &d.CredentialRef)
		return d, err
	})
}

// FinishCard stores a result and schedules the next check. Only a new
// difference, or its disappearance, is worth an audit record.
func (s Store) FinishCard(ctx context.Context, d DueCard, r CardResult, next time.Duration) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		var digest string
		var drifted bool
		err := tx.QueryRow(ctx, `SELECT digest,cardinality(changes)>0 FROM catalog_upstream_card_checks
 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3 AND agent_version=$4 FOR UPDATE`, d.WorkspaceID, d.ProjectID, d.AgentID, d.Version).Scan(&digest, &drifted)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // The Agent was deleted or another version was approved meanwhile.
		}
		if err != nil {
			return err
		}
		if r.Changes == nil {
			r.Changes = []string{}
		}
		_, err = tx.Exec(ctx, `UPDATE catalog_upstream_card_checks SET checked_at=now(),next_check_at=now()+make_interval(secs=>$4),failure=$5,
 digest=CASE WHEN $5='' THEN $6 ELSE digest END,changes=CASE WHEN $5='' THEN $7::text[] ELSE changes END
 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`, d.WorkspaceID, d.ProjectID, d.AgentID, next.Seconds(), r.Failure, r.Digest, r.Changes)
		if err != nil || r.Failure != "" {
			return err
		}
		change := audit.Change{WorkspaceID: d.WorkspaceID, ProjectID: d.ProjectID, Subject: d.Alias, Action: cardDrifted,
			Details: map[string]any{"agentId": d.AgentID, "approvedRevision": d.Version, "changes": r.Changes, "sha256": r.Digest}}
		switch {
		case len(r.Changes) > 0 && (!drifted || digest != r.Digest):
		case len(r.Changes) == 0 && drifted:
			change.Action = cardRestored
		default:
			return nil
		}
		return audit.Record(ctx, tx, change)
	})
}

// CardChecks returns finished checks of the versions consumers use now, keyed by
// Agent ID. An empty agentID selects the whole project.
func (s Store) CardChecks(ctx context.Context, q Scope, agentID string) (map[string]CardCheck, error) {
	if q.WorkspaceID == "" || q.ProjectID == "" {
		return nil, ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, `SELECT c.agent_id,c.agent_version,c.checked_at,c.changes,c.failure FROM catalog_upstream_card_checks c
 JOIN (`+servedVersions+` AND t.workspace_id=$1 AND t.project_id=$2 GROUP BY 1,2,3) served USING(workspace_id,project_id,agent_id)
 WHERE c.agent_version=served.version AND c.checked_at IS NOT NULL AND ($3='' OR c.agent_id=$3)`, q.WorkspaceID, q.ProjectID, agentID)
	if err != nil {
		return nil, err
	}
	out := map[string]CardCheck{}
	var id string
	var c CardCheck
	_, err = pgx.ForEachRow(rows, []any{&id, &c.Version, &c.CheckedAt, &c.Changes, &c.Failure}, func() error {
		out[id] = c
		c.Changes = nil
		return nil
	})
	return out, err
}
