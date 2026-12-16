package gateway

import (
	"crypto/rand"
	"database/sql"
	"github.com/lib/pq"
)

type reviewPin struct {
	ID       string `json:"bindingId"`
	Revision int64  `json:"bindingRevision"`
}
type reviewEffects struct {
	Bindings []reviewPin `json:"bindings"`
	Clients  []string    `json:"clients,omitempty"`
	Projects []string    `json:"projects,omitempty"`
	Targets  []string    `json:"targets,omitempty"`
	Tasks    []string    `json:"tasks,omitempty"`
}

func (op *operation) freezeBinding(p reviewPlan) (reviewPin, error) {
	var pin reviewPin
	if len(p.Missing) != 0 || len(p.Members) == 0 || p.hash() == "" {
		return pin, errReviewConflict
	}
	err := op.row("SELECT id FROM gateway_agent_bindings WHERE "+regScope+" AND requirement_id=$4 ORDER BY id LIMIT 1 FOR UPDATE", op.regArgs(p.Requirement)...).Scan(&pin.ID)
	if err == sql.ErrNoRows {
		pin.ID = "bind_" + rand.Text()
		_, err = op.exec("INSERT INTO gateway_agent_bindings VALUES($1,$2,$3,$4,$5)", op.regArgs(pin.ID, p.Requirement)...)
	}
	if err != nil {
		return pin, err
	}
	err = op.row(`INSERT INTO gateway_binding_revisions(workspace_id,project_id,access_client_id,binding_id,revision,requirement_id,requirement_revision,publication_id,publication_revision,candidate_hash,contract_snapshot,policy_snapshot,dispatch_policy,status)
 SELECT $1,$2,$3,$4,coalesce(max(revision),0)+1,$5,$6,$7,$8,$9,$10,$11,$12,'reviewing' FROM gateway_binding_revisions WHERE `+regScope+" AND binding_id=$4 RETURNING revision", op.regArgs(pin.ID, p.Requirement, p.RequirementRevision, p.ID, p.Revision, p.hash(), reviewJSON(p.Contract), reviewJSON(p.Policy), p.Policy["dispatchPolicy"])...).Scan(&pin.Revision)
	if err != nil {
		return pin, err
	}
	for i, r := range p.Resources {
		_, err = op.exec(`INSERT INTO gateway_binding_resources(workspace_id,project_id,access_client_id,binding_id,binding_revision,resource_id,resource_revision,source,position)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, op.regArgs(pin.ID, pin.Revision, r.ID, r.Revision, r.Source, i+1)...)
		if err != nil {
			return pin, err
		}
	}
	for i, id := range p.Members {
		_, err = op.exec("INSERT INTO gateway_binding_members VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)", op.regArgs(pin.ID, pin.Revision, p.ID, p.Revision, id, i+1, reviewJSON(p.ceiling()))...)
		if err != nil {
			return pin, err
		}
	}
	_, err = op.exec("UPDATE gateway_binding_revisions SET status='approved' WHERE "+regScope+" AND binding_id=$4 AND revision=$5", op.regArgs(pin.ID, pin.Revision)...)
	return pin, err
}

func (op *operation) reviewImpact(id string, rev int64, resource bool) (reviewEffects, error) {
	impact := reviewEffects{Bindings: []reviewPin{}}
	rows, err := op.rows(`SELECT b.binding_id,b.revision,b.access_client_id,coalesce(pr.group_id,pr.agent_id),
 ARRAY(SELECT m.agent_id FROM gateway_binding_members m WHERE (m.workspace_id,m.project_id,m.access_client_id,m.binding_id,m.binding_revision)=(b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision)),
 ARRAY(SELECT t.task_id FROM gateway_execution_binding_pins t WHERE (t.workspace_id,t.project_id,t.access_client_id,t.binding_id,t.binding_revision)=(b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision))
 FROM gateway_binding_revisions b JOIN gateway_publication_revisions pr ON
 (pr.workspace_id,pr.project_id,pr.publication_id,pr.revision)=(b.workspace_id,b.project_id,b.publication_id,b.publication_revision)
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND
 CASE WHEN $5 THEN EXISTS(SELECT FROM gateway_binding_resources r WHERE
 (r.workspace_id,r.project_id,r.access_client_id,r.binding_id,r.binding_revision)=(b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision)
 AND r.project_resource_id=$3 AND ($4::bigint=0 OR r.resource_revision=$4))
 ELSE b.binding_id=$3 AND ($4=0 OR b.revision=$4) END ORDER BY b.binding_id,b.revision`, op.actor.WorkspaceID, op.actor.ProjectID, id, rev, resource)
	if err != nil {
		return impact, err
	}
	defer rows.Close()
	for rows.Next() {
		var pin reviewPin
		var client, target string
		var agents, tasks []string
		if err := rows.Scan(&pin.ID, &pin.Revision, &client, &target, pq.Array(&agents), pq.Array(&tasks)); err != nil {
			return impact, err
		}
		impact.Bindings = append(impact.Bindings, pin)
		impact.Clients = append(impact.Clients, client)
		impact.Targets = append(append(impact.Targets, target), agents...)
		impact.Tasks = append(impact.Tasks, tasks...)
	}
	impact.Clients = reviewSet(impact.Clients)
	impact.Targets = reviewSet(impact.Targets)
	impact.Tasks = reviewSet(impact.Tasks)
	if len(impact.Bindings) > 0 {
		impact.Projects = []string{op.actor.ProjectID}
	}
	return impact, rows.Err()
}
