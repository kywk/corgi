package gateway

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/lib/pq"
)

// Every query on a client-owned record starts with the same authenticated tuple.
func (op *operation) regArgs(extra ...any) []any {
	a := op.actor
	return append([]any{a.WorkspaceID, a.ProjectID, a.accessClientID}, extra...)
}

const regScope = "workspace_id=$1 AND project_id=$2 AND access_client_id=$3"
const pendingStates = "('submitted','pending_review','reviewing','testing')"

func regAction(kind string) string {
	switch kind {
	case "skill":
		return "registerSkill"
	case "harness":
		return "registerHarness"
	case "namespace":
		return ""
	}
	return "requestAgent"
}
func regProblem(code string) crObject {
	action := "admin"
	switch code {
	case "rejected", "changes_requested", "invalid_request", "hash_mismatch", "access_client_mismatch", "version_mismatch", "binding_conflict":
		action = "consumer"
	}
	return crObject{"reasons": []string{code}, "code": code, "message": strings.ReplaceAll(code, "_", " "), "actionRequired": action, "retryable": false, "traceId": rand.Text()}
}
func regObject(b []byte) (crObject, error) {
	var m crObject
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	err := d.Decode(&m)
	return m, err
}

type regCandidate struct {
	kind, name, hash string
	decl             crObject
}
type registrationPlan struct {
	candidates        []regCandidate
	missing, problems []crObject
}

func (op *operation) namespaceRights(ns string) (exists, submit, reference bool, err error) {
	err = op.row(`SELECT true,coalesce(g.can_submit,false),coalesce(g.can_reference,false)
 FROM gateway_registration_namespaces n LEFT JOIN gateway_namespace_grants g
 ON (g.workspace_id,g.project_id,g.namespace,g.access_client_id)=(n.workspace_id,n.project_id,n.name,$3)
 WHERE n.workspace_id=$1 AND n.project_id=$2 AND n.name=$4`, op.regArgs(ns)...).Scan(&exists, &submit, &reference)
	if err == sql.ErrNoRows {
		err = nil
	}
	return
}

// Only an authorized submitter can probe their own candidates. Other
// clients' declarations are reachable solely via granted published revisions.
func (op *operation) hydrateResource(r crObject, own, reference bool) error {
	var declaration, body []byte
	err := op.row(`SELECT c.declaration,b.content FROM gateway_registration_candidates c
 JOIN gateway_agent_resource_blobs b ON b.sha256=c.text_sha256
 WHERE c.workspace_id=$1 AND c.project_id=$2 AND c.kind=$4 AND c.full_name=$5 AND c.behavior_hash=$6
 AND (($7 AND c.access_client_id=$3) OR ($8 AND EXISTS(
 SELECT FROM gateway_registration_resource_revisions v
 WHERE (v.workspace_id,v.project_id,v.source_client_id,v.candidate_id)=(c.workspace_id,c.project_id,c.access_client_id,c.id)
 AND v.status='enabled'))) ORDER BY c.access_client_id=$3 DESC LIMIT 1`,
		op.regArgs(r["kind"], r["name"], r["contentHash"], own, reference)...).Scan(&declaration, &body)
	if err != nil {
		return err
	}
	m, err := regObject(declaration)
	if err != nil {
		return err
	}
	delete(m, "version")
	maps.Copy(r, m)
	r["content"] = string(body)
	return nil
}
func (op *operation) planRegistration(m crObject, submit bool) (registrationPlan, error) {
	plan := registrationPlan{missing: []crObject{}}
	if err := checkRegistration(m); err != nil {
		return plan, err
	}
	denied := func(i int, code string) {
		p := regProblem(code)
		p["index"] = i
		plan.problems = append(plan.problems, p)
	}
	a := op.actor
	for i, raw := range array(m, "agents") {
		d := raw.(crObject)
		if !a.hasConsumerAction("requestAgent") {
			if submit {
				denied(i, "permission_denied")
			}
			continue
		}
		plan.candidates = append(plan.candidates, regCandidate{"agent", regString(d, "name"), regString(d, "requirementHash"), d})
	}
	addedNS := false
	var exists, write, ref bool
	for i, raw := range array(m, "resources") {
		var err error
		r := raw.(crObject)
		kind, name := regString(r, "kind"), regString(r, "name")
		ns := namespaceOf(name)
		if i == 0 {
			exists, write, ref, err = op.namespaceRights(ns)
		}
		if err != nil {
			return plan, err
		}
		allowed := a.hasConsumerAction(regAction(kind)) && (!exists || write)
		if !allowed {
			// Reference-only clients may use an approved declaration but cannot
			// create a candidate, upload a body, or probe unpublished hashes.
			if ref && r["content"] == nil && a.hasConsumerAction("requestAgent") {
				err = op.hydrateResource(r, false, true)
				if err == nil {
					continue
				}
				if err != sql.ErrNoRows {
					return plan, err
				}
			}

			denied(i, "permission_denied")
			continue
		}
		if r["content"] == nil {
			err = op.hydrateResource(r, true, ref)
			if err == sql.ErrNoRows {
				plan.missing = append(plan.missing, regIndex(r))
				if submit {
					denied(i, "dependency_unavailable")
				}
				continue
			}
			if err != nil {
				return plan, err
			}
		}
		if !exists && !addedNS {
			n := crObject{"namespace": ns}
			plan.candidates = append(plan.candidates, regCandidate{"namespace", ns, regDigest(n), n})
			addedNS = true
		}
		plan.candidates = append(plan.candidates, regCandidate{kind, name, regString(r, "contentHash"), r})
	}
	return plan, checkRegistration(m)
}

