package gateway

import (
	"fmt"
	"slices"
	"strings"

	"github.com/lib/pq"
)

type regItem struct {
	resourceKey
	id, status, candidate, hash string
	revision                    int64
	declaration                 crObject
	labelConflict               bool
	binding                     reviewPin
}

func (op *operation) registrationItems(id string) ([]regItem, error) {
	rows, err := op.rows(`SELECT i.id,c.id,c.behavior_hash,c.kind,c.full_name,i.revision,
 CASE WHEN c.kind='agent' THEN i.status WHEN c.status IN ('revoked','retired','rejected') OR i.status='pending_review' THEN c.status ELSE i.status END,c.declaration,
 c.declaration ? 'version' AND EXISTS(SELECT FROM gateway_registration_candidates other
 WHERE other.workspace_id=$1 AND other.project_id=$2 AND other.access_client_id=$3
 AND other.kind=c.kind AND other.full_name=c.full_name AND other.behavior_hash<>c.behavior_hash
 AND other.declaration->>'version'=c.declaration->>'version'),
 coalesce(approval.outcome->>'bindingId',''),coalesce((approval.outcome->>'bindingRevision')::bigint,0)
 FROM gateway_registration_items i JOIN gateway_registration_candidates c
 ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=(i.workspace_id,i.project_id,i.access_client_id,i.candidate_id)
 LEFT JOIN LATERAL (SELECT d.outcome FROM gateway_registration_decisions d
 WHERE (d.workspace_id,d.project_id,d.access_client_id,d.registration_id,d.item_id)=(i.workspace_id,i.project_id,i.access_client_id,i.registration_id,i.id)
 AND d.action='approve' AND d.outcome ? 'bindingId' ORDER BY d.created_at DESC LIMIT 1) approval ON true
 WHERE i.workspace_id=$1 AND i.project_id=$2 AND i.access_client_id=$3 AND i.registration_id=$4 ORDER BY i.created_at,i.id`, op.regArgs(id)...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (regItem, error) {
		var item regItem
		var b []byte
		if err := row.Scan(&item.id, &item.candidate, &item.hash, &item.kind, &item.name, &item.revision, &item.status, &b, &item.labelConflict, &item.binding.ID, &item.binding.Revision); err != nil {
			return item, err
		}
		item.declaration, err = regObject(b)
		return item, err
	})
}

func regVersionMatch(condition, label string) bool {
	if condition == "" || condition == label {
		return true
	}
	if !strings.HasPrefix(condition, "^") {
		return false
	}
	start := strings.Split(condition[1:], ".")
	value := strings.Split(label, ".")
	if len(start) != 3 || len(value) != 3 {
		return false
	}
	for i, s := range start {
		if s != value[i] {
			return false
		}
		if s != "0" {
			return slices.CompareFunc(value[i+1:], start[i+1:], func(a, b string) int {
				if len(a) != len(b) {
					return len(a) - len(b)
				}
				return strings.Compare(a, b)
			}) >= 0
		}
	}
	return true
}

type dependencyRevision struct {
	revision      int64
	status, label string
}
type regDependencies map[resourceKey][]dependencyRevision

