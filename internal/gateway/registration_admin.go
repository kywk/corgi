package gateway

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type reviewRequest struct {
	*operation
	project         Project
	scope           Scope
	reg             string
	items           []regItem
	runtimeByClient map[string]*reviewRuntime
	input           crObject
	operationID     string
}

func (g *Gateway) registrationAdminRoutes() {
	const root = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}"
	const reg = "/registrations/{registrationId}"
	g.mux.HandleFunc("GET "+root+"/access-clients/{accessClient}/instances", g.reviewHandler("instance.read", "", (*reviewRequest).instances))
	g.mux.HandleFunc("GET "+root+"/registrations", g.reviewHandler("registration.read", "", (*reviewRequest).queue))
	g.mux.HandleFunc("GET "+root+reg, g.reviewHandler("registration.read", "", (*reviewRequest).detail))
	g.mux.HandleFunc("POST "+root+reg+"/preview", g.reviewHandler("registration.preview", "Preview", (*reviewRequest).preview))
	g.mux.HandleFunc("POST "+root+reg+"/test", g.reviewHandler("registration.test", "Trial", (*reviewRequest).startTrial))
	g.mux.HandleFunc("GET "+root+reg+"/trials/{trialId}", g.reviewHandler("registration.test", "", (*reviewRequest).readTrial))
	g.mux.HandleFunc("POST "+root+reg+"/decisions", g.reviewHandler("registration.decide", "Decisions", (*reviewRequest).decisions))
	g.mux.HandleFunc("POST "+root+"/bindings/{bindingId}/actions", g.reviewHandler("binding.manage", "BindingAction", (*reviewRequest).action))
	g.mux.HandleFunc("POST "+root+"/resources/{resourceId}/actions", g.reviewHandler("resource.manage", "Action", (*reviewRequest).action))
	g.mux.HandleFunc("POST "+root+"/access-clients/{accessClient}/export", g.reviewHandler("binding.export", "Export", (*reviewRequest).export))
}

func (g *Gateway) reviewHandler(gate, body string, run func(*reviewRequest) (crObject, error)) http.HandlerFunc {
	action := ""
	if body != "" && body != "Preview" {
		action = gate
	}
	return routeHandler(func(req *http.Request) (reply, error) {
		if req.Header.Get("Authorization") != "" {
			return reply{}, errUnauthenticated
		}
		return g.execute(req, Gate(gate), action, func(op *operation) (reply, error) {
			if !op.namedReleaseActor() || len(op.actor.sessionHash) == 0 || op.actor.credentialID != "" {
				return reply{}, errRegistrationDenied
			}
			p, err := op.pathProject(gate)
			if err != nil {
				return reply{}, err
			}
			op.actor.WorkspaceID = p.WorkspaceID
			op.actor.ProjectID = p.ID
			q := reviewRequest{operation: op, project: p, scope: Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}, reg: op.request.PathValue("registrationId")}
			if q.reg != "" {
				if err := q.load(); err != nil {
					return reply{}, err
				}
			}
			if body != "" {
				q.input, err = registrationInput(op.request, body)
				if err != nil {
					return reply{}, err
				}
				q.operationID = regString(q.input, "operationId")
			} else if q.reg != "" && op.request.URL.RawQuery != "" {
				return reply{}, invalid("Unexpected query")
			}
			if action != "" {
				return q.mutate(action, run)
			}
			result, err := run(&q)
			return respond(200, result), err
		})
	})
}

func (q *reviewRequest) load() error {
	err := q.row("SELECT access_client_id FROM gateway_registrations WHERE workspace_id=$1 AND project_id=$2 AND id=$3", q.scope.WorkspaceID, q.scope.ProjectID, q.reg).Scan(&q.actor.accessClientID)
	if err != nil {
		return missing(err)
	}
	q.items, err = q.registrationItems(q.reg)
	return err
}

