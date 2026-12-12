package gateway

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/lib/pq"
)

type setupAgent struct {
	AgentID  string `json:"agent_id"`
	Revision *int64 `json:"revision"` // zero is an explicit unpublished assignment
}

type setupPlan struct {
	TemplateKey     string                   `json:"template_key,omitempty"`
	TemplateVersion int64                    `json:"template_version,omitempty"`
	Models          []ProviderModelRef       `json:"models"`
	Agents          []setupAgent             `json:"agents"`
	Resources       []AgentResourceReference `json:"resources"`
}

type projectSetup struct {
	setupPlan
	Revision  int64  `json:"revision"`
	UpdatedBy string `json:"updated_by,omitempty"`
	Partial   bool   `json:"partial"`
}

type setupRequest struct {
	setupPlan
	ExpectedRevision *int64 `json:"expected_revision"`
}

func (b setupRequest) validate() error {
	switch b.TemplateKey {
	case "chat", "document", "code", "automation", "blank":
	default:
		return invalid("Unknown setup template")
	}
	if b.ExpectedRevision == nil || *b.ExpectedRevision < 0 || b.TemplateVersion < 1 ||
		b.Models == nil || b.Agents == nil || b.Resources == nil ||
		len(b.Models) > 64 || len(b.Agents) > 64 || len(b.Resources) > 64 {
		return invalid("Invalid setup revision, template version or selection")
	}
	models := map[ProviderModelRef]bool{}
	for _, m := range b.Models {
		if !m.valid() || models[m] {
			return invalid("Invalid or duplicate model")
		}
		models[m] = true
	}
	agents := map[string]bool{}
	for _, a := range b.Agents {
		if !validID(a.AgentID) || a.Revision == nil || *a.Revision < 0 || agents[a.AgentID] {
			return invalid("Invalid or duplicate Agent")
		}
		agents[a.AgentID] = true
	}
	resources := map[string]bool{}
	for _, r := range b.Resources {
		if !validID(r.ResourceID) || r.Revision < 1 || resources[r.ResourceID] {
			return invalid("Invalid or duplicate resource")
		}
		resources[r.ResourceID] = true
	}
	return nil
}

func getProjectSetup(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchSettingsRead)
	if err != nil {
		return reply{}, err
	}
	var out projectSetup
	var raw []byte
	err = op.row(`SELECT revision,updated_by,plan FROM gateway_project_setup WHERE workspace_id=$1 AND project_id=$2`, p.WorkspaceID, p.ID).Scan(&out.Revision, &out.UpdatedBy, &raw)
	if err == sql.ErrNoRows {
		out.setupPlan = setupPlan{Models: []ProviderModelRef{}, Agents: []setupAgent{}, Resources: []AgentResourceReference{}}
		return respond(http.StatusOK, out), nil
	}
	if err != nil {
		return reply{}, err
	}
	if err = json.Unmarshal(raw, &out.setupPlan); err != nil {
		return reply{}, err
	}
	out.Partial, err = op.filterSetup(Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}, &out.setupPlan)
	return respond(http.StatusOK, out), err
}

func updateProjectSetup(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchProjectWrite)
	if err != nil {
		return reply{}, err
	}
	if err = p.checkWritable(); err != nil {
		return reply{}, err
	}
	var body setupRequest
	if err = decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if err = body.validate(); err != nil {
		return reply{}, err
	}
	partial, err := op.filterSetup(Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}, &body.setupPlan)
	if err != nil {
		return reply{}, err
	}
	if partial {
		return reply{}, errNotFound
	}
	out := projectSetup{setupPlan: body.setupPlan, UpdatedBy: op.actor.Actor.ID}
	raw, err := json.Marshal(out.setupPlan)
	if err != nil {
		return reply{}, err
	}
	if *body.ExpectedRevision == 0 {
		err = op.row(`INSERT INTO gateway_project_setup(workspace_id,project_id,revision,updated_by,plan)
            VALUES ($1,$2,1,$3,$4) ON CONFLICT DO NOTHING RETURNING revision`, p.WorkspaceID, p.ID, out.UpdatedBy, raw).Scan(&out.Revision)
	} else {
		err = op.row(`UPDATE gateway_project_setup SET revision=revision+1,updated_by=$3,plan=$4
            WHERE workspace_id=$1 AND project_id=$2 AND revision=$5 RETURNING revision`, p.WorkspaceID, p.ID, out.UpdatedBy, raw, *body.ExpectedRevision).Scan(&out.Revision)
	}
	if err == sql.ErrNoRows {
		return reply{}, errVersion
	}
	return respond(http.StatusOK, out), err
}

// Read and write share the same eligibility checks. Never persist a filtered
// subset on PUT or expose the number or identity of unavailable selections.
func (op *operation) filterSetup(scope Scope, plan *setupPlan) (bool, error) {
	before := len(plan.Models) + len(plan.Agents) + len(plan.Resources)
	if len(plan.Models) > 0 {
		allowed := map[ProviderModelRef]bool{}
		if op.can(providerBindingRead, Scope{WorkspaceID: scope.WorkspaceID}) {
			ids := make([]string, 0, len(plan.Models))
			for _, m := range plan.Models {
				ids = append(ids, m.ModelID)
			}
			models, err := op.selectableProviderModels(scope.WorkspaceID, ids)
			if err != nil {
				return false, err
			}
			for _, m := range models {
				if m.readyOn(routeGateway) || m.readyOn(routeNodeDirect) {
					allowed[m.ref()] = true
				}
			}
		}
		plan.Models = slices.DeleteFunc(plan.Models, func(m ProviderModelRef) bool { return !allowed[m] })
	}
	if len(plan.Agents) > 0 {
		allowed := map[string]int64{}
		if op.can(workbenchAgentWrite, scope) {
			assignments, err := op.workspaceAgents(scope.ProjectID, scope.WorkspaceID)
			if err != nil {
				return false, err
			}
			for _, a := range assignments {
				allowed[a.AgentID] = a.Revision
			}
		}
		plan.Agents = slices.DeleteFunc(plan.Agents, func(a setupAgent) bool {
			rev, ok := allowed[a.AgentID]
			return !ok || rev != *a.Revision
		})
	}
	if len(plan.Resources) > 0 {
		ids := make([]string, 0, len(plan.Resources))
		revisions := make([]int64, 0, len(plan.Resources))
		for _, r := range plan.Resources {
			ids = append(ids, r.ResourceID)
			revisions = append(revisions, r.Revision)
		}
		rows, err := op.rows(`SELECT v.resource_id,v.revision`+agentResourceVersionData+`
            JOIN unnest($1::text[],$2::bigint[]) AS pin(id,rev) ON pin.id=v.resource_id AND pin.rev=v.revision
            WHERE r.archive IS NULL AND x.resource_id IS NULL AND v.body_purged_at IS NULL
            AND (($3 AND r.workspace_id IS NULL) OR ($4 AND r.workspace_id=$5 AND r.project_id=$6))`,
			pq.Array(ids), pq.Array(revisions), op.can(gateSession, Scope{}), op.can(gateSession, scope), scope.WorkspaceID, scope.ProjectID)
		if err != nil {
			return false, err
		}
		allowed, err := collect(rows, func(row scanner) (AgentResourceReference, error) {
			var ref AgentResourceReference
			return ref, row.Scan(&ref.ResourceID, &ref.Revision)
		})
		if err != nil {
			return false, err
		}
		plan.Resources = slices.DeleteFunc(plan.Resources, func(r AgentResourceReference) bool { return !slices.Contains(allowed, r) })
	}
	return before != len(plan.Models)+len(plan.Agents)+len(plan.Resources), nil
}
