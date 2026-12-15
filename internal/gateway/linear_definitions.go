package gateway

import (
	"encoding/json"
	"errors"
	"strconv"
)

func (g *Gateway) linearRoutes() {
	const p = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}"
	const defs = p + "/workflow-definitions"
	const d = defs + "/{definition_id}"
	g.route("GET "+defs, workbenchAgentWrite, "", linearDefinitions)
	g.route("GET "+d, workbenchAgentWrite, "", linearDefinitions)
	g.route("GET "+d+"/versions/{version}", workbenchAgentWrite, "", linearDefinitions)
	g.route("PUT "+d, workbenchAgentWrite, "linear.save", linearDefinitions)
	g.route("POST "+d+"/validate", workbenchAgentWrite, "linear.validate", linearDefinitions)
	g.isolatedEvaluationRoute("POST "+d+"/trial", workbenchEvaluate, "linear.trial", linearDefinitions)
	g.route("POST "+d+"/approve", workbenchWorkflowApprove, "linear.approve", linearDefinitions)
	g.route("POST "+d+"/publish", workbenchPublish, "linear.publish", linearDefinitions)
	const r = "/v1/projects/{project}/linear-runs/{run_id}"
	g.route("POST /v1/projects/{project}/linear-runs", gateConsumer, "linear.start", linearHost)
	g.route("GET "+r, gateConsumer, "", linearHost)
	g.route("POST "+r+"/dispatch", gateConsumer, "linear.dispatch", linearHost)
	g.route("POST "+r+"/reports", gateConsumer, "linear.report", linearHost)
	g.route("POST "+r+"/cancel", gateConsumer, "linear.cancel", linearHost)
	g.route("POST "+p+"/linear-runs/{run_id}/approval", workbenchWorkflowApprove, "linear.approval", linearHost)
}

func (op *operation) requireLinearReviewer(s Scope, actor string, a agentResourcePolicyAuthority) error {
	active, err := op.reviewAuthorityActive(actor, workbenchWorkflowApprove, s, a.CredentialID, a.LDAPConfigID, a.LDAPGroups)
	if err != nil {
		return err
	}
	if !active {
		return errForbidden
	}
	return nil
}

type linearDefinition struct {
	authority agentResourcePolicyAuthority
	Scope
	ID        string       `json:"definition_id"`
	Revision  int64        `json:"revision"`
	Graph     linearGraph  `json:"graph"`
	Editor    string       `json:"updated_by"`
	Published int64        `json:"published_version"`
	Trial     *linearCheck `json:"trial,omitempty"`
	Approved  string       `json:"approved_by,omitempty"`
}

type linearSave struct {
	Expected *int64      `json:"expected_revision"`
	Graph    linearGraph `json:"graph"`
}

func (op *operation) linearDefinition(s Scope, id string, version int64) (linearDefinition, error) {
	var d linearDefinition
	var raw, authority []byte
	err := op.row(`SELECT document,review_authority FROM gateway_linear_definitions WHERE workspace_id=$1 AND project_id=$2 AND definition_id=$3 AND version=$4`, s.WorkspaceID, s.ProjectID, id, version).Scan(&raw, &authority)
	if err != nil {
		return d, missing(err)
	}
	if err := json.Unmarshal(authority, &d.authority); err != nil {
		return d, err
	}
	err = json.Unmarshal(raw, &d)
	return d, err
}

func (op *operation) writeLinearDefinition(d linearDefinition, version int64) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	authority, err := json.Marshal(d.authority)
	if err != nil {
		return err
	}
	query := `INSERT INTO gateway_linear_definitions(workspace_id,project_id,definition_id,version,document,review_authority) VALUES($1,$2,$3,$4,$5,$6)`
	if version == 0 {
		query += ` ON CONFLICT(workspace_id,project_id,definition_id,version) DO UPDATE SET document=excluded.document,review_authority=excluded.review_authority`
	}
	_, err = op.exec(query, d.WorkspaceID, d.ProjectID, d.ID, version, raw, authority)
	return err
}

func linearDefinitions(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	if op.request.URL.RawQuery != "" {
		return reply{}, invalid("Unexpected query")
	}
	p, err := op.pathProject(string(op.gate))
	if err != nil {
		return reply{}, err
	}
	s := Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}
	id := op.request.PathValue("definition_id")
	if id == "" {
		var raw json.RawMessage
		err := op.row(`SELECT COALESCE(jsonb_agg(document ORDER BY definition_id),'[]') FROM gateway_linear_definitions WHERE workspace_id=$1 AND project_id=$2 AND version=0`, s.WorkspaceID, s.ProjectID).Scan(&raw)
		return respond(200, map[string]any{"definitions": raw}), err
	}
	if !validID(id) {
		return reply{}, invalid("Invalid definition_id")
	}
	var version int64
	if v := op.request.PathValue("version"); v != "" {
		version, err = strconv.ParseInt(v, 10, 64)
		if err != nil || version < 1 {
			return reply{}, invalid("Invalid version")
		}
	}
	op.event.ResourceID = id
	d, err := op.linearDefinition(s, id, version)
	action := op.event.Action
	if action == "linear.save" && errors.Is(err, errNotFound) {
		err = nil
	}
	if err != nil || action == "" {
		return respond(200, d), err
	}
	if err := p.checkCreation(); err != nil {
		return reply{}, err
	}
	actor := op.actor.Actor.ID
	if action == "linear.save" {
		var b linearSave
		if err := op.decodeWorkflow(&b); err != nil {
			return reply{}, err
		}
		if b.Expected == nil || *b.Expected < 0 {
			return reply{}, invalid("expected_revision required")
		}
		if *b.Expected != d.Revision {
			return reply{}, errVersion
		}
		if _, err := b.Graph.index(); err != nil {
			return reply{}, err
		}
		d = linearDefinition{Scope: s, ID: id, Revision: d.Revision + 1, Graph: b.Graph, Editor: actor, Published: d.Published}
	} else {
		var b struct {
			Revision int64 `json:"revision"`
		}
		if err := op.decodeWorkflow(&b); err != nil {
			return reply{}, err
		}
		if b.Revision != d.Revision {
			return reply{}, errVersion
		}
		op.event.Revision = d.Revision
		if action == "linear.trial" {
			if _, err := op.evaluationScope(); err != nil {
				return reply{}, err
			}
		}
		if action == "linear.approve" && d.Editor == actor {
			return reply{}, errForbidden
		}
		if action == "linear.trial" && d.Trial != nil || action == "linear.approve" && d.Approved != "" || action == "linear.publish" && d.Published == d.Revision {
			op.event.Action = ""
			return respond(200, d), nil
		}
		check, err := op.checkLinear(d, action == "linear.trial", nil)
		if err != nil {
			return reply{}, err
		}
		switch action {
		case "linear.validate":
			return respond(200, check), nil
		case "linear.trial":
			d.Trial = &check
		case "linear.approve":
			if d.Trial == nil {
				return reply{}, errVersion
			}
			d.authority, err = op.captureAgentResourcePolicyAuthority()
			if err != nil {
				return reply{}, err
			}
			d.Approved = actor
		case "linear.publish":
			if d.Approved == "" || d.Trial == nil {
				return reply{}, errVersion
			}
			if err := op.requireLinearReviewer(s, d.Approved, d.authority); err != nil {
				return reply{}, err
			}
			d.Published = d.Revision
			if err := op.writeLinearDefinition(d, d.Revision); err != nil {
				return reply{}, err
			}
		}
	}
	op.event.Revision = d.Revision
	return respond(200, d), op.writeLinearDefinition(d, 0)
}