func (op *operation) registrationID(m crObject) (string, error) {
	var id string
	err := op.row("SELECT id FROM gateway_registrations WHERE "+regScope+" AND (manifest_hash=$4 OR operation_id=$5)", op.regArgs(m["manifestHash"], m["operationId"])...).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return id, err
}
func (op *operation) registrationWindow() error {
	var count, wait int
	err := op.row(`WITH t AS MATERIALIZED (SELECT clock_timestamp() AS ts)
 SELECT count(*),coalesce(ceil(extract(epoch FROM min(created_at)+interval '60 seconds'-min(ts))),1)::int
 FROM gateway_registrations,t WHERE `+regScope+` AND created_at>ts-interval '60 seconds' AND created_at<=ts`, op.regArgs()...).Scan(&count, &wait)
	limit := op.gateway.registrationsPerMinute
	if limit == 0 {
		limit = 60
	}
	if err == nil && count >= limit {
		return &keyRateLimitError{strconv.Itoa(max(wait, 1))}
	}
	return err
}
func (op *operation) saveRegistration(m crObject, plan registrationPlan) (reply, error) {
	a := op.actor
	if _, err := op.exec("SELECT 1 FROM gateway_access_client_projects WHERE "+regScope+" FOR UPDATE", op.regArgs()...); err != nil {
		return reply{}, err
	}
	id, err := op.registrationID(m)
	if err != nil {
		return reply{}, err
	}
	if id != "" {
		if m["operationId"] != nil {
			var digest string
			err = op.row(`SELECT c.behavior_hash FROM gateway_registration_items i JOIN gateway_registration_candidates c
 ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=(i.workspace_id,i.project_id,i.access_client_id,i.candidate_id)
 WHERE i.workspace_id=$1 AND i.project_id=$2 AND i.access_client_id=$3 AND i.registration_id=$4`, op.regArgs(id)...).Scan(&digest)
			if err != nil {
				return reply{}, err
			}
			if digest != regDigest(m) {
				return reply{}, errConflict
			}
		}
		return op.registrationResult(id, 200, plan.problems)
	}
	if len(plan.candidates) == 0 && len(plan.missing) > 0 {
		return reply{}, invalid("Missing resource content")
	}
	if len(plan.candidates) == 0 {
		return reply{}, errRegistrationDenied
	}
	if err = op.registrationWindow(); err != nil {
		return reply{}, err
	}
	if m["manifestHash"] != nil {
		if err := op.saveManifestIndex(m); err != nil {
			return reply{}, err
		}
	}
	names := make([]string, 0, len(plan.candidates))
	for _, c := range plan.candidates {
		names = append(names, c.kind+":"+c.name)
	}
	id = "reg_" + rand.Text()
	_, err = op.exec(`INSERT INTO gateway_registrations(workspace_id,project_id,access_client_id,id,manifest_hash,operation_id,consumer_id,lineage_id,key_id,previous_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,(SELECT i.registration_id FROM gateway_registration_items i JOIN gateway_registration_candidates c ON
 (c.workspace_id,c.project_id,c.access_client_id,c.id)=(i.workspace_id,i.project_id,i.access_client_id,i.candidate_id)
 WHERE i.workspace_id=$1 AND i.project_id=$2 AND i.access_client_id=$3 AND i.status='changes_requested'
 AND (c.kind||':'||c.full_name)=ANY($10::text[]) ORDER BY i.created_at DESC LIMIT 1))`, op.regArgs(id, m["manifestHash"], m["operationId"], a.consumerID, a.keyLineageID, a.keyID, pq.Array(names))...)
	if err != nil {
		return reply{}, err
	}
	// Deterministic order for shared resource locks across clients.
	slices.SortFunc(plan.candidates, func(a, b regCandidate) int { return strings.Compare(a.kind+":"+a.name, b.kind+":"+b.name) })
	for _, c := range plan.candidates {
		if err = op.saveRegistrationItem(id, c); err != nil {
			return reply{}, err
		}
	}
	var count int
	err = op.row("SELECT count(*) FROM gateway_registration_candidates WHERE "+regScope+" AND status IN "+pendingStates, op.regArgs()...).Scan(&count)
	if err != nil {
		return reply{}, err
	}
	if count > 500 {
		return reply{}, errRegistrationQuota
	}
	return op.registrationResult(id, 201, plan.problems)
}