// Fetch only referenced names under explicit grants in one round trip, even
// when hundreds of requirements reference the same resources.
func (op *operation) registrationDependencies(visible map[resourceKey]regItem) (regDependencies, error) {
	names := map[string]bool{}
	for _, item := range visible {
		for _, field := range []string{"requiredSkills", "harnesses"} {
			for _, raw := range array(item.declaration, field) {
				name, _ := raw.(string)
				if ref, ok := raw.(crObject); ok {
					name = regString(ref, "name")
				}
				names[name] = true
			}
		}
	}
	out := regDependencies{}
	if len(names) == 0 {
		return out, nil
	}
	keys := make([]string, 0, len(names))
	for k := range names {
		keys = append(keys, k)
	}
	rows, err := op.rows(`SELECT r.kind,r.namespace||'.'||r.name,v.revision,coalesce(l.label,''),v.status
 FROM gateway_registration_resources r JOIN gateway_namespace_grants g USING(workspace_id,project_id,namespace)
 JOIN gateway_registration_resource_revisions v ON (v.workspace_id,v.project_id,v.resource_id)=(r.workspace_id,r.project_id,r.id)
 LEFT JOIN gateway_registration_resource_labels l ON (l.workspace_id,l.project_id,l.resource_id,l.resource_revision)=(v.workspace_id,v.project_id,v.resource_id,v.revision)
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND g.access_client_id=$3 AND g.can_reference
 AND (r.namespace||'.'||r.name)=ANY($4::text[])`, op.regArgs(pq.Array(keys))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k resourceKey
		var v dependencyRevision
		if err := rows.Scan(&k.kind, &k.name, &v.revision, &v.label, &v.status); err != nil {
			return nil, err
		}
		out[k] = append(out[k], v)
	}
	return out, rows.Err()
}
func (d regDependencies) resolve(k resourceKey, ref crObject) string {
	matches := map[int64]string{}
	for _, v := range d[k] {
		if ref["revision"] != nil && fmt.Sprint(ref["revision"]) != fmt.Sprint(v.revision) || !regVersionMatch(regString(ref, "version"), v.label) {
			continue
		}
		matches[v.revision] = v.status
	}
	if len(matches) > 1 {
		return "version_mismatch"
	}
	for _, s := range matches {
		if s == "enabled" {
			return ""
		}
		if s == "revoked" {
			return "resource_revoked"
		}
	}
	return "dependency_unavailable"
}

func (op *operation) registrationResult(id string, status int, problems []crObject) (reply, error) {
	items, err := op.registrationItems(id)
	if err != nil {
		return reply{}, err
	}
	visible := map[resourceKey]regItem{}
	rights := map[string]bool{}
	for _, item := range items {
		if !op.actor.hasConsumerAction(regAction(item.kind)) {
			continue
		}
		if item.kind == "skill" || item.kind == "harness" {
			ns := namespaceOf(item.name)
			allowed, checked := rights[ns]
			if !checked {
				exists, write, _, err := op.namespaceRights(ns)
				if err != nil {
					return reply{}, err
				}
				allowed = !exists || write
				rights[ns] = allowed
			}
			if !allowed {
				continue
			}
			visible[resourceKey{"namespace", ns}] = regItem{}
		}
		visible[item.resourceKey] = item
	}
	external, err := op.registrationDependencies(visible)
	if err != nil {
		return reply{}, err
	}
	out := []crObject{}
	for _, item := range items {
		if _, ok := visible[item.resourceKey]; !ok {
			continue
		}
		x := crObject{"itemId": item.id, "kind": item.kind, "name": item.name, "revision": item.revision, "status": item.status, "actionRequired": "admin"}
		if item.kind == "retirement" {
			x["bindingId"] = item.declaration["bindingId"]
			x["bindingRevision"] = item.declaration["bindingRevision"]
		}
		if item.labelConflict {
			x["suggestion"] = "Version label reused. Select an explicit revision."
		}
		var deps []string
		reason := ""
		for _, field := range []string{"requiredSkills", "harnesses"} {
			kind := "skill"
			if field == "harnesses" {
				kind = "harness"
			}
			for _, v := range array(item.declaration, field) {
				name, _ := v.(string)
				ref, _ := v.(crObject)
				if ref != nil {
					name = regString(ref, "name")
				}
				key := resourceKey{kind, name}
				if dep, ok := visible[key]; ok && ref["revision"] == nil {
					deps = append(deps, dep.id)
					if dep.labelConflict && ref["version"] != nil || !regVersionMatch(regString(ref, "version"), regString(dep.declaration, "version")) {
						reason = "version_mismatch"
					} else if dep.status == "revoked" {
						reason = "resource_revoked"
					} else if dep.status != "enabled" && dep.status != "approved" {
						reason = "dependency_unavailable"
					}
				} else {
					code := external.resolve(key, ref)
					if code != "" {
						reason = code
					}
				}
			}
		}
		if len(deps) > 0 {
			x["dependencies"] = deps
		}
		switch item.status {
		case "changes_requested", "rejected", "revoked", "retired", "disabled":
			reason = item.status
			x["actionRequired"] = "consumer"
		case "enabled":
			x["actionRequired"] = "none"
		}
		if reason != "" {
			x["error"] = regProblem(reason)
		}
		out = append(out, x)
	}
	if len(out) == 0 {
		return reply{}, errNotFound
	}
	result := crObject{"registrationId": id, "items": out}
	if len(problems) > 0 {
		result["errors"] = problems
	}
	return respond(status, result), nil
}
