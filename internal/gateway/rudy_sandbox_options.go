package gateway

import (
	"net/http"
	"slices"

	"github.com/lib/pq"
)

type sandboxOption struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Reason   string `json:"reason_code,omitempty"`
	Currency string `json:"currency,omitempty"`
}

type sandboxWorkspaceOption struct {
	ID        string                `json:"id"`
	Name      string                `json:"name"`
	Workers   []sandboxOption       `json:"workers"`
	Models    []sandboxOption       `json:"models"`
	TestSites []sandboxTestSiteView `json:"test_sites,omitempty"`
}

func (op *operation) rudySandboxWorkers(scope Scope, pools []string) ([]Node, error) {
	var ids []string
	for key, caps := range op.gateway.resourcePolicyHosts {
		if key.projectID == scope.ProjectID && key.workspaceID == scope.WorkspaceID && key.route == routeGateway && rudySandboxIsolation(caps) {
			ids = append(ids, key.nodeID)
		}
	}
	rows, err := op.rows(nodeSelect+` WHERE n.id=ANY($1) AND n.pool_id=ANY($2) ORDER BY n.id`, pq.Array(ids), pq.Array(pools))
	if err != nil {
		return nil, err
	}
	return collect(rows, op.scanNode)
}

func rudySandboxOptions(op *operation, projectID string) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	if _, err := op.requestedAgentResource(projectID, false); err != nil {
		return reply{}, err
	}
	p, err := op.project(op.request.PathValue("workspace_id"), projectID)
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT id,name FROM gateway_workspaces WHERE project_id=$1 AND enabled ORDER BY id`, projectID)
	if err != nil {
		return reply{}, err
	}
	workspaces, err := collect(rows, func(row scanner) (sandboxWorkspaceOption, error) {
		w := sandboxWorkspaceOption{Workers: []sandboxOption{}, Models: []sandboxOption{}}
		err := row.Scan(&w.ID, &w.Name)
		return w, err
	})
	if err != nil {
		return reply{}, err
	}
	out := make([]sandboxWorkspaceOption, 0, len(workspaces))
	for _, w := range workspaces {
		scope := Scope{WorkspaceID: w.ID, ProjectID: projectID}
		if !slices.Contains(p.Policy.WorkspaceIDs, w.ID) || op.authorize(workbenchAgentWrite, scope) != nil {
			continue
		}
		w.TestSites = op.gateway.sandboxTestSiteOptions(scope)
		workers, err := op.rudySandboxWorkers(scope, p.Policy.ResourcePools)
		if err != nil {
			return reply{}, err
		}
		for _, n := range workers {
			reason, err := op.rudySandboxWorker(n, scope, "")
			if err != nil {
				return reply{}, err
			}
			if reason != "worker_scope_unavailable" {
				w.Workers = append(w.Workers, sandboxOption{ID: n.ID, Name: n.Name, Reason: reason})
			}
		}
		if len(w.Workers) > 0 {
			for _, modelID := range p.Policy.ModelIDs {
				binding, reason, err := op.rudySandboxBinding(scope, modelID)
				if err != nil {
					return reply{}, err
				}
				if reason == "" {
					w.Models = append(w.Models, sandboxOption{ID: modelID, Name: binding.Name, Currency: binding.price.Currency})
				}
			}
		}
		out = append(out, w)
	}
	return respond(http.StatusOK, map[string]any{"workspaces": out}), nil
}
