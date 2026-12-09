package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type agentResourcePolicyDisableScope struct {
	Kind       string   `json:"kind"`
	ProjectIDs []string `json:"project_ids,omitempty"`
}

type agentResourcePolicyDisable struct {
	DisableID               string                          `json:"disable_id"`
	ResourceID              string                          `json:"resource_id"`
	Scope                   agentResourcePolicyDisableScope `json:"scope"`
	State                   string                          `json:"state"`
	InitiatedAt             time.Time                       `json:"initiated_at"`
	SubmittedBy             Actor                           `json:"submitted_by"`
	Reason                  string                          `json:"reason"`
	ClearedByPolicyRevision int64                           `json:"cleared_by_policy_revision,omitempty"`
}

type agentResourcePolicyEmergencyTarget struct {
	ProjectID    string    `json:"project_id"`
	TaskID       string    `json:"task_id"`
	AttemptID    string    `json:"attempt_id,omitempty"`
	LeaseVersion int64     `json:"lease_version,omitempty"`
	State        string    `json:"state"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func disableAgentResourcePolicy(op *operation, resource storedAgentResource) (reply, error) {
	var body struct {
		Scope   agentResourcePolicyDisableScope `json:"scope"`
		Confirm bool                            `json:"confirm"`
		Reason  string                          `json:"reason"`
		Key     string                          `json:"idempotency_key"`
	}
	if err := decodeAgentResourcePolicy(op.request, &body); err != nil {
		return reply{}, err
	}
	// Use the complete decoded input as the request identity. Do not sort the
	// original request's scope array before computing the receipt hash.
	identity := struct {
		Scope struct {
			Kind       string   `json:"kind"`
			ProjectIDs []string `json:"project_ids"`
		} `json:"scope"`
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}{Confirm: body.Confirm, Reason: body.Reason}
	identity.Scope.Kind, identity.Scope.ProjectIDs = body.Scope.Kind, body.Scope.ProjectIDs
	return op.idempotentAgentResourcePolicy(resource.ResourceID, body.Key, identity, func() (reply, error) {
		if !body.Confirm {
			return reply{}, invalidAgentResourceField("/confirm", "Explicit confirmation is required")
		}
		if !validID(body.Reason) {
			return reply{}, invalidAgentResourceField("/reason", "Invalid reason")
		}
		switch body.Scope.Kind {
		case "all":
			if body.Scope.ProjectIDs != nil {
				return reply{}, invalidAgentResourceField("/scope/project_ids", "A global scope contains only kind")
			}
		case "projects":
			if len(body.Scope.ProjectIDs) == 0 {
				return reply{}, invalidAgentResourceField("/scope/project_ids", "At least one Project is required")
			}
			if err := validateAgentResourcePolicyIDs("/scope/project_ids", body.Scope.ProjectIDs, 256); err != nil {
				return reply{}, err
			}
			for _, projectID := range body.Scope.ProjectIDs {
				if err := op.requireExistingScope(Scope{ProjectID: projectID}); err != nil {
					return reply{}, err
				}
			}
		default:
			return reply{}, invalidAgentResourceField("/scope/kind", "Invalid emergency disable scope")
		}
		return op.recordAgentResourcePolicyDisable(resource.ResourceID, body.Scope, body.Reason)
	})
}

func (op *operation) recordAgentResourcePolicyDisable(resourceID string, scope agentResourcePolicyDisableScope, reason string) (reply, error) {
	p, err := op.loadAgentResourcePolicy(resourceID)
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("policy-disable-")
	if err != nil {
		return reply{}, err
	}
	actor, err := json.Marshal(op.actor.Actor)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_agent_resource_policy_emergencies
		(id,resource_id,policy_revision,actor,reason,created_at) VALUES ($1,$2,NULLIF($3::bigint,0),$4,$5,$6)`,
		id, resourceID, p.Revision, actor, reason, op.now); err != nil {
		return reply{}, err
	}
	if scope.Kind == "all" {
		if _, err := op.exec(`INSERT INTO gateway_agent_resource_policy_emergency_blocks (operation_id,resource_id) VALUES ($1,$2)`, id, resourceID); err != nil {
			return reply{}, err
		}
	} else {
		scope.ProjectIDs = slices.Clone(scope.ProjectIDs)
		slices.Sort(scope.ProjectIDs)
		if _, err := op.exec(`INSERT INTO gateway_agent_resource_policy_emergency_blocks (operation_id,resource_id,project_id)
			SELECT $1,$2,project_id FROM unnest($3::text[]) AS target(project_id)`, id, resourceID, pq.Array(scope.ProjectIDs)); err != nil {
			return reply{}, err
		}
	}
	if err := op.applyResourcePolicyEmergency(id); err != nil {
		return reply{}, err
	}
	op.event.ReasonCode, op.event.ChangeReasonCode, op.event.Revision = "emergency_disabled", reason, p.Revision
	return respond(http.StatusAccepted, agentResourcePolicyDisable{
		DisableID: id, ResourceID: resourceID, Scope: scope, State: "active", InitiatedAt: op.now, SubmittedBy: op.actor.Actor, Reason: reason,
	}), nil
}

