package governance

import (
	"context"
	"encoding/json"
	"strings"
)

type ReviewRequest struct {
	TargetType string `json:"targetType"`
	TargetID   string `json:"targetId"`
	Revision   int64  `json:"revision"`
	Action     string `json:"action"`
	Reason     string `json:"reason"`
}

type ReleaseReview struct {
	ReviewID    string        `json:"reviewId"`
	Request     ReviewRequest `json:"request"`
	RequestedBy string        `json:"requestedBy"`
	Status      string        `json:"status"`
}

func (s Store) ListReviews(ctx context.Context, workspaceID, projectID string) ([]ReleaseReview, error) {
	if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(projectID) == "" {
		return nil, ErrTransition
	}
	rows, err := s.Pool.Query(ctx, `SELECT r.review_id,
 CASE WHEN t.agent_id IS NOT NULL THEN 'upstreamAgent' ELSE 'group' END,
 coalesce(t.agent_id,t.group_id),r.revision,r.action,'',r.requested_by,r.status
 FROM governance_publish_reviews r JOIN catalog_published_targets t USING(workspace_id,project_id,alias)
 WHERE r.workspace_id=$1 AND r.project_id=$2 ORDER BY r.created_at DESC,r.review_id DESC`, workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReleaseReview{}
	for rows.Next() {
		var item ReleaseReview
		if err := rows.Scan(&item.ReviewID, &item.Request.TargetType, &item.Request.TargetID, &item.Request.Revision, &item.Request.Action, &item.Request.Reason, &item.RequestedBy, &item.Status); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s Store) LoadReview(ctx context.Context, workspaceID, projectID, reviewID string) (DualReview, json.RawMessage, error) {
	r := DualReview{Target: Target{WorkspaceID: workspaceID, ProjectID: projectID}, ReviewID: reviewID}
	var targetVersion int64
	var request json.RawMessage
	err := s.Pool.QueryRow(ctx, `SELECT r.alias,r.revision,r.action,r.requested_by,coalesce(r.reviewed_by,''),r.status,t.version,
 jsonb_build_object('targetType',case when t.agent_id is not null then 'upstreamAgent' else 'group' end,
 'targetId',coalesce(t.agent_id,t.group_id),'action',r.action,'revision',r.revision,'reason','')
 FROM governance_publish_reviews r JOIN catalog_published_targets t USING(workspace_id,project_id,alias)
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND r.review_id=$3`, workspaceID, projectID, reviewID).
		Scan(&r.Alias, &r.Revision, &r.Action, &r.RequestedBy, &r.ReviewedBy, &r.Status, &targetVersion, &request)
	if err != nil {
		return r, request, err
	}
	if r.Revision != targetVersion {
		return r, request, ErrTransition
	}
	return r, request, nil
}
