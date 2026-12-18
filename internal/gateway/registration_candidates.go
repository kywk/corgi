package gateway

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

var errReviewConflict = &apiError{409, "revision_conflict", "Review snapshot has changed"}

type reviewPlan struct {
	ID                   string
	Revision             int64
	Item                 regItem
	Requirement          string
	RequirementRevision  int64
	Members              []string
	snapshots            map[string]CompanyAgentSnapshot
	Resources            []reviewResource
	Contract, Policy     crObject
	Missing, Tools, Caps []string
	Dual                 bool
	rank, extra          int
}

func (p reviewPlan) hash() string {
	if p.Item.kind != "agent" {
		return crHash(reviewJSON([]any{p.Item.hash, p.ID, p.Revision, p.Contract, p.Policy}))
	}
	v, _ := regObject([]byte(reviewJSON(crObject{"requirementRevision": p.RequirementRevision, "target": crObject{"id": p.ID, "revision": p.Revision}, "skills": p.Contract["skills"], "harnesses": p.Contract["harnesses"], "members": p.Members, "requiredTools": p.Tools, "overrides": crObject{}, "policy": p.Policy})))
	return regDigest(v)
}
func (p reviewPlan) ceiling() crObject {
	return crObject{"tools": p.Tools, "capabilities": p.Caps, "skills": p.Contract["skills"], "harnesses": p.Contract["harnesses"]}
}
func (op *operation) reviewPlans(item regItem, items []regItem) ([]reviewPlan, error) {
	a := op.actor
	project, err := op.project(a.WorkspaceID, a.ProjectID)
	if err != nil {
		return nil, err
	}
	governance, err := op.agentResourceGovernance(project.ID)
	if err != nil {
		return nil, err
	}
	c := reviewClosure{op: op, root: item.id, local: map[resourceKey]regItem{}, seen: map[resourceKey]reviewResource{}, active: map[resourceKey]bool{}, missing: []string{}, tools: []string{}, caps: []string{}}
	for _, x := range items {
		c.local[x.resourceKey] = x
	}
	if item.kind == "skill" || item.kind == "harness" {
		err = c.resolve(item.resourceKey, nil)
	} else {
		err = c.visit(item.declaration)
	}
	if err != nil {
		return nil, err
	}
	p := reviewPlan{Item: item, ID: item.candidate, Revision: 1, Resources: c.pins, Missing: c.missing, Tools: reviewSet(c.tools), Caps: reviewSet(c.caps), Dual: governance.Enabled || len(c.tools) > 0}
	skills, harnesses := []crObject{}, []crObject{}
	hashes := []string{}
	for _, r := range c.pins {
		if r.Declaration["package"] != nil {
			p.Dual = true
		}
		hashes = append(hashes, r.Hash)
		if r.Kind == "skill" {
			skills = append(skills, r.ref())
		} else {
			harnesses = append(harnesses, r.ref())
		}
		if r.Item == item.id {
			p.ID = r.ID
			p.Revision = r.Revision
		}
	}
	p.Contract = crObject{"skills": skills, "harnesses": harnesses, "capabilities": p.Caps, "requiredTools": p.Tools}
	p.Policy = crObject{"policyRevision": project.PolicyVersion, "requiredTools": p.Tools, "governance": governance, "resourceHashes": hashes}
	if item.kind != "namespace" && item.kind != "retirement" {
		var active bool
		if err := op.row(`SELECT EXISTS(SELECT FROM gateway_access_client_projects cp JOIN gateway_access_clients a ON (a.workspace_id,a.id)=(cp.workspace_id,cp.access_client_id)
 JOIN gateway_workspaces w ON w.id=cp.workspace_id
 WHERE cp.workspace_id=$1 AND cp.project_id=$2 AND cp.access_client_id=$3 AND a.enabled AND cp.enabled AND w.status='active' AND $4=ANY(cp.actions))`, op.regArgs(regAction(item.kind))...).Scan(&active); err != nil {
			return nil, err
		}
		if !active {
			p.Missing = append(p.Missing, "permission_denied")
		}
	}
	if item.kind != "agent" {
		return []reviewPlan{p}, nil
	}
	err = op.row("SELECT requirement_id,revision FROM gateway_requirement_revisions WHERE "+regScope+" AND candidate_id=$4", op.regArgs(item.candidate)...).Scan(&p.Requirement, &p.RequirementRevision)
	if err != nil {
		return nil, err
	}
	p.Policy["dispatchPolicy"] = "require-online"
	plans, err := op.publicationPlans(p, project, op.requireAgentModel)
	if err != nil {
		return nil, err
	}
	if item.declaration["bindingId"] == nil {
		// Unpublished catalog entries can only seed a project draft.
		rows, err := op.rows(`SELECT a.id,CASE WHEN s.agent_id IS NOT NULL THEN 2 WHEN g.enabled THEN 3 ELSE 4 END
 FROM gateway_company_agents a LEFT JOIN gateway_agent_grants g ON g.agent_id=a.id AND g.workspace_id=$1
 LEFT JOIN gateway_project_agents s ON s.workspace_id=g.workspace_id AND s.agent_id=g.agent_id AND s.project_id=$2
 WHERE a.enabled AND a.deleted_at IS NULL AND coalesce(g.enabled,true)
 AND NOT EXISTS (SELECT FROM gateway_publication_revisions pr WHERE pr.workspace_id=$1 AND pr.project_id=$2 AND pr.agent_id=a.id)
 ORDER BY a.id`, a.WorkspaceID, a.ProjectID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			q := p
			var id string
			if err := rows.Scan(&id, &q.rank); err != nil {
				return nil, err
			}
			q.ID = "draft:" + id
			if len(q.ID) > 128 {
				q.ID = "draft:" + textSHA256(id)
			}
			q.Missing = append(slices.Clone(c.missing), "publication")
			if q.rank >= 3 {
				q.Missing = append(q.Missing, "assignment")
			}
			if q.rank == 4 {
				q.Missing = append(q.Missing, "grant")
			}
			plans = append(plans, q)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(plans, func(x, y reviewPlan) int {
		return cmp.Or(cmp.Compare(x.rank, y.rank), cmp.Compare(x.extra, y.extra), cmp.Compare(len(x.Missing), len(y.Missing)), strings.Compare(x.ID, y.ID))
	})
	return plans, nil
}

type reviewPublication struct {
	id, alias         string
	revision          int64
	contract          PublicationContract
	target            WorkbenchTarget
	granted, existing bool
}

func (op *operation) publicationPlans(base reviewPlan, project Project, checkModel agentModelCheck) ([]reviewPlan, error) {
	d := base.Item.declaration
	rows, err := op.rows(`SELECT p.id,p.alias,p.current_revision,coalesce(r.agent_id,r.group_id),r.group_id IS NOT NULL,to_jsonb(c),
 ('*'=ANY(cp.targets) OR p.alias=ANY(cp.targets)) AND 'invoke'=ANY(cp.actions),
 EXISTS(SELECT FROM gateway_binding_revisions b WHERE (b.workspace_id,b.project_id,b.access_client_id,b.publication_id,b.publication_revision)=(p.workspace_id,p.project_id,$3,p.id,p.current_revision) AND b.status='enabled')
 FROM gateway_publications p JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=(p.workspace_id,p.project_id,p.id,p.current_revision)
 JOIN gateway_contract_versions c ON (c.workspace_id,c.project_id,c.contract_id,c.version)=(r.workspace_id,r.project_id,r.contract_id,r.contract_version)
 JOIN gateway_access_client_projects cp ON (cp.workspace_id,cp.project_id)=(p.workspace_id,p.project_id)
 JOIN gateway_access_clients ac ON (ac.workspace_id,ac.id)=(cp.workspace_id,cp.access_client_id)
 JOIN gateway_workspaces w ON w.id=p.workspace_id
 WHERE p.workspace_id=$1 AND p.project_id=$2 AND cp.access_client_id=$3 AND cp.enabled AND ac.enabled AND p.enabled AND w.status='active'
 AND ($4::text IS NULL OR EXISTS(SELECT FROM gateway_binding_revisions b WHERE (b.workspace_id,b.project_id,b.access_client_id,b.publication_id,b.publication_revision)=(p.workspace_id,p.project_id,$3,p.id,p.current_revision) AND b.status='enabled' AND b.binding_id=$4 AND b.revision=$5 AND b.requirement_id=$6))`, op.regArgs(d["bindingId"], d["bindingRevision"], base.Requirement)...)
	if err != nil {
		return nil, err
	}
	pubs, err := collect(rows, func(s scanner) (reviewPublication, error) {
		var p reviewPublication
		var group bool
		var raw []byte
		if err := s.Scan(&p.id, &p.alias, &p.revision, &p.target.ID, &group, &raw, &p.granted, &p.existing); err != nil {
			return p, err
		}
		p.target.Type = "agent"
		if group {
			p.target.Type = "group"
		}
		return p, json.Unmarshal(raw, &p.contract)
	})
	if err != nil {
		return nil, err
	}
	scope := Scope{WorkspaceID: project.WorkspaceID, ProjectID: project.ID}
	out := []reviewPlan{}
	for _, pub := range pubs {
		on, err := op.dispatchTargetEnabled(scope, pub.target)
		if err != nil {
			return nil, err
		}
		if !on {
			continue
		}
		p := base
		p.ID = pub.id
		p.Revision = pub.revision
		p.rank = 1
		if pub.existing {
			p.rank = 0
		}
		p.Missing = slices.Clone(base.Missing)
		p.Policy = without(base.Policy)
		p.Contract = without(base.Contract)
		if !pub.granted {
			p.Missing = append(p.Missing, "invoke:"+pub.alias)
			p.Dual = true
		}
		if pref := regString(d, "preferredAgent"); pref != "" && pref != pub.alias && pref != pub.target.ID {
			p.extra++
		}
		for k, raw := range map[string]json.RawMessage{"inputSchema": pub.contract.Input, "outputSchema": pub.contract.Output} {
			schema, e := regObject(raw)
			if e != nil {
				return nil, e
			}
			p.Contract[k] = schema
			if d[k] != nil && regDigest(d[k]) != regDigest(schema) {
				p.Missing = append(p.Missing, k)
			}
		}
		for _, cap := range p.Caps {
			if cap != pub.contract.capability() && !pub.contract.Capabilities[cap] {
				p.Missing = append(p.Missing, "capability:"+cap)
			}
		}
		if pub.contract.SideEffects != "" && pub.contract.SideEffects != "none" {
			p.Dual = true
		}
		if err := op.reviewMembers(&p, project, scope, pub, checkModel); err != nil {
			return nil, err
		}
		if len(p.Members) == 0 {
			continue
		}
		p.Missing = reviewSet(p.Missing)
		out = append(out, p)
	}
	return out, nil
}
func (op *operation) reviewMembers(p *reviewPlan, project Project, scope Scope, pub reviewPublication, checkModel agentModelCheck) error {
	rows, err := op.rows(`SELECT agent_id,assignment_revision,coalesce(company_revision,0),coalesce(remote_revision,0)
 FROM gateway_publication_members WHERE workspace_id=$1 AND project_id=$2 AND publication_id=$3 AND revision=$4 ORDER BY position`, scope.WorkspaceID, scope.ProjectID, p.ID, p.Revision)
	if err != nil {
		return err
	}
	settings := &workbenchPublicationSettings{Agents: map[string]workbenchAgentPin{}, Groups: map[string]workbenchGroup{}}
	for rows.Next() {
		var id string
		pin := workbenchAgentPin{Contract: &pub.contract}
		if err := rows.Scan(&id, &pin.AssignmentRevision, &pin.CompanyRevision, &pin.RemoteRevision); err != nil {
			rows.Close()
			return err
		}
		settings.Agents[id] = pin
		p.Members = append(p.Members, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	settings.DirectAgentIDs = p.Members
	settings.Groups[pub.target.ID] = workbenchGroup{WorkbenchGroupRoute: WorkbenchGroupRoute{"ordered", p.Members}}
	// Releases with workbench mounts must be resolved with the original overlay.
	if _, stored, e := op.workbenchPublishedSettings(scope, p.Revision); e == nil {
		settings = stored
	} else if !errors.Is(e, errNotFound) {
		return e
	}
	grants := crObject{}
	p.snapshots = map[string]CompanyAgentSnapshot{}
	for _, id := range p.Members {
		pin := settings.Agents[id]
		if pin.Contract == nil {
			p.Members = nil
			return nil
		}
		grant, err := op.checkPublicationMember(scope, id, pin)
		if err != nil {
			return err
		}
		enabled, err := op.dispatchTargetEnabled(scope, WorkbenchTarget{"agent", id})
		if err != nil {
			return err
		}
		if !enabled || grant == 0 {
			p.Members = nil
			return nil
		}
		grants[id] = grant
		if pin.RemoteRevision != 0 {
			if len(p.Resources)+len(p.Tools) > 0 {
				p.Missing = append(p.Missing, "isolation:"+id)
			}
			continue
		}
		cfg, err := op.resolveWorkbenchConfiguration(project, scope, settings, p.Revision, pub.target, id, time.Time{}, checkModel)
		if err != nil {
			var fault *apiError
			if errors.As(err, &fault) {
				p.Members = nil
				return nil
			}
			return err
		}
		p.snapshots[id] = cfg.Snapshot
		p.Policy["snapshot:"+id] = crHash(reviewJSON(cfg.Snapshot))
		p.Policy["provider:"+id] = cfg.Snapshot.ProviderID
		p.Policy["model:"+id] = cfg.Snapshot.ModelID
		for _, tool := range p.Tools {
			if !slices.Contains(cfg.Snapshot.Tools, tool) {
				p.Missing = append(p.Missing, "tool:"+id+":"+tool)
			}
		}
		for _, tool := range cfg.Snapshot.Tools {
			if !slices.Contains(p.Tools, tool) {
				p.extra++
			}
		}
		for _, r := range p.Resources {
			if r.Source != "platform" {
				continue
			}
			mounted := false
			if cfg.Snapshot.Resources != nil {
				for _, e := range cfg.Snapshot.Resources.Entries {
					if e.Ref != nil && e.Ref.ResourceID == r.ID && e.Ref.Revision == r.Revision {
						mounted = true
					}
				}
			}
			if !mounted {
				p.Missing = append(p.Missing, "mount:"+id+":"+r.Name)
			}
		}
		if cfg.Snapshot.Resources != nil {
			for _, entry := range cfg.Snapshot.Resources.Entries {
				if entry.Package != nil {
					p.Dual = true
				}
				if !subset(entry.RequiredTools, p.Tools) {
					p.Missing = append(p.Missing, "required_tools:"+id)
				}
			}
		}
	}
	p.Policy["grants"] = grants
	p.Policy["capability"] = pub.contract.capability()
	p.Policy["order"] = strings.Join(p.Members, ",")
	return nil
}

// A derived plan is private to this request. It can be saved with blockers,
// but the trial must reconstruct the same target from the current grants.
// The consumer's declaration and the shared publication are never updated.
func (p reviewPlan) projectDraft() crObject {
	pins := []crObject{}
	for _, r := range p.Resources {
		pins = append(pins, crObject{"resourceId": r.ID, "revision": r.Revision, "source": r.Source, "hash": r.Hash})
	}
	return crObject{"candidateId": p.ID, "candidateRevision": p.Revision, "declarationHash": p.Item.hash, "members": p.Members, "resources": pins, "ceiling": p.ceiling(), "policy": p.Policy, "missing": p.Missing}
}