func (q *reviewRequest) mutate(action string, run func(*reviewRequest) (crObject, error)) (reply, error) {
	status := 200
	if action == "registration.test" {
		status = 202
	}
	if q.input["action"] == "enable" || action == "registration.test" || action == "binding.export" || action == "registration.decide" {
		if err := q.project.checkWritable(); err != nil {
			return reply{}, err
		}
	}
	args := []any{q.scope.WorkspaceID, q.scope.ProjectID, q.actor.Actor.ID, action, q.operationID}
	digest := crHash(reviewJSON([]any{q.request.URL.Path, q.input}))
	var hash string
	var raw []byte
	err := q.row(`SELECT request_hash,response FROM gateway_registration_operations WHERE workspace_id=$1 AND project_id=$2 AND actor_id=$3 AND action=$4 AND operation_id=$5`, args...).Scan(&hash, &raw)
	if err != nil && err != sql.ErrNoRows {
		return reply{}, err
	}
	replay := err == nil
	if replay {
		if hash != digest {
			return reply{}, &apiError{409, "idempotency_conflict", "Operation already used"}
		}
		// Never retain exported bodies in the idempotency ledger. Recheck access
		// and retention on every download, including exact retries.
		if action != "binding.export" {
			q.event.Action = ""
			return respond(status, json.RawMessage(raw)), nil
		}
	}
	result, err := run(q)
	if err != nil {
		return reply{}, err
	}
	if !replay {
		saved := result
		if action == "binding.export" {
			saved = crObject{"bindings": q.input["bindings"], "mode": q.input["mode"]}
		}
		_, err = q.exec(`INSERT INTO gateway_registration_operations(workspace_id,project_id,actor_id,action,operation_id,request_hash,response) VALUES($1,$2,$3,$4,$5,$6,$7)`, append(args, digest, reviewJSON(saved))...)
	}
	return respond(status, result), err
}

func (q *reviewRequest) queue() (crObject, error) {
	params, err := url.ParseQuery(q.request.URL.RawQuery)
	if err != nil {
		return nil, invalid("Invalid query")
	}
	schemas, err := registrationSchemas()
	if err != nil {
		return nil, err
	}
	limit := 50
	for key, values := range params {
		if len(values) != 1 || values[0] == "" {
			return nil, invalid("Invalid filter")
		}
		v := values[0]
		valid := true
		switch key {
		case "cursor":
		case "limit":
			limit, err = strconv.Atoi(v)
			valid = err == nil && limit > 0 && limit <= 200
		case "accessClient":
			valid = managedClientID.MatchString(v)
		case "kind":
			valid = slices.Contains([]string{"agent", "skill", "harness", "namespace", "retirement"}, v)
		case "status":
			valid = schemas["State"].Validate(v) == nil
		default:
			valid = false
		}
		if !valid {
			return nil, invalid("Invalid filter")
		}
	}
	cursor := params.Get("cursor")
	params.Del("cursor")
	signature := func(id string) string {
		return base64.RawURLEncoding.EncodeToString(jsonHash([]any{q.actor.Actor.ID, q.actor.sessionHash, q.scope, params.Encode(), id}))
	}
	after := ""
	if cursor != "" {
		sig, id, ok := strings.Cut(cursor, ".")
		after = id
		if !ok || sig != signature(id) || !strings.HasPrefix(after, "reg_") {
			return nil, invalid("Invalid cursor")
		}
	}
	rows, err := q.rows(`SELECT a.id FROM gateway_registrations a WHERE a.workspace_id=$1 AND a.project_id=$2
 AND ($6='' OR (a.created_at,a.id)<(SELECT prev.created_at,prev.id FROM gateway_registrations prev WHERE prev.workspace_id=$1 AND prev.project_id=$2 AND prev.id=$6))
 AND EXISTS(SELECT FROM gateway_registration_items i JOIN gateway_registration_candidates c
 ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=(i.workspace_id,i.project_id,i.access_client_id,i.candidate_id)
 WHERE i.workspace_id=$1 AND i.project_id=$2 AND ($3='' OR i.access_client_id=$3)
 AND ($4='' OR i.status=$4) AND ($5='' OR c.kind=$5) AND i.registration_id=a.id) ORDER BY a.created_at DESC,a.id DESC LIMIT $7`, q.scope.WorkspaceID, q.scope.ProjectID, params.Get("accessClient"), params.Get("status"), params.Get("kind"), after, limit+1)
	if err != nil {
		return nil, err
	}
	ids, err := collect(rows, func(row scanner) (string, error) { var id string; err := row.Scan(&id); return id, err })
	if err != nil {
		return nil, err
	}
	out := crObject{}
	reviews := []crObject{}
	for i, id := range ids {
		if i == limit {
			out["nextCursor"] = signature(ids[i-1]) + "." + ids[i-1]
			break
		}
		q.reg = id
		if err := q.load(); err != nil {
			return nil, err
		}
		review, err := q.review(false)
		if err != nil {
			return nil, err
		}
		reviews = append(reviews, review)
	}
	out["registrations"] = reviews
	return out, nil
}