var errRegistrationQuota = &apiError{429, "quota_exceeded", "Pending registration quota exceeded"}

func (op *operation) saveRegistrationItem(reg string, c regCandidate) error {
	resource := c.kind == "skill" || c.kind == "harness"
	if resource {
		if _, err := op.exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", op.actor.WorkspaceID+":"+op.actor.ProjectID+":"+c.kind+":"+c.name); err != nil {
			return err
		}
	}
	var id, state string
	err := op.row("SELECT id,status FROM gateway_registration_candidates WHERE "+regScope+" AND kind=$4 AND full_name=$5 AND behavior_hash=$6 FOR UPDATE", op.regArgs(c.kind, c.name, c.hash)...).Scan(&id, &state)
	if err == sql.ErrNoRows {
		var sha any
		if resource {
			var count int
			err = op.row(`SELECT count(DISTINCT behavior_hash) FROM gateway_registration_candidates
 WHERE workspace_id=$1 AND project_id=$2 AND kind=$3 AND full_name=$4 AND behavior_hash<>$5 AND status IN `+pendingStates,
				op.actor.WorkspaceID, op.actor.ProjectID, c.kind, c.name, c.hash).Scan(&count)
			if err != nil {
				return err
			}
			if count >= 5 {
				return errRegistrationQuota
			}
			body := regString(c.decl, "content")
			sha = textSHA256(body)
			_, err = op.exec("INSERT INTO gateway_agent_resource_blobs(sha256,size_bytes,content) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", sha, len(body), []byte(body))
			if err != nil {
				return err
			}
		}
		b, err := json.Marshal(without(c.decl, "content"))
		if err != nil {
			return err
		}
		id = "candidate_" + rand.Text()
		state = "pending_review"
		_, err = op.exec(`INSERT INTO gateway_registration_candidates(workspace_id,project_id,access_client_id,id,kind,full_name,behavior_hash,declaration,text_sha256)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, op.regArgs(id, c.kind, c.name, c.hash, string(b), sha)...)
		if err != nil {
			return err
		}
		if c.kind == "agent" {
			_, err = op.exec(`INSERT INTO gateway_agent_requirements(workspace_id,project_id,access_client_id,id,name)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, op.regArgs("req_"+rand.Text(), c.name)...)
			if err != nil {
				return err
			}
			_, err = op.exec(`INSERT INTO gateway_requirement_revisions(workspace_id,project_id,access_client_id,requirement_id,revision,candidate_id,requirement_hash)
 SELECT $1,$2,$3,r.id,coalesce(max(v.revision),0)+1,$5,$6 FROM gateway_agent_requirements r
 LEFT JOIN gateway_requirement_revisions v ON (v.workspace_id,v.project_id,v.access_client_id,v.requirement_id)=(r.workspace_id,r.project_id,r.access_client_id,r.id)
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND r.access_client_id=$3 AND r.name=$4 GROUP BY r.id`, op.regArgs(c.name, id, c.hash)...)
			if err != nil {
				return err
			}
		}
	} else if err != nil {
		return err
	}
	// The requirement hash excludes local resource bodies. The same
	// requirement with changed pinned content needs a fresh binding review.
	if c.kind == "agent" && slices.Contains([]string{"approved", "enabled", "disabled", "retired", "revoked"}, state) {
		var changed bool
		err = op.row(`SELECT EXISTS(SELECT FROM gateway_registrations a JOIN gateway_client_manifests m USING(workspace_id,project_id,access_client_id,manifest_hash)
 CROSS JOIN LATERAL jsonb_array_elements(m.manifest_index->'resources') e
 JOIN gateway_registration_resources r ON (r.workspace_id,r.project_id,r.kind,r.namespace||'.'||r.name)=(a.workspace_id,a.project_id,e->>'kind',e->>'name')
 JOIN gateway_binding_resources br ON (br.workspace_id,br.project_id,br.access_client_id,br.resource_id)=(a.workspace_id,a.project_id,a.access_client_id,r.id)
 JOIN gateway_registration_resource_revisions rv ON (rv.workspace_id,rv.project_id,rv.resource_id,rv.revision)=(br.workspace_id,br.project_id,br.resource_id,br.resource_revision)
 JOIN gateway_binding_revisions b ON (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision)=(br.workspace_id,br.project_id,br.access_client_id,br.binding_id,br.binding_revision)
 JOIN gateway_requirement_revisions v ON (v.workspace_id,v.project_id,v.access_client_id,v.requirement_id,v.revision)=(b.workspace_id,b.project_id,b.access_client_id,b.requirement_id,b.requirement_revision)
 WHERE a.workspace_id=$1 AND a.project_id=$2 AND a.access_client_id=$3 AND a.id=$4 AND v.candidate_id=$5 AND rv.content_hash<>e->>'contentHash')`, op.regArgs(reg, id)...).Scan(&changed)
		if err != nil {
			return err
		}
		if changed {
			state = "pending_review"
		}
	}
	_, err = op.exec(`INSERT INTO gateway_registration_items(workspace_id,project_id,access_client_id,registration_id,id,candidate_id,status)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, op.regArgs(reg, "item_"+rand.Text(), id, state)...)
	return err
}

// Both registration and authorized export establish immutable invocation
// indexes. Keep resource bodies out of the index even on repeated exports.
func (op *operation) saveManifestIndex(m crObject) error {
	index := maps.Clone(m)
	resources := []any{}
	for _, v := range array(m, "resources") {
		r := v.(crObject)
		idx := regIndex(r)
		if r["version"] != nil {
			idx["version"] = r["version"]
		}
		resources = append(resources, idx)
	}
	index["resources"] = resources
	b, err := json.Marshal(index)
	if err != nil {
		return err
	}
	if _, err = op.exec(`INSERT INTO gateway_client_manifests(workspace_id,project_id,access_client_id,manifest_hash,manifest_index)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, op.regArgs(m["manifestHash"], string(b))...); err != nil {
		return err
	}
	return nil
}
