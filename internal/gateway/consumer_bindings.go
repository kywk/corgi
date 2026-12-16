package gateway

import (
	"database/sql"
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/lib/pq"
)

type consumerBinding struct {
	id, name, hash, status, alias string
	revision                      int64
	contract                      crObject
	published                     bool
	resources                     crObject
}

func (b consumerBinding) public() crObject {
	out := crObject{"bindingId": b.id, "bindingRevision": b.revision, "name": b.name, "capabilities": []any{}}
	for _, field := range []string{"capabilities", "inputSchema", "outputSchema", "skills", "harnesses"} {
		if x, ok := b.contract[field]; ok {
			out[field] = x
		}
	}
	return out
}

// Resolve the pinned publication, never the latest revision of its alias.
// This projection makes no claim about runtime health or available capacity.
func (op *operation) scopedBindings(after string, revision int64, limit int) ([]consumerBinding, error) {
	rows, err := op.rows(`SELECT b.binding_id,b.revision,r.name,v.requirement_hash,b.status,p.alias,b.contract_snapshot,
 coalesce((SELECT jsonb_object_agg(rr.kind||':'||rr.namespace||'.'||rr.name,rv.content_hash)
 FROM gateway_binding_resources pins
 JOIN gateway_registration_resources rr ON (rr.workspace_id,rr.project_id,rr.id)=
 (pins.workspace_id,pins.project_id,pins.project_resource_id)
 JOIN gateway_registration_resource_revisions rv ON
 (rv.workspace_id,rv.project_id,rv.resource_id,rv.revision)=
 (pins.workspace_id,pins.project_id,pins.project_resource_id,pins.resource_revision)
 WHERE (pins.workspace_id,pins.project_id,pins.access_client_id,pins.binding_id,pins.binding_revision)=
 (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision)),'{}'),
 p.enabled AND coalesce(sw.enabled,true) AND NOT EXISTS (
 SELECT FROM gateway_binding_resources br
 LEFT JOIN gateway_registration_resource_revisions rr ON
 (rr.workspace_id,rr.project_id,rr.resource_id,rr.revision)=(br.workspace_id,br.project_id,br.project_resource_id,br.resource_revision)
 LEFT JOIN gateway_platform_resource_grants pg ON
 (pg.workspace_id,pg.project_id,pg.access_client_id,pg.resource_id,pg.resource_revision)=
 (br.workspace_id,br.project_id,br.access_client_id,br.platform_resource_id,br.resource_revision)
 WHERE (br.workspace_id,br.project_id,br.access_client_id,br.binding_id,br.binding_revision)=
 (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision)
 AND CASE WHEN br.source='platform' THEN pg.revoked_at IS NOT NULL ELSE rr.status IS DISTINCT FROM 'enabled' END)
 FROM gateway_binding_revisions b
 JOIN gateway_requirement_revisions v ON (v.workspace_id,v.project_id,v.access_client_id,v.requirement_id,v.revision)=
 (b.workspace_id,b.project_id,b.access_client_id,b.requirement_id,b.requirement_revision)
 JOIN gateway_agent_requirements r ON (r.workspace_id,r.project_id,r.access_client_id,r.id)=
 (b.workspace_id,b.project_id,b.access_client_id,b.requirement_id)
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(b.workspace_id,b.project_id,b.publication_id)
 JOIN gateway_publication_revisions pr ON (pr.workspace_id,pr.project_id,pr.publication_id,pr.revision)=
 (b.workspace_id,b.project_id,b.publication_id,b.publication_revision)
 LEFT JOIN gateway_target_availability sw ON (sw.workspace_id,sw.project_id,sw.target_kind,sw.target_id)=
 (b.workspace_id,b.project_id,CASE WHEN pr.agent_id IS NULL THEN 'group' ELSE 'agent' END,coalesce(pr.agent_id,pr.group_id))
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND b.access_client_id=$3 AND ('*'=ANY($4::text[]) OR p.alias=ANY($4::text[]))
 AND b.status IN ('approved','enabled','disabled') AND (b.binding_id,b.revision)>($5,$6)
 ORDER BY b.binding_id,b.revision LIMIT NULLIF($7,0)`, op.regArgs(pq.Array(op.actor.consumerTargets), after, revision, limit)...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (consumerBinding, error) {
		var b consumerBinding
		var raw, pins []byte
		if err := row.Scan(&b.id, &b.revision, &b.name, &b.hash, &b.status, &b.alias, &raw, &pins, &b.published); err != nil {
			return b, err
		}
		b.resources, err = regObject(pins)
		if err != nil {
			return b, err
		}
		b.contract, err = regObject(raw)
		return b, err
	})
}

