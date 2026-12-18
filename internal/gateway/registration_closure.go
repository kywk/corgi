package gateway

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type reviewResource struct {
	ID, Kind, Name, Hash, Source string
	Revision                     int64
	Item, Candidate              string
	Declaration                  crObject
	Status                       string
}

func (r reviewResource) ref() crObject { return crObject{"name": r.Name, "revision": r.Revision} }
func reviewJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
func reviewNumber(m crObject, k string) int64 { var n int64; fmt.Sscan(fmt.Sprint(m[k]), &n); return n }
func reviewStrings(d crObject, k string) []string {
	out := []string{}
	for _, v := range array(d, k) {
		out = append(out, v.(string))
	}
	return out
}
func reviewRef(raw any) (string, crObject) {
	if name, ok := raw.(string); ok {
		return name, nil
	}
	m, _ := raw.(crObject)
	return regString(m, "name"), m
}

type reviewClosure struct {
	inherited            *subprojectBinding
	op                   *operation
	local                map[resourceKey]regItem
	root                 string
	active               map[resourceKey]bool
	seen                 map[resourceKey]reviewResource
	pins                 []reviewResource
	missing, tools, caps []string
}

func (c *reviewClosure) visit(d crObject) error {
	c.tools = append(c.tools, reviewStrings(d, "requiredTools")...)
	c.caps = append(c.caps, reviewStrings(d, "requiredCapabilities")...)
	for _, field := range []string{"requiredSkills", "harnesses"} {
		kind := "skill"
		if field == "harnesses" {
			kind = "harness"
		}
		for _, raw := range array(d, field) {
			name, ref := reviewRef(raw)
			if err := c.resolve(resourceKey{kind, name}, ref); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *reviewClosure) resolve(k resourceKey, ref crObject) error {
	block := func(reason string) error { c.missing = append(c.missing, reason+":"+k.kind+":"+k.name); return nil }
	if c.active[k] {
		return block("cycle")
	}
	if len(c.seen) >= 350 {
		return block("quota_exceeded")
	}
	local, own := c.local[k]
	var pin reviewResource
	var err error
	if own && ref["revision"] == nil {
		if slices.Contains([]string{"changes_requested", "rejected", "retired", "revoked"}, local.status) {
			return block(local.status)
		}
		if local.labelConflict && ref["version"] != nil || !regVersionMatch(regString(ref, "version"), regString(local.declaration, "version")) {
			return block("version_mismatch")
		}
		pin, err = c.op.proposedResource(local)
	} else {
		pin, err = c.op.grantedResource(k, ref)
		if err == sql.ErrNoRows && c.inherited != nil && k.kind == "skill" && !strings.HasPrefix(k.name, "platform.") {
			pin, err = c.op.inheritedSkill(*c.inherited, k, ref)
		}
	}
	if err == sql.ErrNoRows {
		return block("dependency_unavailable")
	}
	if err != nil {
		return err
	}
	switch pin.Status {
	case "disabled":
		if pin.Item == "" || pin.Item != c.root {
			return block("disabled")
		}
	case "enabled":
	case "pending_review", "reviewing", "testing", "approved", "submitted":
		if pin.Item == "" {
			return block("dependency_unavailable")
		}
	default:
		return block(pin.Status)
	}
	if prev, ok := c.seen[k]; ok {
		if prev.ID != pin.ID || prev.Revision != pin.Revision {
			return block("version_mismatch")
		}
		return nil
	}
	c.seen[k] = pin
	c.active[k] = true
	if err := c.visit(pin.Declaration); err != nil {
		return err
	}
	delete(c.active, k)
	c.pins = append(c.pins, pin)
	return nil
}

// Preview computes the same immutable ID as the trial. Only trial persists
// the proposed revision, under the Gateway transaction lock.
func (op *operation) proposedResource(item regItem) (reviewResource, error) {
	ns := namespaceOf(item.name)
	_, write, read, err := op.namespaceRights(ns)
	r := reviewResource{Kind: item.kind, Name: item.name, Hash: item.hash, Item: item.id, Candidate: item.candidate, Declaration: item.declaration, Status: item.status, Source: "project", Revision: 1}
	if err != nil {
		return r, err
	}
	if !write || !read {
		return r, sql.ErrNoRows
	}
	r.ID = "res_" + textSHA256(reviewJSON(op.regArgs()[:2])+":"+item.kind+":"+item.name)
	var state string
	err = op.row(`SELECT r.id,coalesce(max(v.revision) FILTER(WHERE v.content_hash=$6),max(v.revision)+1,1),
 coalesce(max(CASE WHEN v.managed_resource_id IS NOT NULL THEN 'explicit_revision_required' ELSE v.status::text END) FILTER(WHERE v.content_hash=$6),'')
 FROM gateway_registration_resources r LEFT JOIN gateway_registration_resource_revisions v
 ON (v.workspace_id,v.project_id,v.resource_id)=(r.workspace_id,r.project_id,r.id)
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND namespace=$3 AND kind=$4 AND name=$5 GROUP BY r.id`,
		op.actor.WorkspaceID, op.actor.ProjectID, ns, item.kind, strings.TrimPrefix(item.name, ns+"."), item.hash).Scan(&r.ID, &r.Revision, &state)
	if err == sql.ErrNoRows {
		err = nil
	}
	if state != "" {
		r.Status = state
	}
	return r, err
}

func (op *operation) grantedResource(k resourceKey, ref crObject) (reviewResource, error) {
	if strings.HasPrefix(k.name, "platform.") {
		return op.platformReviewResource(k, ref)
	}
	rows, err := op.rows(`SELECT r.id,v.revision,v.content_hash,v.status,c.declaration,coalesce(l.label,''),c.id
 FROM gateway_registration_resources r JOIN gateway_namespace_grants g USING(workspace_id,project_id,namespace)
 JOIN gateway_registration_resource_revisions v ON (v.workspace_id,v.project_id,v.resource_id)=(r.workspace_id,r.project_id,r.id)
 JOIN gateway_registration_candidates c ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=(v.workspace_id,v.project_id,v.source_client_id,v.candidate_id)
 LEFT JOIN gateway_registration_resource_labels l ON (l.workspace_id,l.project_id,l.resource_id,l.resource_revision)=(v.workspace_id,v.project_id,v.resource_id,v.revision)
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND g.access_client_id=$3 AND g.can_reference AND r.kind=$4 AND r.namespace||'.'||r.name=$5
 AND ($6::bigint IS NULL OR v.revision=$6) AND (v.managed_resource_id IS NULL OR $6 IS NOT NULL) AND (v.managed_resource_id IS NULL OR NOT EXISTS(
 SELECT FROM gateway_agent_resource_revocations x WHERE (x.resource_id,x.revision)=(v.managed_resource_id,v.managed_revision)))`, op.regArgs(k.kind, k.name, ref["revision"])...)
	var pin reviewResource
	if err != nil {
		return pin, err
	}
	defer rows.Close()
	for rows.Next() {
		r := reviewResource{Name: k.name, Kind: k.kind, Source: "project"}
		var b []byte
		var label string
		if err := rows.Scan(&r.ID, &r.Revision, &r.Hash, &r.Status, &b, &label, &r.Candidate); err != nil {
			return r, err
		}
		if !regVersionMatch(regString(ref, "version"), label) {
			continue
		}
		if pin.ID != "" && r.Revision != pin.Revision {
			return reviewResource{Status: "version_mismatch"}, nil
		}
		r.Declaration, err = regObject(b)
		if err != nil {
			return r, err
		}
		pin = r
	}
	if err := rows.Err(); err != nil {
		return pin, err
	}
	if pin.ID == "" {
		return pin, sql.ErrNoRows
	}
	return pin, nil
}
func (op *operation) freezeResource(r reviewResource) error {
	if r.Item == "" {
		return nil
	}
	ns := namespaceOf(r.Name)
	_, err := op.exec(`INSERT INTO gateway_registration_resources(workspace_id,project_id,id,namespace,kind,name)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, op.actor.WorkspaceID, op.actor.ProjectID, r.ID, ns, r.Kind, strings.TrimPrefix(r.Name, ns+"."))
	if err != nil {
		return err
	}
	var hash string
	err = op.row(`INSERT INTO gateway_registration_resource_revisions(workspace_id,project_id,source_client_id,resource_id,revision,candidate_id,content_hash)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(workspace_id,project_id,resource_id,revision) DO UPDATE SET status=gateway_registration_resource_revisions.status RETURNING content_hash`, op.regArgs(r.ID, r.Revision, r.Candidate, r.Hash)...).Scan(&hash)
	if err != nil {
		return err
	}
	if hash != r.Hash {
		return errReviewConflict
	}
	if label := regString(r.Declaration, "version"); label != "" {
		_, err = op.exec(`INSERT INTO gateway_registration_resource_labels VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, op.actor.WorkspaceID, op.actor.ProjectID, r.ID, r.Revision, label)
	}
	return err
}

func reviewSet(s []string) []string { slices.Sort(s); return slices.Compact(s) }

// A platform reference needs an explicit client mount and an unrevoked
// published version. Neither the display slug nor a digest conveys access.
func (op *operation) platformReviewResource(k resourceKey, ref crObject) (reviewResource, error) {
	r := reviewResource{Name: k.name, Kind: k.kind, Source: "platform", Status: "enabled"}
	if ref["version"] != nil {
		return r, sql.ErrNoRows
	}
	rows, err := op.rows(`SELECT g.resource_id,g.resource_revision,v.text_sha256,v.settings
 FROM gateway_platform_resource_grants g JOIN gateway_agent_resources a ON a.id=g.resource_id
 JOIN gateway_agent_resource_versions v ON (v.resource_id,v.revision)=(g.resource_id,g.resource_revision)
 WHERE g.workspace_id=$1 AND g.project_id=$2 AND g.access_client_id=$3 AND g.revoked_at IS NULL
 AND a.kind=$4 AND a.archive IS NULL AND v.body_purged_at IS NULL AND 'platform.'||(v.settings->>'slug')=$5
 AND ($6::bigint IS NULL OR v.revision=$6)
 AND NOT EXISTS(SELECT FROM gateway_agent_resource_revocations x WHERE (x.resource_id,x.revision)=(v.resource_id,v.revision))
 AND NOT EXISTS(SELECT FROM gateway_agent_resource_policy_emergency_blocks b WHERE b.resource_id=a.id AND b.restored_by_revision IS NULL AND (b.workspace_id IS NULL OR (b.workspace_id,b.project_id)=($1,$2)))`, op.regArgs(k.kind, k.name, ref["revision"])...)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		if r.ID != "" {
			return reviewResource{Status: "version_mismatch"}, nil
		}
		var raw []byte
		if err := rows.Scan(&r.ID, &r.Revision, &r.Hash, &raw); err != nil {
			return r, err
		}
		settings, err := regObject(raw)
		if err != nil {
			return r, err
		}
		r.Declaration = crObject{"requiredTools": settings["required_tools"], "package": settings["package"]}
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	if r.ID == "" {
		return r, sql.ErrNoRows
	}
	return r, nil
}
