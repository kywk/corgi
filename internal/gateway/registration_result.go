package gateway

import (
	"fmt"
	"slices"
	"strings"
)

type regItem struct {
	resourceKey
	id, status  string
	revision    int64
	declaration crObject
}

func (op *operation) registrationItems(id string) ([]regItem, error) {
	rows, err := op.rows(`SELECT i.id,c.kind,c.full_name,i.revision,
 CASE WHEN c.status IN ('revoked','retired','rejected') OR i.status='pending_review' THEN c.status ELSE i.status END,c.declaration
 FROM gateway_registration_items i JOIN gateway_registration_candidates c
 ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=(i.workspace_id,i.project_id,i.access_client_id,i.candidate_id)
 WHERE i.workspace_id=$1 AND i.project_id=$2 AND i.access_client_id=$3 AND i.registration_id=$4 ORDER BY i.created_at,i.id`, op.regArgs(id)...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (regItem, error) {
		var item regItem
		var b []byte
		if err := row.Scan(&item.id, &item.kind, &item.name, &item.revision, &item.status, &b); err != nil {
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

// Only an enabled revision with an explicit reference grant can satisfy an
// external dependency. Ambiguous labels require an explicit revision.
func (op *operation) externalDependency(k resourceKey, ref crObject) (string, error) {
	rows, err := op.rows(`SELECT v.revision,coalesce(l.label,''),v.status
 FROM gateway_registration_resources r JOIN gateway_namespace_grants g USING(workspace_id,project_id,namespace)
 JOIN gateway_registration_resource_revisions v ON (v.workspace_id,v.project_id,v.resource_id)=(r.workspace_id,r.project_id,r.id)
 LEFT JOIN gateway_registration_resource_labels l ON (l.workspace_id,l.project_id,l.resource_id,l.resource_revision)=(v.workspace_id,v.project_id,v.resource_id,v.revision)
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND g.access_client_id=$3 AND g.can_reference AND r.kind=$4 AND r.namespace=$5 AND r.name=$6`,
		op.regArgs(k.kind, namespaceOf(k.name), k.name[strings.LastIndexByte(k.name, '.')+1:])...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	matches := map[int64]string{}
	for rows.Next() {
		var rev int64
		var label, status string
		if err := rows.Scan(&rev, &label, &status); err != nil {
			return "", err
		}
		if ref["revision"] != nil && fmt.Sprint(ref["revision"]) != fmt.Sprint(rev) || !regVersionMatch(regString(ref, "version"), label) {
			continue
		}
		matches[rev] = status
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(matches) > 1 {
		return "version_mismatch", nil
	}
	for _, s := range matches {
		if s == "enabled" {
			return "", nil
		}
		if s == "revoked" {
			return "resource_revoked", nil
		}
	}
	return "dependency_unavailable", nil
}
func (op *operation) registrationResult(id string, status int, problems []crObject) (reply, error) {
	items, err := op.registrationItems(id)
	if err != nil {
		return reply{}, err
	}
	visible := map[resourceKey]regItem{}
	for _, item := range items {
		if !op.actor.hasConsumerAction(regAction(item.kind)) {
			continue
		}
		if item.kind == "skill" || item.kind == "harness" {
			ns := namespaceOf(item.name)
			exists, write, _, err := op.namespaceRights(ns)
			if err != nil {
				return reply{}, err
			}
			if exists && !write {
				continue
			}
			visible[resourceKey{"namespace", ns}] = regItem{}
		}
		visible[item.resourceKey] = item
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
					if !regVersionMatch(regString(ref, "version"), regString(dep.declaration, "version")) {
						reason = "version_mismatch"
					} else if dep.status == "revoked" {
						reason = "resource_revoked"
					} else if dep.status != "enabled" && dep.status != "approved" {
						reason = "dependency_unavailable"
					}
				} else {
					code, err := op.externalDependency(key, ref)
					if err != nil {
						return reply{}, err
					}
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
