package gateway

import (
	"net/http"

	"github.com/lib/pq"
)

type sandboxOption struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Reason string `json:"reason_code,omitempty"`
}

type sandboxModelOption struct {
	ProviderModelRef
	Name     string `json:"name"`
	Currency string `json:"currency"`
}

type sandboxWorkspaceOption struct {
	ID        string                `json:"id"`
	Name      string                `json:"name"`
	Workers   []sandboxOption       `json:"workers"`
	Models    []sandboxModelOption  `json:"models"`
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
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: projectID}
	if _, err := op.requestedRudyResource(scope, false); err != nil {
		return reply{}, err
	}
	p, reason, err := op.rudySandboxProject(scope)
	if err != nil {
		return reply{}, err
	}
	if err := op.authorizeScope(workbenchAgentWrite, scope.WorkspaceID, scope.ProjectID); err != nil {
		return reply{}, err
	}
	out := []sandboxWorkspaceOption{}
	if reason == "" {
		workspace, err := op.workspaceRecord(scope.WorkspaceID)
		if err != nil {
			return reply{}, err
		}
		w := sandboxWorkspaceOption{ID: workspace.ID, Name: workspace.Name, Workers: []sandboxOption{}, Models: []sandboxModelOption{}}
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
			models, err := op.rudySandboxModels(p)
			if err != nil {
				return reply{}, err
			}
			for _, model := range models {
				binding, reason, err := op.rudySandboxBinding(scope, model.ref())
				if err != nil {
					return reply{}, err
				}
				if reason == "" {
					w.Models = append(w.Models, sandboxModelOption{ProviderModelRef: model.ref(), Name: binding.ModelID, Currency: binding.price.Currency})
				}
			}
		}
		out = append(out, w)
	}
	return respond(http.StatusOK, map[string]any{"workspaces": out}), nil
}
