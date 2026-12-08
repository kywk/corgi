package gateway

import (
	"cmp"
	"net/http"
	"slices"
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

func rudySandboxOptions(op *operation, projectID string) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	if _, err := op.requestedAgentResource(projectID, false); err != nil {
		return reply{}, err
	}
	p, err := op.project(projectID)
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
		scope := Scope{projectID, w.ID}
		if !slices.Contains(p.Policy.WorkspaceIDs, w.ID) || op.authorize(scope, agentResourceManagerRoles...) != nil {
			continue
		}
		w.TestSites = op.gateway.sandboxTestSiteOptions(scope)
		for key, caps := range op.gateway.resourcePolicyHosts {
			if key.projectID != projectID || key.workspaceID != w.ID || key.route != routeGateway || !rudySandboxIsolation(caps) {
				continue
			}
			n, err := op.node(key.nodeID)
			if err == errNotFound {
				continue
			}
			if err != nil {
				return reply{}, err
			}
			reason, err := op.rudySandboxWorker(n, scope, "")
			if err != nil {
				return reply{}, err
			}
			if reason != "worker_scope_unavailable" && slices.Contains(p.Policy.ResourcePools, n.PoolID) {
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
		slices.SortFunc(w.Workers, func(a, b sandboxOption) int {
			return cmp.Compare(a.ID, b.ID)
		})
		out = append(out, w)
	}
	return respond(http.StatusOK, map[string]any{"workspaces": out}), nil
}
