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
	archiveReason    = "project_archived"
)

type projectStatusFields struct {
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
	if p.Status == projectArchived {
		return &apiError{http.StatusForbidden, "forbidden", "Project is archived"}
	}
	return nil
}

func (op *operation) checkProjectManagement(p Project) error {
	if op.request.Method == http.MethodGet || op.request.Method == http.MethodHead {
		return nil
	}
	if op.workbenchAccess.action == workbenchKeyIssue || op.workbenchAccess.action == workbenchKeySuspend {
		// Key handlers authorize the Key's scope before checking whether the change is allowed.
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
	switch body.Status {
	case projectActive, projectSuspended, projectArchived:
	default:
		return reply{}, invalid("Invalid Project status")
	}

	// Changing a Project's lifecycle needs project.write on the whole platform
	// as well as on this Workspace.
	if err := op.authorizeScope(workbenchProjectWrite, "", ""); err != nil {
		return reply{}, err
	}
	p, err := op.pathProject(workbenchProjectWrite)
	if err != nil {
		return reply{}, err
	}
	if p.Status == projectArchived {
		return reply{}, errState
	}
	if p.Status == body.Status {
		op.event.Action = ""
		return respond(http.StatusOK, p), nil
	}

	p, err = scanProject(op.row(`UPDATE gateway_projects SET status=$3,status_reason=$4,status_changed_at=$5
		WHERE workspace_id=$1 AND id=$2 RETURNING `+projectFields, p.WorkspaceID, p.ID, body.Status, body.Reason, op.now))
	if err != nil {
		return reply{}, err
	}
	if p.Status == projectArchived {
		if err := op.archiveProject(p); err != nil {
			return reply{}, err
		}
	}
	op.event.ReasonCode, op.event.Reason = p.Status, body.Reason
	err = op.emit(governanceEvent{
		Type: "project.status_changed", ProjectID: p.ID,
		Subject: eventSubject{Kind: "project", ID: p.ID},
		Data:    map[string]string{"status": p.Status, "reason": body.Reason},
	})
	return respond(http.StatusOK, p), err
}

func (op *operation) archiveProject(p Project) error {
	rows, err := op.rows(`SELECT id,COALESCE(lineage_id,id) FROM gateway_keys
		WHERE workspace_id=$1 AND project_id=$2 AND revoked_at IS NULL ORDER BY id`, p.WorkspaceID, p.ID)
	if err != nil {
		return err
	}
	keys, err := collect(rows, func(row scanner) (ProjectKey, error) {
		key := ProjectKey{ProjectID: p.ID}
		err := row.Scan(&key.ID, &key.LineageID)
		return key, err
	})
	if err != nil {
		return err
	}
	for _, key := range keys {
		changed, err := op.revokeProjectKey(key, archiveReason)
		if err != nil {
			return err
		}
		if changed {
			if err := op.audit(AuditEvent{At: op.now, Action: "key.revoke", Outcome: "ok", ReasonCode: archiveReason,
				ProjectID: p.ID, PolicyVersion: p.PolicyVersion, CredentialID: key.ID, Actor: op.event.Actor}); err != nil {
				return err
			}
		}
	}
	if err := op.cancelKeylessProjectTasks(p.ID); err != nil {
		return err
	}
	return op.expire()
}

func (op *operation) cancelKeylessProjectTasks(projectID string) error {
	rows, err := op.rows(taskSelect+` WHERE t.project_id=$1 AND t.key_id IS NULL
		AND t.status IN ('queued','running','waiting_input') ORDER BY t.id`, projectID)
	if err != nil {
		return err
	}
	tasks, err := collect(rows, scanTask)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if _, err := op.cancel(task.Task); err != nil {
			return err
		}
		if err := op.audit(AuditEvent{At: op.now, Action: "task.cancel", Outcome: "ok", ReasonCode: archiveReason,
			ProjectID: projectID, WorkspaceID: task.WorkspaceID, UserID: task.UserID, PolicyVersion: task.PolicyVersion,
			TaskID: task.ID, AgentID: task.AgentID, Actor: op.event.Actor}); err != nil {
			return err
		}
	}
	return nil
}
