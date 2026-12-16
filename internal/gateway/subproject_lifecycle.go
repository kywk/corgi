package gateway

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

type subprojectChange struct {
	revision     int64
	name, reason string
}

func parseSubprojectChange(r *http.Request) (subprojectChange, error) {
	var in subprojectChange
	m, err := subprojectBody(r, 2)
	if err != nil {
		return in, err
	}
	n, _ := m["revision"].(json.Number)
	in.revision, err = n.Int64()
	if err != nil || in.revision < 1 || in.revision > 9007199254740991 {
		return in, invalid("Invalid revision")
	}
	if r.Method == http.MethodPost {
		in.reason = strings.TrimSpace(regString(m, "reason"))
		if in.reason == "" || strings.ContainsRune(in.reason, 0) {
			return in, invalid("A reason is required")
		}
	} else {
		in.name = regString(m, "name")
		if !validLabel(in.name, 256) {
			return in, invalid("Invalid project name")
		}
	}
	return in, nil
}

type subprojectLifecycle struct {
	consumerSubprojectSummary
	project  Project
	client   string
	targets  []string
	archived bool
}

func (op *operation) lockSubprojectLifecycle() (subprojectLifecycle, error) {
	var c subprojectLifecycle
	a := op.actor
	w, id, parent := a.WorkspaceID, op.request.PathValue("childId"), a.ProjectID
	admin := op.gate != gateConsumer
	if admin {
		w, id, parent = op.request.PathValue("workspace_id"), op.request.PathValue("project_id"), ""
		if !spAdminCanWrite(op, w) {
			return c, errForbidden
		}
	} else if a.keyID == "" || a.parentProjectID != "" || !a.hasConsumerAction("discover") {
		return c, errForbidden
	}
	if !consumerProjectID.MatchString(id) {
		return c, invalid("Invalid child request")
	}
	op.event.WorkspaceID, op.event.ResourceID = w, id
	// Admin routes identify the current projection. Consumer routes identify
	// the original parent, even after the child changes workspace.
	var source, local string
	err := op.row(`SELECT parent_workspace_id,workspace_id,parent_project_id
 FROM gateway_subprojects WHERE project_id=$1 AND
 (($2 AND workspace_id=$3) OR (NOT $2 AND parent_workspace_id=$3 AND parent_project_id=$4))`, id, admin, w, parent).Scan(&source, &local, &c.Parent)
	if err != nil {
		return c, spAccessError(err)
	}
	if err = op.lockSpWorkspaces(source, local, true); err != nil {
		return c, err
	}
	// Serialize quota release with creation and parent archival. Recheck the
	// projection below after waiting for any concurrent transfer.
	if err = op.row(`SELECT id FROM gateway_projects WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, source, c.Parent).Scan(&c.Parent); err != nil {
		return c, spAccessError(err)
	}
	op.event.ProjectID = c.Parent
	if admin && source != local {
		op.event.ProjectID = id
	}
	c.ID = id
	c.project.WorkspaceID, c.project.ID, c.project.subproject = local, id, true
	err = op.row(`SELECT s.external_id,s.creator_access_client_id,s.revision,p.name,p.status,p.policy_version,
 s.archived_at IS NOT NULL OR p.status='archived'
 FROM gateway_subprojects s JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.workspace_id,s.project_id)
 JOIN gateway_subproject_epochs e ON (e.project_id,e.workspace_id,e.epoch)=(s.project_id,s.workspace_id,s.epoch)
 WHERE s.workspace_id=$1 AND s.project_id=$2 AND s.parent_workspace_id=$4 AND s.parent_project_id=$3
 AND p.is_subproject AND e.ended_at IS NULL FOR UPDATE OF s,p FOR SHARE OF e`, local, id, c.Parent, source).Scan(
		&c.External, &c.client, &c.Revision, &c.Name, &c.project.Status, &c.project.PolicyVersion, &c.archived)
	if err == sql.ErrNoRows {
		return c, errProjectInaccessible
	}
	if err != nil {
		return c, err
	}
	c.Permissions.Access = true
	if admin {
		c.targets = []string{"*"}
		c.Permissions.Rename, c.Permissions.Archive = true, true
	} else {
		creator := c.client == a.accessClientID
		c.client, c.targets = a.accessClientID, a.consumerTargets
		err = op.row(`SELECT a.can_rename,a.can_archive FROM gateway_subprojects s
 JOIN gateway_subproject_access a ON (a.source_workspace_id,a.project_id)=(s.parent_workspace_id,s.project_id)
 `+currentSubprojectMapping+` WHERE a.source_workspace_id=$1 AND a.access_client_id=$2 AND s.project_id=$3
 AND NOT a.denied AND (a.derived OR a.independent) FOR SHARE`, source, c.client, id).Scan(&c.Permissions.Rename, &c.Permissions.Archive)
		if err == sql.ErrNoRows {
			return c, errProjectInaccessible
		}
		if err != nil {
			return c, err
		}
		c.Permissions.Rename = c.Permissions.Rename && creator
	}
	op.event.TargetActorID, op.event.PolicyVersion = c.client, c.project.PolicyVersion
	return c, nil
}

func changeSubproject(op *operation) (reply, error) {
	c, err := op.lockSubprojectLifecycle()
	if err != nil {
		return reply{}, err
	}
	archive := op.request.Method == http.MethodPost
	if archive && !c.Permissions.Archive || !archive && !c.Permissions.Rename {
		return reply{}, errForbidden
	}
	in, err := parseSubprojectChange(op.request)
	if err != nil {
		return reply{}, err
	}
	switch {
	case c.archived && !archive:
		return reply{}, errState
	case c.archived:
		// A retry after losing the response still carries the previous revision.
		op.event.Action = ""
	case in.revision != c.Revision:
		return reply{}, &apiError{409, "revision_conflict", "Revision conflict"}
	case !archive && in.name == c.Name:
		op.event.Action = ""
	default:
		if err = c.apply(op, in); err != nil {
			return reply{}, err
		}
	}
	snapshot, err := op.subprojectAvailability(c.project.WorkspaceID, c.ID, c.client, c.targets)
	if err != nil {
		return reply{}, err
	}
	c.setAvailability(snapshot)
	return respond(200, c.consumerSubprojectSummary), nil
}

func (c *subprojectLifecycle) apply(op *operation, in subprojectChange) error {
	w := c.project.WorkspaceID
	previous := c.Revision
	err := op.row(`UPDATE gateway_subprojects SET revision=revision+1,
 archived_at=CASE WHEN $4 THEN $5::timestamptz ELSE NULL END
 WHERE workspace_id=$1 AND project_id=$2 AND revision=$3 AND archived_at IS NULL
 RETURNING revision`, w, c.ID, previous, in.reason != "", op.now).Scan(&c.Revision)
	if err != nil {
		return err
	}
	if in.reason != "" {
		pending, err := scanTransfer(op.row("SELECT "+spTransferFields+` FROM gateway_subproject_transfers
 WHERE project_id=$1 AND source_workspace_id=$2 AND status='pending' FOR UPDATE`, c.ID, w))
		if err == nil {
			if err = op.recordTransferDecision(&pending, c.Parent, "cancelled", "subproject_archived", c.Revision); err != nil {
				return err
			}
		} else if err != sql.ErrNoRows {
			return err
		}
		if err = op.changeProjectStatus(&c.project, projectArchived, in.reason); err != nil {
			return err
		}
	} else {
		if _, err = op.exec("UPDATE gateway_projects SET name=$3 WHERE workspace_id=$1 AND id=$2", w, c.ID, in.name); err != nil {
			return err
		}
		c.Name = in.name
		if _, err = op.advanceAvailability(w); err != nil {
			return err
		}
		op.event.ReasonCode = "name_changed"
	}
	// The audit pair tracks the child revision, not workspace availability.
	op.event.PreviousRevision, op.event.Revision = previous, c.Revision
	return nil
}