func reviewItemView(item regItem) crObject {
	x := crObject{"itemId": item.id, "kind": item.kind, "name": item.name, "revision": item.revision, "status": item.status, "actionRequired": "admin"}
	switch item.status {
	case "enabled", "retired":
		x["actionRequired"] = "none"
	case "changes_requested", "rejected", "revoked":
		x["actionRequired"] = "consumer"
	}
	if item.binding.ID != "" {
		x["bindingId"] = item.binding.ID
		x["bindingRevision"] = item.binding.Revision
	}
	if item.kind == "retirement" {
		x["bindingId"] = item.declaration["bindingId"]
		x["bindingRevision"] = item.declaration["bindingRevision"]
	}
	return x
}
func (q *reviewRequest) detail() (crObject, error) { return q.review(true) }
func (q *reviewRequest) review(detail bool) (crObject, error) {
	readRuntime := q.can("instance.read", q.scope)
	readBody := detail && q.can("resource.export", q.scope)
	var at time.Time
	if err := q.row("SELECT created_at FROM gateway_registrations WHERE "+regScope+" AND id=$4", q.regArgs(q.reg)...).Scan(&at); err != nil {
		return nil, err
	}
	items := []crObject{}
	for _, i := range q.items {
		x := reviewItemView(i)
		if readRuntime && i.kind == "agent" && i.binding.ID != "" {
			runtime, err := q.bindingObservation(i)
			if err != nil {
				return nil, err
			}
			x["runtime"] = runtime
		}
		if detail {
			var body, priorBody, priorDeclaration []byte
			var previous, actor, suggestion string
			err := q.row(`SELECT CASE WHEN $6 THEN b.content END,coalesce(prev.behavior_hash,''),
 CASE WHEN $6 THEN old.content END,prev.declaration,
 coalesce((SELECT actor_id FROM gateway_registration_decisions WHERE `+regScope+` AND registration_id=$4 AND item_id=$7 ORDER BY created_at DESC LIMIT 1),''),
 coalesce((SELECT coalesce(outcome->>'managedResourceId',outcome->>'candidateId') FROM gateway_registration_decisions WHERE `+regScope+` AND registration_id=$4 AND item_id=$7 AND action IN ('derive','approve') ORDER BY created_at DESC LIMIT 1),'')
 FROM gateway_registration_candidates c LEFT JOIN gateway_agent_resource_blobs b ON b.sha256=c.text_sha256
 LEFT JOIN LATERAL (SELECT other.* FROM gateway_registration_candidates other
 WHERE (other.workspace_id,other.project_id,other.access_client_id,other.kind,other.full_name)=(c.workspace_id,c.project_id,c.access_client_id,c.kind,c.full_name)
 AND other.created_at<c.created_at AND other.status='enabled'
 ORDER BY other.created_at DESC,other.id DESC LIMIT 1) prev ON true
 LEFT JOIN gateway_agent_resource_blobs old ON old.sha256=prev.text_sha256
 WHERE c.workspace_id=$1 AND c.project_id=$2 AND c.access_client_id=$3 AND c.id=$5`, q.regArgs(q.reg, i.candidate, readBody, i.id)...).Scan(&body, &previous, &priorBody, &priorDeclaration, &actor, &suggestion)
			if err != nil {
				return nil, err
			}
			if body != nil {
				x["content"] = string(body)
			}
			if suggestion != "" {
				x["suggestion"] = suggestion
			}
			if actor != "" {
				x["assignee"] = actor
			}
			if err := q.bindingDefaults(x); err != nil {
				return nil, err
			}
			if priorBody != nil {
				x["previousContent"] = string(priorBody)
			}
			x["contentHash"] = i.hash
			if i.kind == "agent" {
				requirement := without(i.declaration, "requirementHash")
				if !readBody {
					requirement = without(requirement, "inputSchema", "outputSchema")
				}
				x["requirement"] = requirement
			}
			diff := []string{"added " + i.hash}
			if previous != "" {
				diff = []string{previous + " → " + i.hash}
				prior, err := regObject(priorDeclaration)
				if err != nil {
					return nil, err
				}
				for _, field := range []string{"version", "required", "preferredAgent", "bindingId", "bindingRevision", "requiredCapabilities", "requiredTools", "requiredSkills", "optionalSkills", "harnesses", "inputSchema", "outputSchema", "parameters"} {
					if reviewJSON(prior[field]) != reviewJSON(i.declaration[field]) {
						diff = append(diff, field)
					}
				}
			}
			if i.labelConflict {
				diff = append(diff, "version_mismatch")
			}
			x["diff"] = diff
			deps := []string{}
			for _, f := range []string{"requiredSkills", "harnesses"} {
				for _, r := range array(i.declaration, f) {
					name, _ := reviewRef(r)
					deps = append(deps, name)
				}
			}
			x["dependencies"] = deps
		}
		items = append(items, x)
	}
	out := crObject{"registrationId": q.reg, "accessClient": q.actor.accessClientID, "submittedAt": at.UTC(), "items": items}
	if detail {
		return out, q.reviewHistory(out, items)
	}
	return out, nil
}

