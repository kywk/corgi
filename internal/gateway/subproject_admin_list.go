package gateway

import (
	"database/sql"
	"net/http"
	"time"
)

type spAdminClient struct {
	ID       string `json:"accessClient"`
	Name     string `json:"name"`
	Create   bool   `json:"createSubproject"`
	Rate     int64  `json:"rateLimit"`
	Revision int64  `json:"revision"`
}

type spAdminSummary struct {
	ID          string `json:"id"`
	Parent      string `json:"parentProjectId"`
	External    string `json:"externalProjectId"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Revision    int64  `json:"revision"`
	Configured  int64  `json:"configured"`
	Available   int64  `json:"available"`
	Total       int64  `json:"total"`
	Permissions struct {
		Access  bool `json:"access"`
		Create  bool `json:"createSubproject"`
		Rename  bool `json:"rename"`
		Archive bool `json:"archive"`
	} `json:"permissions"`
	Workspace string     `json:"workspaceId"`
	Client    string     `json:"accessClient"`
	Created   time.Time  `json:"createdAt"`
	LastUsed  *time.Time `json:"lastUsedAt"`
}

type spAdminRejection struct {
	At   time.Time `json:"at"`
	Code string    `json:"code"`
}

type spAdminPage struct {
	LatestRejection *spAdminRejection `json:"latestRejection,omitempty"`
	Revision        int64             `json:"revision"`
	Limit           int64             `json:"limit"`
	Active          int64             `json:"activeCount"`
	Pending         int64             `json:"pendingCount"`
	Clients         []spAdminClient   `json:"clients"`
	Children        []spAdminSummary  `json:"subprojects"`
}

func spAdminList(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	if _, err := eventQueryValues(op.request.URL.RawQuery); err != nil {
		return reply{}, err
	}
	w, p := op.request.PathValue("workspace_id"), op.request.PathValue("project_id")
	var page spAdminPage
	var child bool

	// Quota includes every unarchived child even if its details are hidden.
	err := op.row(`SELECT is_subproject,subproject_policy_revision,subproject_limit,
 (SELECT count(*) FROM gateway_subprojects WHERE parent_workspace_id=$1 AND parent_project_id=$2 AND archived_at IS NULL)
 FROM gateway_projects WHERE workspace_id=$1 AND id=$2`, w, p).Scan(&child, &page.Revision, &page.Limit, &page.Active)
	if err != nil {
		return reply{}, missing(err)
	}
	if child {
		return reply{}, errState
	}
	rows, err := op.rows(`SELECT a.id,a.name,g.create_subproject,a.subproject_rate_limit,a.subproject_policy_revision
 FROM gateway_access_client_projects g JOIN gateway_access_clients a ON (a.workspace_id,a.id)=(g.workspace_id,g.access_client_id)
 WHERE g.workspace_id=$1 AND g.project_id=$2 AND a.enabled AND NOT a.subproject_local AND g.enabled
 AND 'discover'=ANY(g.actions) ORDER BY a.id`, w, p)
	if err != nil {
		return reply{}, err
	}
	page.Clients, err = collect(rows, func(row scanner) (spAdminClient, error) {
		var c spAdminClient
		err := row.Scan(&c.ID, &c.Name, &c.Create, &c.Rate, &c.Revision)
		return c, err
	})
	if err != nil {
		return reply{}, err
	}
	// Expose only the time and outcome, never the attempted external ID,
	// credential, caller or audit record itself.
	if spAdminCanWrite(op, w) && op.can(workbenchProjectWrite, Scope{WorkspaceID: w, ProjectID: p}) {
		var last spAdminRejection
		err = op.row(`SELECT at,outcome FROM gateway_audit
 WHERE project_id=$1 AND workspace_id=$2 AND audit_retained AND action='subproject.create' AND outcome<>'ok'
 ORDER BY at DESC,event_id DESC LIMIT 1`, p, w).Scan(&last.At, &last.Code)
		if err == nil {
			asUTC(&last.At)
			page.LatestRejection = &last
		} else if err != sql.ErrNoRows {
			return reply{}, err
		}
	}
	args := []any{w, p}
	visible := op.scopeFilter(workbenchSettingsRead, &args, "s.workspace_id", "s.project_id")
	rows, err = op.rows(`SELECT s.project_id,s.external_id,p.name,s.revision,s.workspace_id,s.creator_access_client_id,
 s.created_at,s.last_used_at
 FROM gateway_subprojects s JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.workspace_id,s.project_id)
 JOIN gateway_subproject_epochs e ON (e.project_id,e.epoch,e.workspace_id)=(s.project_id,s.epoch,s.workspace_id) AND e.ended_at IS NULL
 WHERE s.parent_workspace_id=$1 AND s.workspace_id=$1 AND s.parent_project_id=$2 AND `+visible+` ORDER BY s.project_id FOR SHARE OF s,p,e`, args...)
	if err != nil {
		return reply{}, err
	}
	page.Children, err = collect(rows, func(row scanner) (spAdminSummary, error) {
		var s spAdminSummary

		err := row.Scan(&s.ID, &s.External, &s.Name, &s.Revision, &s.Workspace, &s.Client, &s.Created, &s.LastUsed)
		if err != nil {
			return s, err
		}
		s.Parent = p
		s.Permissions.Access = true
		asUTC(&s.Created)
		asUTC(s.LastUsed)
		return s, nil
	})
	if err != nil {
		return reply{}, err
	}
	for i := range page.Children {
		child := &page.Children[i]
		snapshot, err := op.subprojectAvailability(w, child.ID, child.Client, []string{"*"})
		if err != nil {
			return reply{}, err
		}
		child.Status = snapshot.Status
		child.Configured, child.Available, child.Total = int64(snapshot.Configured), int64(snapshot.Available), int64(snapshot.Total)
		if child.Status == "PENDING_CONFIGURATION" {
			page.Pending++
		}
	}
	return respond(http.StatusOK, page), nil
}
