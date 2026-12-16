package gateway

import (
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/lib/pq"
)

func projectRef(v any) (string, string) {
	if m, ok := v.(crObject); ok {
		return regString(m, "id"), regString(m, "slug")
	}
	s, _ := v.(string)
	if consumerProjectID.MatchString(s) {
		return s, ""
	}
	return "", s
}

var errRegistrationSuspended = &apiError{403, "project_suspended", "Project suspended"}

func (op *operation) registrationScope(m crObject) error {
	a := op.actor
	if a.parentProjectID != "" {
		return errProjectInaccessible
	}
	if a.keyID == "" {
		return errUnauthenticated
	}
	if op.request.PathValue("project") != a.ProjectID || !consumerProjectID.MatchString(a.ProjectID) {
		return errProjectInaccessible
	}
	id, slug := projectRef(m["project"])
	if id != "" && id != a.ProjectID {
		return errProjectInaccessible
	}
	var active bool
	err := op.row("SELECT status='active' FROM gateway_projects WHERE workspace_id=$1 AND id=$2 AND ($3='' OR slug=$3)", a.WorkspaceID, a.ProjectID, slug).Scan(&active)
	if err == sql.ErrNoRows {
		return errProjectInaccessible
	}
	if err != nil {
		return err
	}
	if !active {
		return errRegistrationSuspended
	}
	if client := m["accessClient"]; client != nil && client != a.accessClientID {
		return errClientMismatch
	}
	return nil
}
func consumerRegister(op *operation) (reply, error) {
	m, err := registrationInput(op.request, "Register")
	if err != nil {
		return reply{}, err
	}
	if err = op.registrationScope(m); err != nil {
		return reply{}, err
	}
	plan, err := op.planRegistration(m, true)
	if err != nil {
		return reply{}, err
	}
	return op.saveRegistration(m, plan)
}
func consumerRegistration(op *operation) (reply, error) {
	if op.request.URL.RawQuery != "" {
		return reply{}, invalid("Unexpected query")
	}
	if err := op.registrationScope(nil); err != nil {
		return reply{}, err
	}
	return op.registrationResult(op.request.PathValue("registrationId"), 200, nil)
}

func consumerHandshake(op *operation) (reply, error) {
	in, err := registrationInput(op.request, "Handshake")
	if err != nil {
		return reply{}, err
	}
	supported := []string{"agent_bindings", "incremental_sync"}
	negotiated := []string{}
	seen := map[string]bool{}
	for _, field := range []string{"required", "optional"} {
		for _, v := range array(in["capabilities"].(crObject), field) {
			c := v.(string)
			if seen[c] {
				return reply{}, invalid("Duplicate capability")
			}
			seen[c] = true
			if slices.Contains(supported, c) {
				negotiated = append(negotiated, c)
			} else if field == "required" {
				return reply{}, &apiError{400, "unsupported_capability", "Unsupported required capability"}
			}
		}
	}
	a := op.actor
	var workspace, name string
	var expires time.Time
	var revision int64
	err = op.row(`SELECT w.name,l.name,k.expires_at,w.availability_revision FROM gateway_keys k
 JOIN gateway_key_lineages l USING(workspace_id,lineage_id) JOIN gateway_workspaces w ON w.id=k.workspace_id
 WHERE k.workspace_id=$1 AND k.lineage_id=$2 AND k.id=$3`, a.WorkspaceID, a.keyLineageID, a.keyID).Scan(&workspace, &name, &expires, &revision)
	if err != nil {
		return reply{}, err
	}
	projects, problems := []crObject{}, []crObject{}
	for i, v := range array(in, "projects") {
		result, err := op.handshakeProject(v.(crObject))
		if err != nil {
			var fault *apiError
			if !errors.As(err, &fault) || fault.status == 400 || fault.status == 413 {
				return reply{}, err
			}
			problem := regProblem(fault.Code)
			problem["index"] = i
			problems = append(problems, problem)
			continue
		}
		result["index"] = i
		if result["revision"] == nil {
			result["revision"] = max(revision, 1)
		}
		projects = append(projects, result)
	}
	return respond(200, crObject{"workspace": crObject{"id": a.WorkspaceID, "name": workspace}, "apiKey": crObject{"name": name, "expiresAt": expires.UTC()},
		"protocolVersion": "1.0", "supported": supported, "negotiated": negotiated, "projects": projects, "errors": problems}), nil
}
func (op *operation) handshakeProject(m crObject) (crObject, error) {
	original := op.actor
	defer func() { op.actor = original }()
	a := &op.actor
	a.consumerActions = nil
	a.consumerTargets = nil
	if selector, ok := m["subproject"].(crObject); ok {
		return op.handshakeSubproject(m, selector)
	}
	id, slug := projectRef(m["ref"])
	var p consumerProject
	var active, create bool
	err := op.row("SELECT p.id,p.slug,p.name,p.status='active',cp.create_subproject AND NOT ac.subproject_local,c.id,"+effectiveActions+","+effectiveTargets+grantedProjects+
		" AND ($3='' OR p.id=$3) AND ($4='' OR p.slug=$4) FOR SHARE", a.WorkspaceID, a.keyLineageID, id, slug).Scan(&p.ID, &p.Slug, &p.Name, &active, &create, &a.consumerID, pq.Array(&a.consumerActions), pq.Array(&a.consumerTargets))
	if err == sql.ErrNoRows && id != "" && slug == "" {
		return op.handshakeSubproject(m, nil)
	}
	if err == sql.ErrNoRows {
		return nil, errProjectInaccessible
	}
	if err != nil {
		return nil, err
	}
	a.ProjectID = p.ID
	if m["accessClient"] != nil && m["accessClient"] != a.accessClientID {
		return nil, errClientMismatch
	}
	source := regString(m, "source")
	if source != "manifest" && !a.hasConsumerAction("discover") {
		return nil, errRegistrationDenied
	}
	plan := registrationPlan{missing: []crObject{}}
	if source != "discover" {
		if !a.hasConsumerAction("discover") && !a.hasConsumerAction("invoke") && !a.hasConsumerAction("requestAgent") && !(len(array(m, "resources")) > 0 && slices.ContainsFunc(a.consumerActions, registrationAction)) {
			return nil, errRegistrationDenied
		}
		plan, err = op.planRegistration(m, false)
		if err != nil {
			return nil, err
		}
	}
	agents, err := op.handshakeAgents(m, active)
	if err != nil {
		return nil, err
	}
	result := crObject{"name": p.Name, "slug": p.Slug, "parentProjectId": nil, "id": p.ID, "accessClient": a.accessClientID, "available": active, "agents": agents, "missing": plan.missing,
		"permissions": crObject{"access": true, "createSubproject": active && create && a.hasConsumerAction("discover"), "actions": a.consumerActions}}
	if !active {
		result["missing"] = []crObject{}
		plan.problems = append(plan.problems, regProblem("project_suspended"))
	}
	if len(plan.problems) > 0 {
		result["errors"] = plan.problems
	}
	return result, nil
}