func getAgentResourcePolicyDisable(op *operation, resource storedAgentResource) (reply, error) {
	id := op.request.PathValue("disable_id")
	if !validID(id) {
		return reply{}, invalid("Invalid disable_id")
	}
	disable := agentResourcePolicyDisable{DisableID: id, ResourceID: resource.ResourceID, State: "active"}
	var actor []byte
	var all bool
	err := op.row(`SELECT e.actor,e.reason,e.created_at,bool_or(b.project_id IS NULL),
		COALESCE(array_agg(b.project_id ORDER BY b.project_id) FILTER (WHERE b.project_id IS NOT NULL),'{}'),
		CASE WHEN bool_and(b.restored_by_revision IS NOT NULL) THEN max(b.restored_by_revision) ELSE 0 END
		FROM gateway_agent_resource_policy_emergencies e
		JOIN gateway_agent_resource_policy_emergency_blocks b ON b.operation_id=e.id AND b.resource_id=e.resource_id
		WHERE e.id=$1 AND e.resource_id=$2 GROUP BY e.id`, id, resource.ResourceID).
		Scan(&actor, &disable.Reason, &disable.InitiatedAt, &all, pq.Array(&disable.Scope.ProjectIDs), &disable.ClearedByPolicyRevision)
	if err != nil {
		return reply{}, missing(err)
	}
	if err := json.Unmarshal(actor, &disable.SubmittedBy); err != nil {
		return reply{}, err
	}
	asUTC(&disable.InitiatedAt)
	disable.Scope.Kind = "projects"
	if all {
		disable.Scope.Kind = "all"
	}
	if disable.ClearedByPolicyRevision > 0 {
		disable.State = "cleared"
	}
	query, err := eventQueryValues(op.request.URL.RawQuery, "limit", "cursor")
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(query)
	if err != nil {
		return reply{}, err
	}
	cursorKey := []string{resource.ResourceID, id, op.actor.Actor.ID, string(op.actor.Actor.Role)}
	offset, err := agentResourcePolicyPageOffset(query.Get("cursor"), cursorKey)
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT project_id,task_id,attempt_id,COALESCE(lease_version,0),state,updated_at
		FROM gateway_agent_resource_policy_emergency_targets WHERE disable_id=$1
		ORDER BY project_id,task_id,attempt_id LIMIT $2 OFFSET $3`, id, limit+1, offset)
	if err != nil {
		return reply{}, err
	}
	targets, err := collect(rows, func(row scanner) (agentResourcePolicyEmergencyTarget, error) {
		var target agentResourcePolicyEmergencyTarget
		err := row.Scan(&target.ProjectID, &target.TaskID, &target.AttemptID, &target.LeaseVersion, &target.State, &target.UpdatedAt)
		asUTC(&target.UpdatedAt)
		return target, err
	})
	if err != nil {
		return reply{}, err
	}
	var next string
	if len(targets) > limit {
		targets, next = targets[:limit], agentResourcePolicyPageCursor(cursorKey, offset+limit)
	}
	return respond(http.StatusOK, struct {
		Disable    agentResourcePolicyDisable           `json:"disable"`
		Targets    []agentResourcePolicyEmergencyTarget `json:"targets"`
		NextCursor string                               `json:"next_cursor,omitempty"`
	}{disable, targets, next}), nil
}

type agentResourcePolicyBlock struct {
	DisableID  string
	ProjectID  string
	DisabledAt int64 // policy revision when the scope was frozen
	RestoredAt int64 // policy revision that cleared the block
}

func (op *operation) agentResourcePolicyBlocks(resourceID string) ([]agentResourcePolicyBlock, error) {
	rows, err := op.rows(`SELECT b.operation_id,COALESCE(b.project_id,''),COALESCE(e.policy_revision,0),COALESCE(b.restored_by_revision,0)
		FROM gateway_agent_resource_policy_emergency_blocks b
		JOIN gateway_agent_resource_policy_emergencies e ON e.id=b.operation_id AND e.resource_id=b.resource_id
		WHERE b.resource_id=$1 ORDER BY b.operation_id,b.project_id`, resourceID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (agentResourcePolicyBlock, error) {
		var b agentResourcePolicyBlock
		err := row.Scan(&b.DisableID, &b.ProjectID, &b.DisabledAt, &b.RestoredAt)
		return b, err
	})
}

func (op *operation) checkAgentResourcePolicyRestorations(report *agentResourcePolicyReport, d storedAgentResourcePolicyDraft,
	blocks []agentResourcePolicyBlock, projectIDs []string) error {
	history := map[int64]AgentResourcePolicy{0: implicitAgentResourcePolicy(d.ResourceID)}
	for i, id := range d.Settings.ClearEmergencyDisableIDs {
		field := fmt.Sprintf("/settings/clear_emergency_disable_ids/%d", i)
		found := false
		for _, block := range blocks {
			if block.DisableID != id || block.RestoredAt != 0 {
				continue
			}
			found = true
			p, loaded := history[block.DisabledAt]
			if !loaded {
				var err error
				p, err = op.loadAgentResourcePolicyRevision(d.ResourceID, block.DisabledAt)
				if err != nil {
					return err
				}
				history[block.DisabledAt] = p
			}
			targets := []string{block.ProjectID}
			if block.ProjectID == "" {
				targets = append(targets, projectIDs...)
			}
			for _, projectID := range targets {
				if !replacementAgentResourcePolicyCovers(p.RuleForProject(projectID), d.Settings.RuleForProject(projectID)) {
					report.addProblem(projectID, "", "", agentResourcePolicyProblem{Code: "resource_policy_requirements_conflict", Field: field})
				}
			}
		}
		if !found {
			report.addBlocker(agentResourcePolicyProblem{Code: "not_found", Field: field})
		}
	}
	return nil
}

func replacementAgentResourcePolicyCovers(old, next agentresources.PlatformPolicyRule) bool {
	if old.State != agentresources.PlatformPolicyRequired && !agentResourcePolicyHasControls(old) {
		return true
	}
	if next.State == agentresources.PlatformPolicyBlocked ||
		old.State == agentresources.PlatformPolicyRequired && next.State != agentresources.PlatformPolicyRequired ||
		!agentResourcePolicySelectorCovers(next.AgentIDs, old.AgentIDs) ||
		!agentResourcePolicySelectorCovers(next.Capabilities, old.Capabilities) ||
		!subset(old.RequiredHostCapabilities, next.RequiredHostCapabilities) {
		return false
	}
	if old.ToolAllowlist != nil && (next.ToolAllowlist == nil || !subset(*next.ToolAllowlist, *old.ToolAllowlist)) {
		return false
	}
	for _, step := range old.RequiredSteps {
		if !slices.Contains(next.RequiredSteps, step) {
			return false
		}
	}
	return true
}

func agentResourcePolicySelectorCovers(cover, original []string) bool {
	return len(cover) == 0 || len(original) > 0 && subset(original, cover)
}

func agentResourcePolicyHasControls(rule agentresources.PlatformPolicyRule) bool {
	return rule.ToolAllowlist != nil || len(rule.RequiredHostCapabilities) > 0 || len(rule.RequiredSteps) > 0
}
