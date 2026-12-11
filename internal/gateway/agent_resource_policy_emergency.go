package gateway

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

type agentResourcePolicyDisableScope struct {
	Kind     string  `json:"kind"`
	Projects []Scope `json:"projects,omitempty"`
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
	Scope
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
		Scope   agentResourcePolicyDisableScope `json:"scope"`
		Confirm bool                            `json:"confirm"`
		Reason  string                          `json:"reason"`
	}{Scope: body.Scope, Confirm: body.Confirm, Reason: body.Reason}
	return op.idempotentAgentResourcePolicy(resource.ResourceID, body.Key, identity, func() (reply, error) {
		if !body.Confirm {
			return reply{}, invalidAgentResourceField("/confirm", "Explicit confirmation is required")
		}
		if !validID(body.Reason) {
			return reply{}, invalidAgentResourceField("/reason", "Invalid reason")
		}
		switch body.Scope.Kind {
		case "all":
			if body.Scope.Projects != nil {
				return reply{}, invalidAgentResourceField("/scope/projects", "A global scope contains only kind")
			}
		case "projects":
			if len(body.Scope.Projects) == 0 || len(body.Scope.Projects) > 256 {
				return reply{}, invalidAgentResourceField("/scope/projects", "Expected 1 to 256 Project targets")
			}
			seen := make(map[Scope]bool, len(body.Scope.Projects))
			for i, scope := range body.Scope.Projects {
				if !validID(scope.WorkspaceID) || !validID(scope.ProjectID) || seen[scope] {
					return reply{}, invalidAgentResourceField(fmt.Sprintf("/scope/projects/%d", i), "Invalid or repeated Project target")
				}
				seen[scope] = true
				if err := op.requireExistingScope(scope); err != nil {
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
	p, err := op.loadAgentResourcePolicy(resourceID, false)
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
		scope.Projects = slices.Clone(scope.Projects)
		slices.SortFunc(scope.Projects, func(a, b Scope) int {
			return cmp.Or(cmp.Compare(a.WorkspaceID, b.WorkspaceID), cmp.Compare(a.ProjectID, b.ProjectID))
		})
		for _, target := range scope.Projects {
			if _, err := op.exec(`INSERT INTO gateway_agent_resource_policy_emergency_blocks (operation_id,resource_id,workspace_id,project_id)
				VALUES ($1,$2,$3,$4)`, id, resourceID, target.WorkspaceID, target.ProjectID); err != nil {
				return reply{}, err
			}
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
	var actor, projects []byte
	var all bool
	err := op.row(`SELECT e.actor,e.reason,e.created_at,bool_or(b.project_id IS NULL),
		COALESCE(jsonb_agg(jsonb_build_object('workspace_id',b.workspace_id,'project_id',b.project_id)
			ORDER BY b.workspace_id COLLATE "C",b.project_id COLLATE "C") FILTER (WHERE b.workspace_id IS NOT NULL),'[]'),
		CASE WHEN bool_and(b.restored_by_revision IS NOT NULL) THEN max(b.restored_by_revision) ELSE 0 END
		FROM gateway_agent_resource_policy_emergencies e
		JOIN gateway_agent_resource_policy_emergency_blocks b ON b.operation_id=e.id AND b.resource_id=e.resource_id
		WHERE e.id=$1 AND e.resource_id=$2 GROUP BY e.id`, id, resource.ResourceID).
		Scan(&actor, &disable.Reason, &disable.InitiatedAt, &all, &projects, &disable.ClearedByPolicyRevision)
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
	} else if err := json.Unmarshal(projects, &disable.Scope.Projects); err != nil {
		return reply{}, err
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
	rows, err := op.rows(`SELECT workspace_id,project_id,task_id,attempt_id,COALESCE(lease_version,0),state,updated_at
		FROM gateway_agent_resource_policy_emergency_targets WHERE disable_id=$1
		ORDER BY workspace_id,project_id,task_id,attempt_id LIMIT $2 OFFSET $3`, id, limit+1, offset)
	if err != nil {
		return reply{}, err
	}
	targets, err := collect(rows, func(row scanner) (agentResourcePolicyEmergencyTarget, error) {
		var target agentResourcePolicyEmergencyTarget
		err := row.Scan(&target.WorkspaceID, &target.ProjectID, &target.TaskID, &target.AttemptID, &target.LeaseVersion, &target.State, &target.UpdatedAt)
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
	DisableID string
	Scope
	DisabledAt int64 // policy revision when the scope was frozen
	RestoredAt int64 // policy revision that cleared the block
}

func (op *operation) agentResourcePolicyBlocks(resourceID string) ([]agentResourcePolicyBlock, error) {
	rows, err := op.rows(`SELECT b.operation_id,COALESCE(b.workspace_id,''),COALESCE(b.project_id,''),COALESCE(e.policy_revision,0),COALESCE(b.restored_by_revision,0)
		FROM gateway_agent_resource_policy_emergency_blocks b
		JOIN gateway_agent_resource_policy_emergencies e ON e.id=b.operation_id AND e.resource_id=b.resource_id
		WHERE b.resource_id=$1 ORDER BY b.operation_id,b.workspace_id,b.project_id`, resourceID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (agentResourcePolicyBlock, error) {
		var b agentResourcePolicyBlock
		err := row.Scan(&b.DisableID, &b.WorkspaceID, &b.ProjectID, &b.DisabledAt, &b.RestoredAt)
		return b, err
	})
}

func (op *operation) checkAgentResourcePolicyRestorations(report *agentResourcePolicyReport, d storedAgentResourcePolicyDraft,
	blocks []agentResourcePolicyBlock, projects []Scope) error {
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
				p, err = op.loadAgentResourcePolicyRevision(d.ResourceID, block.DisabledAt, false)
				if err != nil {
					return err
				}
				history[block.DisabledAt] = p
			}
			targets := []Scope{block.Scope}
			if block.Scope == (Scope{}) {
				targets = append(targets, projects...)
			}
			for _, scope := range targets {
				if !replacementAgentResourcePolicyCovers(p.RuleForProject(scope), d.Settings.RuleForProject(scope.WorkspaceID, scope.ProjectID)) {
					report.addProblem(scope.ProjectID, scope.WorkspaceID, "", agentResourcePolicyProblem{Code: "resource_policy_requirements_conflict", Field: field})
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
