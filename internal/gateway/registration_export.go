package gateway

import (
	"strings"
)

func (q *reviewRequest) export() (crObject, error) {
	client := q.request.PathValue("accessClient")
	dev := q.input["mode"] == "development"
	if dev && !q.can("resource.export", q.scope) {
		return nil, errRegistrationDenied
	}
	q.actor.accessClientID = client
	project := crObject{"id": q.project.ID}
	if q.project.Slug != nil {
		project["slug"] = *q.project.Slug
	}
	out := crObject{"manifestVersion": "1.0", "project": project, "accessClient": client}
	agents := []crObject{}
	names := map[string]bool{}
	resources := map[resourceKey]int64{}
	for _, raw := range array(q.input, "bindings") {
		pin := raw.(crObject)
		var name string
		var contract, policy []byte
		err := q.row(`SELECT r.name,b.contract_snapshot,b.policy_snapshot FROM gateway_binding_revisions b
 JOIN gateway_agent_requirements r ON (r.workspace_id,r.project_id,r.access_client_id,r.id)=(b.workspace_id,b.project_id,b.access_client_id,b.requirement_id)
 JOIN gateway_access_client_projects cp ON (cp.workspace_id,cp.project_id,cp.access_client_id)=(b.workspace_id,b.project_id,b.access_client_id)
 JOIN gateway_access_clients a ON (a.workspace_id,a.id)=(cp.workspace_id,cp.access_client_id)
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(b.workspace_id,b.project_id,b.publication_id)
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND b.access_client_id=$3 AND b.binding_id=$4 AND b.revision=$5
 AND b.status='enabled' AND cp.enabled AND a.enabled AND p.enabled AND ('*'=ANY(cp.targets) OR p.alias=ANY(cp.targets)) AND 'invoke'=ANY(cp.actions)`, q.regArgs(pin["bindingId"], pin["bindingRevision"])...).Scan(&name, &contract, &policy)
		if err != nil {
			return nil, missing(err)
		}
		if names[name] {
			return nil, errReviewConflict
		}
		names[name] = true
		d, err := regObject(contract)
		if err != nil {
			return nil, err
		}
		pol, err := regObject(policy)
		if err != nil {
			return nil, err
		}
		agent := crObject{"name": name, "bindingId": pin["bindingId"], "bindingRevision": pin["bindingRevision"]}
		for _, k := range []string{"inputSchema", "outputSchema", "harnesses"} {
			if d[k] != nil {
				agent[k] = d[k]
			}
		}
		if d["skills"] != nil {
			agent["requiredSkills"] = d["skills"]
		}
		if d["capabilities"] != nil {
			agent["requiredCapabilities"] = d["capabilities"]
		}
		if pol["requiredTools"] != nil {
			agent["requiredTools"] = pol["requiredTools"]
		}
		agents = append(agents, agent)
		for _, k := range []string{"skill", "harness"} {
			field := "skills"
			if k == "harness" {
				field = "harnesses"
			}
			for _, raw := range array(d, field) {
				name, ref := reviewRef(raw)
				key := resourceKey{k, name}
				r, err := q.grantedResource(key, ref)
				if err != nil {
					return nil, missing(err)
				}
				if r.Status != "enabled" || reviewNumber(ref, "revision") != r.Revision {
					return nil, errReviewConflict
				}
				if !dev || r.Source == "platform" {
					continue
				}
				if rev, ok := resources[key]; ok {
					if rev != r.Revision {
						return nil, errReviewConflict
					}
					continue
				}
				resources[key] = r.Revision
				ns := namespaceOf(name)
				if out["namespace"] != nil && out["namespace"] != ns {
					return nil, errReviewConflict
				}
				out["namespace"] = ns
				_, write, read, err := q.namespaceRights(ns)
				if err != nil {
					return nil, err
				}
				if !write || !read || !q.can("resource.export", q.scope) {
					return nil, errRegistrationDenied
				}
				var content string
				err = q.row(`SELECT convert_from(b.content,'UTF8') FROM gateway_registration_candidates c JOIN gateway_agent_resource_blobs b ON b.sha256=c.text_sha256 WHERE c.workspace_id=$1 AND c.project_id=$2 AND c.id=$3 AND c.behavior_hash=$4`, q.scope.WorkspaceID, q.scope.ProjectID, r.Candidate, r.Hash).Scan(&content)
				if err != nil {
					return nil, missing(err)
				}
				def := without(r.Declaration, "kind", "contentHash")
				def["name"] = strings.TrimPrefix(name, ns+".")
				def["content"] = content
				out[field] = append(array(out, field), def)
			}
		}
	}
	out["agents"] = agents
	if len(reviewJSON(out)) > manifestBytes {
		return nil, errRegistrationSize
	}
	schemas, err := registrationSchemas()
	if err != nil {
		return nil, err
	}
	obj, err := regObject([]byte(reviewJSON(out)))
	if err != nil {
		return nil, err
	}
	if schemas["ExportResult"].Validate(obj) != nil {
		return nil, errReviewConflict
	}
	// A pinned export can be used without a registration POST. Reproduce the
	// SDK projection here so invocation can still require an exact manifest.
	demands := []any{}
	for _, raw := range array(obj, "agents") {
		a := raw.(crObject)
		a["required"] = true
		if _, err := normalizeItem(a); err != nil {
			return nil, err
		}
		demands = append(demands, without(a))
		a["requirementHash"] = regDigest(a)
	}
	indexes := []any{}
	for _, kind := range []string{"skill", "harness"} {
		field := "skills"
		if kind == "harness" {
			field = "harnesses"
		}
		for _, raw := range array(obj, field) {
			r := raw.(crObject)
			if _, err := normalizeItem(r); err != nil {
				return nil, err
			}
			indexes = append(indexes, crObject{"kind": kind, "name": regString(obj, "namespace") + "." + regString(r, "name"), "contentHash": regDigest(without(r, "name", "version"))})
		}
	}
	index := crObject{"manifestVersion": "1.0", "project": project, "agents": demands, "resources": indexes}
	index["manifestHash"] = regDigest(index)
	index["agents"] = obj["agents"]
	index["accessClient"] = client
	if err := q.saveManifestIndex(index); err != nil {
		return nil, err
	}
	return out, nil
}
