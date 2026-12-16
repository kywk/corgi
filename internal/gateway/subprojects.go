package gateway

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func (g *Gateway) subprojectRoutes() {
	const path = "/v1/projects/{project}/subprojects"
	const admin = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}/subproject"
	g.route("POST "+path+"/status-query", gateConsumer, "", consumerSubprojectStatuses)
	g.route("PATCH "+path+"/{childId}", gateConsumer, "subproject.rename", changeSubproject)
	g.route("POST "+path+"/{childId}/archive", gateConsumer, "subproject.archive", changeSubproject)
	adminChange := func(action string) http.HandlerFunc {
		return routeHandler(func(r *http.Request) (reply, error) {
			out, err := g.execute(r, workbenchProjectWrite, action, changeSubproject)
			if err == errNotFound {
				err = errProjectInaccessible
			}
			return out, err
		})
	}
	g.mux.HandleFunc("PATCH "+admin, adminChange("subproject.rename"))
	g.mux.HandleFunc("POST "+admin+"/archive", adminChange("subproject.archive"))
	g.route("GET "+path, gateConsumer, "", consumerSubprojectList)
	g.route("GET "+path+"/{childId}", gateConsumer, "", consumerSubprojectDetail)
	g.mux.HandleFunc("POST "+path, routeHandler(g.consumerSubprojectPost))
}

// Children have no direct Key grant. If the gate cannot resolve the path,
// distinguish a visible grandchild attempt from an unknown project by
// authenticating against the real parent. This path can only reject.
func (g *Gateway) consumerSubprojectPost(r *http.Request) (reply, error) {
	out, err := g.execute(r, gateConsumer, "subproject.create", consumerSubprojectCreate)
	child := r.PathValue("project")
	if err != errProjectInaccessible || !consumerProjectID.MatchString(child) {
		return out, err
	}
	var parent string
	_, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	err = g.db.QueryRowContext(r.Context(), `SELECT s.parent_project_id
 FROM gateway_keys k JOIN gateway_key_lineages l USING(workspace_id,lineage_id)
 JOIN gateway_subproject_access a ON (a.source_workspace_id,a.access_client_id)=(l.workspace_id,l.access_client_id)
 JOIN gateway_subprojects s ON (s.parent_workspace_id,s.project_id)=(a.source_workspace_id,a.project_id)
 WHERE k.token_hash=$1 AND s.project_id=$2 AND NOT a.denied AND (a.derived OR a.independent)`, tokenHash(token), child).Scan(&parent)
	if err == sql.ErrNoRows {
		return reply{}, errProjectInaccessible
	}
	if err != nil {
		return reply{}, err
	}
	probe := r.Clone(r.Context())
	probe.SetPathValue("project", parent)
	_, err = g.execute(probe, gateConsumer, "subproject.create", func(op *operation) (reply, error) {
		if !op.actor.hasConsumerAction("discover") {
			return reply{}, errProjectInaccessible
		}
		_, err := op.consumerSubprojectByID(child)
		if err != nil {
			return reply{}, err
		}
		op.event.ResourceID = child
		op.event.TargetActorID = op.actor.accessClientID
		return reply{}, errState
	})
	if _, ok := err.(*apiError); ok && err != errState {
		return reply{}, errProjectInaccessible
	}
	return reply{}, err
}

var consumerExternalProjectID = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

type consumerSubprojectInput struct {
	external, name, key, hash string
}