func (q *reviewRequest) selected(s crObject) (regItem, error) {
	for _, i := range q.items {
		if i.id == s["itemId"] {
			if i.revision != reviewNumber(s, "expectedRevision") {
				return i, errReviewConflict
			}
			return i, nil
		}
	}
	return regItem{}, errNotFound
}

func (q *reviewRequest) plans(i regItem, s crObject) ([]reviewPlan, error) {
	plans, err := q.reviewPlans(i, q.items)
	if err != nil {
		return nil, err
	}
	if s["candidateId"] == nil {
		return plans, nil
	}
	for _, p := range plans {
		if p.ID == s["candidateId"] && p.Revision == reviewNumber(s, "candidateRevision") {
			return []reviewPlan{p}, nil
		}
	}
	return nil, errReviewConflict
}
func (q *reviewRequest) preview() (crObject, error) {
	list := []crObject{}
	impact := reviewEffects{Bindings: []reviewPin{}}
	for _, raw := range array(q.input, "items") {
		s := raw.(crObject)
		i, err := q.selected(s)
		if err != nil {
			return nil, err
		}
		plans, err := q.plans(i, s)
		if err != nil {
			return nil, err
		}
		for _, p := range plans {
			list = append(list, crObject{"itemId": i.id, "expectedRevision": i.revision, "candidateId": p.ID, "candidateRevision": p.Revision, "missing": p.Missing, "permissions": p.Tools})
		}
		var ids []string
		switch i.kind {
		case "skill", "harness":
			if len(plans) > 0 {
				ids = append(ids, plans[0].ID)
			}
		case "agent":
			rows, err := q.rows("SELECT id FROM gateway_agent_bindings WHERE "+regScope+" AND requirement_id IN (SELECT requirement_id FROM gateway_requirement_revisions WHERE "+regScope+" AND candidate_id=$4)", q.regArgs(i.candidate)...)
			if err != nil {
				return nil, err
			}
			ids, err = collect(rows, func(s scanner) (string, error) { var id string; err := s.Scan(&id); return id, err })
			if err != nil {
				return nil, err
			}
		case "retirement":
			ids = append(ids, i.name)
		}
		for _, id := range ids {
			v, err := q.reviewImpact(id, reviewNumber(i.declaration, "bindingRevision"), i.kind == "skill" || i.kind == "harness")
			if err != nil {
				return nil, err
			}
			for _, b := range v.Bindings {
				if !slices.Contains(impact.Bindings, b) {
					impact.Bindings = append(impact.Bindings, b)
				}
			}
			impact.Clients = reviewSet(append(impact.Clients, v.Clients...))
			impact.Targets = reviewSet(append(impact.Targets, v.Targets...))
			impact.Tasks = reviewSet(append(impact.Tasks, v.Tasks...))
			impact.Projects = reviewSet(append(impact.Projects, v.Projects...))
		}
	}
	return crObject{"candidates": list, "impact": impact, "policyRevision": q.project.PolicyVersion}, nil
}
