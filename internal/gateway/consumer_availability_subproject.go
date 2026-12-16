package gateway

import (
	"database/sql"
	"encoding/base64"
)

type subprojectSnapshot struct {
	Status                       string
	Configured, Available, Total int
	Agents                       []crObject
	name                         string
	slug                         *string
	revision                     int64
	validator                    string
}

// The caller authorizes the parent/child relationship first. Management
// reads use the creator's requirements without applying a particular key.
func (op *operation) subprojectAvailability(workspace, child, client string, targets []string) (subprojectSnapshot, error) {
	var s subprojectSnapshot
	var archived, suspended, active bool
	// The offset carries the previous epoch's final revision across transfers.
	// A local approval and a source grant change can each invalidate the snapshot.
	err := op.row(`SELECT p.name,p.slug,
 s.availability_offset+w.availability_revision+CASE WHEN origin.id=w.id THEN 0 ELSE origin.availability_revision END,
 s.archived_at IS NOT NULL OR p.status='archived',
 parent.status<>'active' OR (p.status='suspended' AND s.activated),
 parent.status='active' AND p.status='active' AND s.activated AND s.archived_at IS NULL
 FROM gateway_subprojects s
 JOIN gateway_subproject_epochs e ON (e.project_id,e.workspace_id,e.epoch)=(s.project_id,s.workspace_id,s.epoch) AND e.ended_at IS NULL
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.workspace_id,s.project_id)
 JOIN gateway_projects parent ON (parent.workspace_id,parent.id)=(s.parent_workspace_id,s.parent_project_id)
 JOIN gateway_workspaces w ON w.id=p.workspace_id
 JOIN gateway_workspaces origin ON origin.id=s.parent_workspace_id
 WHERE s.workspace_id=$1 AND s.project_id=$2
 FOR SHARE OF s,e,p,parent`, workspace, child).Scan(&s.name, &s.slug, &s.revision, &archived, &suspended, &active)
	if err == sql.ErrNoRows {
		return s, errProjectInaccessible
	}
	if err != nil {
		return s, err
	}
	bindings, err := op.subprojectBindings(workspace, child, client, targets)
	if err != nil {
		return s, err
	}
	local := *op
	local.actor.WorkspaceID, local.actor.ProjectID = workspace, child
	local.actor.consumerTargets = targets
	if op.actor.keyID == "" {
		local.actor.consumerActions = []string{"invoke"}
	}
	s.Agents = make([]crObject, 0, len(bindings))
	versions := []any{op.actor.subprojectEpoch, op.actor.subprojectAccessRevision, active, suspended, archived}
	for _, b := range bindings {
		versions = append(versions, b.RequirementID, b.RequirementRevision)
		local.actor.accessClientID, local.actor.localAccessClientID = b.LocalClient, b.LocalClient
		x := local.initialAgentStatus(b.Name, "", nil, false, true)
		x["allowQueue"] = false
		if b.Pin.ID != "" {
			x["bindingId"], x["bindingRevision"] = b.Pin.ID, b.Pin.Revision
			x["enabled"] = b.Enabled
		}
		switch {
		case archived || suspended:
			runtimeDenied(x, "project_suspended")
		case b.Pin.ID == "":
			runtimeDenied(x, "agent_not_configured")
		case !active || !b.Enabled:
			reason := b.Reason
			if reason == "" {
				reason = "target_disabled"
			}
			runtimeDenied(x, reason)
		default:
			runtimeDenied(x, "runtime_unavailable")
			if err := local.projectRuntimeStatus(x); err != nil {
				return s, err
			}
		}
		s.Agents = append(s.Agents, x)
	}
	s.validator = base64.RawURLEncoding.EncodeToString(jsonHash(versions))
	s.summarize(archived, suspended)
	return s, nil
}

func (s *subprojectSnapshot) summarize(archived, suspended bool) {
	s.Total, s.Configured, s.Available = len(s.Agents), 0, 0
	pending := true
	for _, x := range s.Agents {
		if x["bindingId"] != nil {
			s.Configured++
		}
		if x["available"] == true {
			s.Available++
		}
		switch x["reason"] {
		case "agent_not_configured", "target_disabled", "binding_disabled", "pending_review", "changes_requested":
		default:
			pending = false
		}
	}
	switch {
	case archived:
		s.Status = "ARCHIVED"
	case suspended:
		s.Status = "SUSPENDED"
	case s.Available > 0 && s.Available == s.Total:
		s.Status = "AVAILABLE"
	case s.Available > 0:
		s.Status = "PARTIALLY_AVAILABLE"
	case pending:
		s.Status = "PENDING_CONFIGURATION"
	default:
		s.Status = "UNAVAILABLE"
	}
}
