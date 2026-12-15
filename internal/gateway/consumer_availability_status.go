package gateway

import (
	"slices"

	"github.com/lib/pq"
)

type consumerStatus struct {
	Enabled   bool    `json:"enabled"`
	Available bool    `json:"available"`
	Reason    *string `json:"reason"`
}

func (s *consumerStatus) deny(reason string) {
	s.Available = false
	s.Reason = &reason
}

type consumerTargetStatus struct {
	Kind  string `json:"kind"`
	Alias string `json:"alias"`
	consumerStatus
}

type consumerSnapshot struct {
	ProjectID string                 `json:"projectId"`
	Revision  int64                  `json:"revision"`
	Project   consumerStatus         `json:"project"`
	Targets   []consumerTargetStatus `json:"targets"`
}

var errTargetInaccessible = &apiError{404, "target_inaccessible", "Target inaccessible"}

func consumerAvailability(op *operation) (reply, error) {
	alias, err := consumerQuery(op, "alias")
	if err != nil {
		return reply{}, err
	}
	if alias != "" {
		if !publicationAlias.MatchString(alias) {
			return reply{}, invalid("Invalid alias")
		}
		if !op.actor.allows("discover", alias) && !op.actor.allows("invoke", alias) {
			return reply{}, errTargetInaccessible
		}
	}
	snapshot, err := op.publishedAvailability(alias, "invoke")
	if err != nil {
		return reply{}, err
	}
	return respond(200, snapshot), nil
}

// resolveConsumer holds shared locks on the workspace, project and grant
// through commit. Read the switches and all reviewed members in one statement.
func (op *operation) publishedAvailability(alias, action string) (consumerSnapshot, error) {
	a := op.actor
	s := consumerSnapshot{ProjectID: a.ProjectID, Targets: []consumerTargetStatus{}}
	err := op.row(`SELECT w.availability_revision,p.status='active'
 FROM gateway_projects p JOIN gateway_workspaces w ON w.id=p.workspace_id
 WHERE w.id=$1 AND p.id=$2 AND w.status='active' AND p.status<>'archived'`, a.WorkspaceID, a.ProjectID).Scan(&s.Revision, &s.Project.Enabled)
	if err != nil {
		return s, missing(err)
	}
	s.Project.Available = s.Project.Enabled
	if !s.Project.Enabled {
		s.Project.deny("project_suspended")
	}
	if alias == "" && !slices.Contains(a.consumerActions, "discover") {
		return s, nil
	}
	rows, err := op.rows(`SELECT t.kind,p.alias,COALESCE(sw.enabled,true),p.enabled,`+eligiblePublicationMember+publicationScope+`
 AND ('*'=ANY($4::text[]) OR p.alias=ANY($4::text[])) ORDER BY p.alias`, a.WorkspaceID, a.ProjectID, alias, pq.Array(a.consumerTargets))
	if err != nil {
		return s, err
	}
	s.Targets, err = collect(rows, func(row scanner) (consumerTargetStatus, error) {
		var target consumerTargetStatus
		var published, eligible bool
		if err := row.Scan(&target.Kind, &target.Alias, &target.Enabled, &published, &eligible); err != nil {
			return target, err
		}
		switch {
		case !s.Project.Enabled:
			target.deny("project_suspended")
		case action != "" && !a.allows(action, target.Alias):
			target.deny("action_denied")
		case !target.Enabled:
			target.deny("target_disabled")
		case !published:
			target.deny("unpublished")
		case !eligible:
			target.deny("no_eligible_member")
		default:
			target.Available = true
		}
		return target, nil
	})
	if err == nil && alias != "" && len(s.Targets) == 0 {
		return s, errTargetInaccessible
	}
	return s, err
}

// Empty action checks availability within the grant without requiring invoke.
func (op *operation) checkPublishedAvailability(alias, action string) error {
	if !publicationAlias.MatchString(alias) {
		return errTargetInaccessible
	}
	s, err := op.publishedAvailability(alias, action)
	if err != nil {
		return err
	}
	if reason := s.Targets[0].Reason; reason != nil {
		return &apiError{403, *reason, "Published target unavailable"}
	}
	return nil
}