func consumerBindings(op *operation) (reply, error) {
	if err := op.registrationScope(nil); err != nil {
		return reply{}, err
	}
	a := op.actor
	if !a.hasConsumerAction("discover") {
		return reply{}, errRegistrationDenied
	}
	q, err := url.ParseQuery(op.request.URL.RawQuery)
	if err != nil {
		return reply{}, invalid("Invalid query")
	}
	limit := 50
	for k, v := range q {
		if len(v) != 1 || v[0] == "" || k != "cursor" && k != "limit" {
			return reply{}, invalid("Invalid query")
		}
		if k == "limit" {
			limit, err = strconv.Atoi(v[0])
			if err != nil || limit < 1 || limit > 200 {
				return reply{}, invalid("Invalid limit")
			}
		}
	}
	scope := base64.RawURLEncoding.EncodeToString(jsonHash(op.regArgs(a.keyID, a.consumerActions, a.consumerTargets, limit)))
	var after string
	var revision int64
	if c := q.Get("cursor"); c != "" {
		data, err := base64.RawURLEncoding.DecodeString(c)
		if err != nil || op.gateway.cipher == nil {
			return reply{}, invalid("Invalid cursor")
		}
		token, err := op.gateway.openCredential("consumer-bindings", scope, data)
		if err != nil {
			return reply{}, invalid("Invalid cursor")
		}
		if _, err = fmt.Sscan(token, &after, &revision); err != nil {
			return reply{}, invalid("Invalid cursor")
		}
	}
	bindings, err := op.scopedBindings(after, revision, limit+1)
	if err != nil {
		return reply{}, err
	}
	schemas, err := registrationSchemas()
	if err != nil {
		return reply{}, err
	}
	list := []crObject{}
	for _, b := range bindings[:min(len(bindings), limit)] {
		pub := b.public()
		pub["bindingRevision"] = int(b.revision)
		if schemas["Binding"].Validate(pub) != nil {
			return reply{}, errInternal
		}
		list = append(list, pub)
	}
	result := crObject{"bindings": list}
	if len(bindings) > limit {
		if op.gateway.cipher == nil {
			return reply{}, errInternal
		}
		b := bindings[limit-1]
		data, err := op.gateway.sealCredential("consumer-bindings", scope, fmt.Sprint(b.id, " ", b.revision))
		if err != nil {
			return reply{}, err
		}
		result["nextCursor"] = base64.RawURLEncoding.EncodeToString(data)
	}
	return respond(200, result), nil
}

func consumerRetire(op *operation) (reply, error) {
	m, err := registrationInput(op.request, "Retirement")
	if err != nil {
		return reply{}, err
	}
	if err = op.registrationScope(m); err != nil {
		return reply{}, err
	}
	if !op.actor.hasConsumerAction("requestAgent") {
		return reply{}, errRegistrationDenied
	}
	id, err := op.registrationID(m)
	if err != nil {
		return reply{}, err
	}
	if id != "" {
		return op.saveRegistration(m, registrationPlan{})
	}
	var known, exact bool
	err = op.row(`SELECT count(*)>0,count(*) FILTER(WHERE revision=$5 AND status IN ('approved','enabled','disabled'))>0
 FROM gateway_binding_revisions WHERE `+regScope+" AND binding_id=$4", op.regArgs(m["bindingId"], m["bindingRevision"])...).Scan(&known, &exact)
	if err == sql.ErrNoRows || err == nil && !known {
		return reply{}, errNotFound
	}
	if err != nil {
		return reply{}, err
	}
	if !exact {
		return reply{}, &apiError{409, "revision_conflict", "Binding revision unavailable"}
	}
	c := regCandidate{"retirement", regString(m, "bindingId"), regDigest(m), m}
	return op.saveRegistration(m, registrationPlan{candidates: []regCandidate{c}})
}

// An identical Agent digest can appear in different manifests with new
// resource bodies. Do not reuse an old binding for a changed dependency.
func (b consumerBinding) matchesResources(d crObject, resources map[string]crObject) bool {
	for key, entry := range resources {
		if hash, ok := b.resources[key]; ok && hash != entry["contentHash"] {
			return false
		}
	}
	for _, field := range []string{"requiredSkills", "harnesses"} {
		prefix := "skill:"
		if field == "harnesses" {
			prefix = "harness:"
		}
		for _, raw := range array(d, field) {
			name, _ := raw.(string)
			if ref, ok := raw.(crObject); ok {
				name = regString(ref, "name")
			}
			if r := resources[prefix+name]; r != nil && r["contentHash"] != b.resources[prefix+name] {
				return false
			}
		}
	}
	return true
}

