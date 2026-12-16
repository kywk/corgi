package gateway

import (
	"net/http"
	"strings"
	"time"
)

const (
	projectActive    = "active"
	projectSuspended = "suspended"
	projectArchived  = "archived"
)

type projectStatusFields struct {
	subproject      bool
	Status          string     `json:"status"`
	StatusReason    *string    `json:"status_reason"`
	StatusChangedAt *time.Time `json:"status_changed_at"`
}

func (p Project) checkCreation() error {
	if p.Status == projectSuspended {
		return &apiError{http.StatusForbidden, "project_suspended", "Project is suspended"}
	}
	// An embedded host can submit without a Project Key.
	return p.checkWritable()
}

func (p Project) checkWritable() error {
	if p.subproject {
		return errState
	}
	if p.Status == projectArchived {
		return &apiError{http.StatusForbidden, "forbidden", "Project is archived"}
	}
	return nil
}

func (op *operation) checkProjectManagement(p Project) error {
	if op.request.Method == http.MethodGet || op.request.Method == http.MethodHead {
		return nil
	}
	if p.subproject && p.Status != projectArchived && op.subprojectResourceWrite(p.WorkspaceID) {
		return nil
	}
	return p.checkWritable()
}

func setProjectStatus(op *operation) (reply, error) {
	var body struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	body.Reason = strings.TrimSpace(body.Reason)
	if body.Reason == "" || strings.ContainsRune(body.Reason, 0) {
		return reply{}, invalid("A reason is required")
	}
	if body.Status != projectArchived {
		return reply{}, invalid("Only archival is supported here")
	}
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	p, err := op.lockAvailabilityProject(workbenchProjectWrite, nil)
	if err != nil {
		return reply{}, err
	}
	if p.Status == projectArchived || p.subproject {
		return reply{}, errState
	}
	if err := op.checkParentArchive(p); err != nil {
		return reply{}, err
	}
	if err := op.changeProjectStatus(&p, projectArchived, body.Reason); err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, p), nil
}

func (op *operation) changeProjectStatus(p *Project, status, reason string) error {
	before := p.Status
	if _, err := op.exec(`UPDATE gateway_projects SET status=$3,status_reason=$4,status_changed_at=$5 WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, p.ID, status, reason, op.now); err != nil {
		return err
	}
	p.Status, p.StatusReason, p.StatusChangedAt = status, &reason, &op.now
	if status == projectArchived {
		// Leave credentials and accepted work intact, including sibling grants.
		if _, err := op.exec(`UPDATE gateway_consumers c SET create_subproject=false,
 enabled=EXISTS (SELECT FROM gateway_subproject_mappings m JOIN gateway_subprojects s USING(project_id)
 WHERE (m.workspace_id,m.consumer_id)=(c.workspace_id,c.id) OR
 (s.parent_workspace_id,s.parent_project_id,m.access_client_id)=(c.workspace_id,c.project_id,c.access_client_id)
 AND c.lineage_id IS NOT NULL)
 WHERE c.workspace_id=$1 AND c.project_id=$2 AND c.enabled`, p.WorkspaceID, p.ID); err != nil {
			return err
		}
	}
	op.event.ReasonCode = status
	if err := op.recordAvailabilityChange(p, p.ID, before+" -> "+status+": "+reason); err != nil {
		return err
	}
	return op.emit(governanceEvent{
		Type: "project.status_changed", Scope: Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID},
		Subject: eventSubject{Kind: "project", ID: p.ID},
		Data:    map[string]string{"status": status, "reason": reason},
	})
}
