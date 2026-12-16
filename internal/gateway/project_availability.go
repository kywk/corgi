package gateway

import (
	"fmt"
	"net/http"
)

const availabilityRead Gate = workbenchSettingsRead + " or " + workbenchPublish

type availabilityState struct {
	ProjectID       string   `json:"projectId"`
	Status          string   `json:"status"`
	Kind            string   `json:"kind,omitempty"`
	TargetID        string   `json:"targetId,omitempty"`
	Alias           string   `json:"alias,omitempty"`
	Enabled         bool     `json:"enabled"`
	Revision        int64    `json:"revision"`
	AffectedAliases []string `json:"affectedAliases"`
}

// Lock the Workspace before the Project. Readers hold the revision stable
// while resolving the current publication and its independent switch.
func (op *operation) lockAvailabilityProject(action string, expected *int64) (Project, error) {
	w, id := op.request.PathValue("workspace_id"), op.request.PathValue("project_id")
	if err := op.authorizeScope(action, w, id); err != nil {
		return Project{}, err
	}
	op.event.WorkspaceID, op.event.ProjectID = w, id
	lock := " FOR UPDATE"
	if op.request.Method == http.MethodGet || op.request.Method == http.MethodHead {
		lock = " FOR SHARE"
	}
	var revision int64
	if err := op.row("SELECT availability_revision FROM gateway_workspaces WHERE id=$1"+lock, w).Scan(&revision); err != nil {
		return Project{}, missing(err)
	}
	if expected != nil && *expected != revision {
		return Project{}, &apiError{409, "version_conflict", "Availability revision changed"}
	}
	p, err := scanProject(op.row("SELECT "+projectFields+" FROM "+managedProjectRows+" gateway_projects WHERE workspace_id=$1 AND id=$2"+lock, w, id))
	op.event.PolicyVersion = p.PolicyVersion
	return p, err
}

func (op *operation) advanceAvailability(w string) (int64, error) {
	var revision int64
	err := op.row(`UPDATE gateway_workspaces SET availability_revision=availability_revision+1 WHERE id=$1 RETURNING availability_revision`, w).Scan(&revision)
	return revision, err
}

func (op *operation) recordAvailabilityChange(p *Project, resource, reason string) error {
	revision, err := op.advanceAvailability(p.WorkspaceID)
	if err != nil {
		return err
	}
	op.event.ResourceID, op.event.Reason = resource, reason
	op.event.PreviousRevision, op.event.Revision = p.Revision, revision
	p.Revision = revision
	return nil
}

func projectAvailability(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var body struct {
		Enabled  *bool  `json:"enabled"`
		Revision *int64 `json:"revision"`
	}
	write := op.request.Method == http.MethodPut
	if write {
		if err := decode(op.request, &body, false); err != nil {
			return reply{}, err
		}
		if body.Enabled == nil || body.Revision == nil || *body.Revision < 0 {
			return reply{}, invalid("enabled and a non-negative revision are required")
		}
	}
	p, err := op.lockAvailabilityProject(string(op.gate), body.Revision)
	if err != nil {
		return reply{}, err
	}
	if write && p.subproject {
		var activated bool
		if err := op.row(`SELECT activated FROM gateway_subprojects WHERE workspace_id=$1 AND project_id=$2 AND archived_at IS NULL FOR UPDATE`, p.WorkspaceID, p.ID).Scan(&activated); err != nil {
			return reply{}, missing(err)
		}
		// Initial activation requires a binding preview and explicit approval.
		if !activated || !op.subprojectResourceWrite(p.WorkspaceID) {
			return reply{}, errState
		}
	}
	if write && p.Status == projectArchived {
		return reply{}, errState
	}
	state := availabilityState{ProjectID: p.ID, Status: p.Status, Revision: p.Revision, Enabled: p.Status == projectActive, Alias: op.request.PathValue("alias")}
	if err := op.loadAvailabilityTargets(p.WorkspaceID, &state, write); err != nil {
		return reply{}, err
	}
	if !write || state.Enabled == *body.Enabled {
		op.event.Action = ""
		return respond(200, state), nil
	}
	if state.Alias == "" {
		status := projectSuspended
		if *body.Enabled {
			status = projectActive
		}
		if err := op.changeProjectStatus(&p, status, "availability"); err != nil {
			return reply{}, err
		}
		state.Status = p.Status
	} else {
		if _, err := op.exec(`INSERT INTO gateway_target_availability(workspace_id,project_id,target_kind,target_id,enabled)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(workspace_id,project_id,target_kind,target_id) DO UPDATE SET enabled=excluded.enabled`, p.WorkspaceID, p.ID, state.Kind, state.TargetID, *body.Enabled); err != nil {
			return reply{}, err
		}
		op.event.ReasonCode = "target_availability"
		reason := fmt.Sprintf("%s enabled: %t -> %t", state.Alias, state.Enabled, *body.Enabled)
		if err := op.recordAvailabilityChange(&p, state.Kind+":"+state.TargetID, reason); err != nil {
			return reply{}, err
		}
	}
	state.Enabled, state.Revision = *body.Enabled, p.Revision
	return respond(200, state), nil
}

// Report the publication dependencies for confirmation before a write.
// A group switch has no effect on the individual agents.
func (op *operation) loadAvailabilityTargets(workspace string, state *availabilityState, write bool) error {
	if state.Alias != "" {
		// Only a reviewed current revision can identify an operational target.
		query := `SELECT t.kind,t.id,COALESCE(a.enabled,true)
 FROM gateway_publications b
 JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=(b.workspace_id,b.project_id,b.id,b.current_revision)
 CROSS JOIN LATERAL (SELECT CASE WHEN r.agent_id IS NULL THEN 'group' ELSE 'agent' END, COALESCE(r.agent_id,r.group_id)) t(kind,id)
 LEFT JOIN gateway_target_availability a ON (a.workspace_id,a.project_id,a.target_kind,a.target_id)=(b.workspace_id,b.project_id,t.kind,t.id)
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND b.alias=$3`
		if write {
			query += " FOR UPDATE OF b"
		}
		if err := op.row(query, workspace, state.ProjectID, state.Alias).Scan(&state.Kind, &state.TargetID, &state.Enabled); err != nil {
			return missing(err)
		}
	}

	rows, err := op.rows(`SELECT b.alias FROM gateway_publications b
 JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=(b.workspace_id,b.project_id,b.id,b.current_revision)
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND
 (b.alias=$3 OR (b.enabled AND ($3='' OR ($4='agent' AND r.group_id IS NOT NULL AND EXISTS (
 SELECT FROM gateway_publication_members m WHERE
 (m.workspace_id,m.project_id,m.publication_id,m.revision)=(b.workspace_id,b.project_id,b.id,b.current_revision)
 AND m.agent_id=$5)))))
 ORDER BY b.alias`, workspace, state.ProjectID, state.Alias, state.Kind, state.TargetID)
	if err != nil {
		return err
	}
	state.AffectedAliases, err = collect(rows, func(row scanner) (string, error) {
		var alias string
		err := row.Scan(&alias)
		return alias, err
	})
	return err
}