func (op *operation) handshakeAgents(m crObject, active bool) ([]crObject, error) {
	a := op.actor
	discover := m["source"] != "manifest"
	var bindings []consumerBinding
	if a.hasConsumerAction("invoke") || a.hasConsumerAction("discover") {
		var err error
		bindings, err = op.scopedBindings("", 0, 0)
		if err != nil {
			return nil, err
		}
	}
	states := map[string]string{}
	if m["manifestHash"] != nil {
		id, err := op.registrationID(m)
		if err != nil {
			return nil, err
		}
		if id != "" {
			items, err := op.registrationItems(id)
			if err != nil {
				return nil, err
			}
			for _, item := range items {
				if item.kind == "agent" {
					states[regString(item.declaration, "requirementHash")] = item.status
				}
			}
		}
	}
	resources := map[string]crObject{}
	for _, v := range array(m, "resources") {
		r := v.(crObject)
		resources[regString(r, "kind")+":"+regString(r, "name")] = r
	}
	byName := map[string][]consumerBinding{}
	for _, b := range bindings {
		byName[b.name] = append(byName[b.name], b)
	}
	out := []crObject{}
	seen := map[string]bool{}
	for _, v := range array(m, "agents") {
		d := v.(crObject)
		name, hash := regString(d, "name"), regString(d, "requirementHash")
		seen[name] = true
		state := states[hash]
		var matches []consumerBinding
		for _, b := range byName[name] {
			if !b.matchesResources(d, resources) {
				continue
			}
			if d["bindingId"] != nil {
				if b.id == d["bindingId"] && fmt.Sprint(b.revision) == fmt.Sprint(d["bindingRevision"]) &&
					(b.hash == hash || b.hash == regDigest(without(d, "bindingId", "bindingRevision", "requirementHash")) || b.matchesExport(d)) {
					matches = append(matches, b)
				}
			} else if state != "" && state != "rejected" && state != "revoked" && b.hash == hash {
				matches = append(matches, b)
			}
		}
		if !a.hasConsumerAction("requestAgent") {
			state = ""
		}
		conflict := discover && len(byName[name]) > len(matches)
		out = append(out, op.initialAgentStatus(name, state, matches, conflict, active))
	}
	if discover {
		for _, b := range bindings {
			if !seen[b.name] {
				seen[b.name] = true
				out = append(out, op.initialAgentStatus(b.name, "", byName[b.name], false, active))
			}
		}
	}
	for _, x := range out {
		if err := op.projectRuntimeStatus(x); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Exported declarations can carry the approved contract instead of the
// original demand. Verify it without using the requested ID as authority.
func (b consumerBinding) matchesExport(d crObject) bool {
	if d["preferredAgent"] != nil || d["optionalSkills"] != nil {
		return false
	}
	if d["inputSchema"] == nil && d["outputSchema"] == nil && d["requiredCapabilities"] == nil {
		return false
	}
	for field, key := range map[string]string{"inputSchema": "inputSchema", "outputSchema": "outputSchema", "requiredCapabilities": "capabilities", "requiredSkills": "skills", "harnesses": "harnesses", "requiredTools": "requiredTools"} {
		got, err := crCanonical(d[field], field, false)
		expected, e := crCanonical(b.contract[key], field, false)
		if (err == nil) != (e == nil) || got != expected {
			return false
		}
	}
	return true
}

func (op *operation) initialAgentStatus(name, state string, matches []consumerBinding, conflict, active bool) crObject {
	now := op.now.UTC()
	x := crObject{"name": name, "enabled": false, "online": "unknown", "available": false, "ready": false, "observedAt": now, "onlineValidUntil": now.Add(30 * time.Second), "statusValidUntil": now.Add(90 * time.Second)}
	code := "unassigned"
	if state != "" {
		x["registration"] = state
		switch state {
		case "submitted", "pending_review", "reviewing", "testing":
			code = "pending_review"
			x["pendingApproval"] = true
		case "changes_requested", "rejected":
			code = state
		case "revoked":
			code = "resource_revoked"
		}
	}
	switch {
	case conflict || len(matches) > 1:
		code = "binding_conflict"
	case len(matches) == 1:
		b := matches[0]
		x["bindingId"] = b.id
		x["bindingRevision"] = b.revision
		delete(x, "pendingApproval")
		x["enabled"] = b.status == "enabled"
		x["capabilities"] = append([]any{}, array(b.contract, "capabilities")...)
		switch {
		case b.status != "enabled":
			code = "binding_disabled"
		case !b.published:
			code = "dependency_unavailable"
		case !op.actor.allows("invoke", b.alias):
			code = "permission_denied"
		default:
			code = "runtime_unavailable"
		}
	}
	if !active {
		code = "project_suspended"
	}
	x["reason"] = code
	x["error"] = regProblem(code)
	return x
}