func subprojectBody(r *http.Request, fields int) (crObject, error) {
	var raw json.RawMessage
	if err := decode(r, &raw, false); err != nil {
		return nil, err
	}
	if r.URL.RawQuery != "" || !utf8.Valid(raw) || !pairedSurrogates(raw) {
		return nil, invalid("Invalid request")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	value, err := jsonTree(d, 0)
	m, ok := value.(crObject)
	if err != nil || !ok || len(m) != fields {
		return nil, invalid("Invalid request")
	}
	return m, nil
}

func parseConsumerSubproject(r *http.Request) (consumerSubprojectInput, error) {
	var in consumerSubprojectInput
	m, err := subprojectBody(r, 2)
	if err != nil {
		return in, err
	}
	in.external, in.name = regString(m, "externalProjectId"), regString(m, "name")
	if !consumerExternalProjectID.MatchString(in.external) || !validLabel(in.name, 256) {
		return in, invalid("Invalid external project ID or name")
	}
	key := r.Header.Get("Idempotency-Key")
	if len(r.Header.Values("Idempotency-Key")) != 1 || !utf8.ValidString(key) || strings.TrimSpace(key) == "" || strings.ContainsRune(key, 0) {
		return in, invalid("Invalid Idempotency-Key")
	}
	// Keep the indexed key bounded and avoid recording caller text in audit.
	in.key = hex.EncodeToString(tokenHash(key))
	in.hash = hex.EncodeToString(jsonHash(m))
	return in, nil
}

type consumerSubprojectLimits struct{ count, rate int64 }

func (op *operation) consumerSubprojectPermission(lock bool) (consumerSubprojectLimits, error) {
	var limits consumerSubprojectLimits
	a := op.actor
	if a.keyID == "" || !a.hasConsumerAction("discover") {
		return limits, errForbidden
	}
	suffix := ""
	if lock {
		// gateConsumer already holds shared locks in this transaction. Serialize
		// creates across Keys and parents in a consistent order before rechecking.
		if err := op.row(`SELECT subproject_rate_limit FROM gateway_access_clients
 WHERE workspace_id=$1 AND id=$2 AND enabled AND NOT subproject_local FOR UPDATE`, a.WorkspaceID, a.accessClientID).Scan(&limits.rate); err != nil {
			if err == sql.ErrNoRows {
				return limits, errForbidden
			}
			return limits, err
		}
		suffix = " FOR UPDATE OF p"
	}
	var active, create, child bool
	err := op.row(`SELECT p.subproject_limit,p.status='active',cp.create_subproject,p.is_subproject`+grantedProjects+`
 AND p.id=$3 AND ac.id=$4 AND NOT ac.subproject_local AND 'discover'=ANY(`+effectiveActions+`)`+suffix, a.WorkspaceID, a.keyLineageID, a.ProjectID, a.accessClientID).Scan(&limits.count, &active, &create, &child)
	if err == sql.ErrNoRows {
		return limits, errProjectInaccessible
	}
	if err != nil {
		return limits, err
	}
	if child {
		return limits, errState
	}
	if !active || !create {
		return limits, errForbidden
	}
	return limits, nil
}

func consumerSubprojectCreate(op *operation) (reply, error) {
	op.event.TargetActorID = op.actor.accessClientID
	if _, err := op.consumerSubprojectPermission(false); err != nil {
		return reply{}, err
	}
	in, err := parseConsumerSubproject(op.request)
	if err != nil {
		return reply{}, err
	}
	op.event.RequestID = in.key
	limits, err := op.consumerSubprojectPermission(true)
	if err != nil {
		return reply{}, err
	}

	var id, hash string
	err = op.row(`SELECT project_id,request_hash FROM gateway_subproject_idempotency
 WHERE parent_workspace_id=$1 AND parent_project_id=$2 AND access_client_id=$3 AND idempotency_key=$4`, op.regArgs(in.key)...).Scan(&id, &hash)
	replay := err == nil
	if err == sql.ErrNoRows {
		err = op.row(`SELECT project_id FROM gateway_subprojects
 WHERE parent_workspace_id=$1 AND parent_project_id=$2 AND external_id=$3 FOR SHARE`, op.actor.WorkspaceID, op.actor.ProjectID, in.external).Scan(&id)
	}
	status := http.StatusOK
	if err == sql.ErrNoRows {
		if err = op.checkConsumerSubprojectQuota(limits); err != nil {
			return reply{}, err
		}
		id, err = op.insertConsumerSubproject(in)
		status = http.StatusCreated
	}
	if err != nil {
		return reply{}, err
	}
	item, err := op.consumerSubprojectByID(id)
	if err != nil {
		return reply{}, err
	}
	op.event.ResourceID = id
	if item.Status == "ARCHIVED" {
		return reply{}, errState
	}
	if replay && hash != in.hash {
		return reply{}, errConflict
	}
	if !replay {
		if item.Name != in.name {
			return reply{}, &apiError{409, "external_project_id_conflict", "External project id conflict"}
		}
		_, err = op.exec(`INSERT INTO gateway_subproject_idempotency
 (parent_workspace_id,parent_project_id,access_client_id,idempotency_key,request_hash,project_id,created_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7)`, op.regArgs(in.key, in.hash, id, op.now)...)
		if err != nil {
			return reply{}, err
		}
	}
	if status == http.StatusOK {
		op.event.Action = ""
	} else {
		op.event.Revision = item.Revision
		op.event.PolicyVersion = 1
		op.event.ReasonCode = "pending_configuration"
	}
	return respond(status, item), nil
}

func (op *operation) checkConsumerSubprojectQuota(limits consumerSubprojectLimits) error {
	a := op.actor
	var count int64
	if err := op.row(`SELECT count(*) FROM gateway_subprojects WHERE parent_workspace_id=$1 AND parent_project_id=$2 AND archived_at IS NULL`, a.WorkspaceID, a.ProjectID).Scan(&count); err != nil {
		return err
	}
	if count >= limits.count {
		return &apiError{409, "subproject_limit_exceeded", "Subproject limit exceeded"}
	}
	// The Nth newest event determines the delay even after lowering a limit.
	var at time.Time
	err := op.row(`SELECT created_at FROM gateway_subprojects WHERE parent_workspace_id=$1
 AND creator_access_client_id=$2 AND created_at>$3 ORDER BY created_at DESC OFFSET $4 LIMIT 1`,
		a.WorkspaceID, a.accessClientID, op.now.Add(-time.Minute), limits.rate-1).Scan(&at)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	seconds := math.Ceil(at.Add(time.Minute).Sub(op.now).Seconds())
	return &keyRateLimitError{retryAfter: strconv.Itoa(max(1, int(seconds)))}
}

func (op *operation) insertConsumerSubproject(in consumerSubprojectInput) (string, error) {
	a := op.actor
	p := Project{WorkspaceID: a.WorkspaceID, Name: in.name, PolicyVersion: 1}
	if err := op.validateNewProject(&p); err != nil {
		return "", err
	}
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	if err := op.row(`INSERT INTO gateway_projects(workspace_id,name,background,policy_version,limits,policy,status,created_at)
 VALUES ($1,$2,'',1,$3,$4,'suspended',$5) RETURNING id`, p.WorkspaceID, p.Name, limits, policy, op.now).Scan(&p.ID); err != nil {
		return "", err
	}
	if err := op.recordPolicy(p); err != nil {
		return "", err
	}
	// The projection trigger installs epoch 1 and the creator's derived grant.
	_, err := op.exec(`INSERT INTO gateway_subprojects(workspace_id,parent_workspace_id,parent_project_id,creator_access_client_id,project_id,external_id,created_at)
 VALUES ($1,$1,$2,$3,$4,$5,$6)`, op.regArgs(p.ID, in.external, op.now)...)
	if err != nil {
		return "", err
	}
	if err = op.createSubprojectMapping(p.ID); err != nil {
		return "", err
	}
	_, err = op.advanceAvailability(a.WorkspaceID)
	return p.ID, err
}
