package testdb

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lib/pq"
)

// BindingTarget selects one existing grant and one published alias. Supply
// LineageID for a service key or ConsumerID for an OAuth consumer.
// Name defaults to Alias. Set it explicitly for aliases outside the Manifest
// naming rules. RequiredTools defaults to no tool access.
type BindingTarget struct {
	WorkspaceID, ProjectID string
	LineageID, ConsumerID  string
	Alias, Name            string
	RequiredTools          []string
	// Offline business fixtures submit before workers start. Health tests opt into the production default.
	RequireOnline bool
	// Resolve the effective managed configuration at the selected publication.
	ManagedSnapshot func(tx *sql.Tx, publicationID string, revision int64, agentID string) (any, error)
}

type BindingPin struct {
	ID       string `json:"bindingId"`
	Revision int64  `json:"bindingRevision"`
}

// ApproveBinding seeds a fresh, resource-free requirement for business tests.
// The default belongs to the Access Client, including other keys of that client.
// It never edits grants, replaces a default, or follows subsequent publications.
func ApproveBinding(t testing.TB, db *sql.DB, target BindingTarget) BindingPin {
	t.Helper()
	if (target.LineageID == "") == (target.ConsumerID == "") {
		t.Fatal("select exactly one lineage or consumer")
	}
	if target.Name == "" {
		target.Name = target.Alias
	}
	tools := append([]string{}, target.RequiredTools...)
	slices.Sort(tools)
	tools = slices.Compact(tools)
	tx, err := db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	var client, pub, capability, suffix string
	var revision, policyRevision int64
	var input, output json.RawMessage
	var members pq.StringArray
	err = tx.QueryRow(`
 SELECT c.access_client_id,p.id,r.revision,j.policy_version,v.semantics->>'capability',
        v.input_schema,v.output_schema,gen_random_uuid()::text
 FROM gateway_consumers c
 JOIN gateway_workspaces w ON w.id=c.workspace_id AND w.status='active'
 JOIN gateway_access_clients a ON (a.workspace_id,a.id)=(c.workspace_id,c.access_client_id)
 JOIN gateway_access_client_projects cp ON (cp.workspace_id,cp.project_id,cp.access_client_id)=
     (c.workspace_id,c.project_id,c.access_client_id)
 JOIN gateway_publications p ON (p.workspace_id,p.project_id)=(c.workspace_id,c.project_id)
 JOIN gateway_projects j ON (j.workspace_id,j.id)=(p.workspace_id,p.project_id)
 JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=
     (p.workspace_id,p.project_id,p.id,p.current_revision)
 JOIN gateway_contract_versions v ON (v.workspace_id,v.project_id,v.contract_id,v.version)=
     (r.workspace_id,r.project_id,r.contract_id,r.contract_version)
 WHERE c.workspace_id=$1 AND c.project_id=$2 AND p.alias=$3
 AND (c.lineage_id=NULLIF($4,'') OR c.id=NULLIF($5,''))
 AND c.enabled AND a.enabled AND cp.enabled AND p.enabled AND j.status='active'
 AND 'invoke'=ANY(c.actions) AND 'invoke'=ANY(cp.actions)
 AND (p.alias=ANY(c.targets) OR '*'=ANY(c.targets))
 AND (p.alias=ANY(cp.targets) OR '*'=ANY(cp.targets))
 AND j.policy->'capabilities' ? (v.semantics->>'capability')
 AND (cardinality($6::text[])=0 OR j.policy->'tools' ?& $6::text[])
 AND NOT EXISTS (SELECT FROM gateway_target_availability s
     WHERE (s.workspace_id,s.project_id,s.target_kind,s.target_id)=(p.workspace_id,p.project_id,
       CASE WHEN r.agent_id IS NULL THEN 'group' ELSE 'agent' END,coalesce(r.agent_id,r.group_id))
     AND NOT s.enabled)`, target.WorkspaceID, target.ProjectID, target.Alias, target.LineageID, target.ConsumerID, pq.Array(tools)).
		Scan(&client, &pub, &revision, &policyRevision, &capability, &input, &output, &suffix)
	if err != nil {
		t.Fatalf("resolve granted publication %q: %v", target.Alias, err)
	}

	pin := BindingPin{"bind_" + suffix, 1}
	requirement, candidate := "req_"+suffix, "candidate_"+suffix
	type object = map[string]any
	encode := func(v object) string {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	hash := func(s string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s))) }
	caps := []string{capability}
	empty := []string{}
	declaration := encode(object{"name": target.Name, "required": true, "requiredCapabilities": caps, "requiredTools": tools})
	var enabled bool
	var global, local int64
	err = tx.QueryRow(`SELECT coalesce(bool_or(enabled),false),
 coalesce(max(version) FILTER (WHERE workspace_id IS NULL AND project_id IS NULL),0),
 coalesce(max(version) FILTER (WHERE workspace_id=$1 AND project_id=$2),0)
 FROM gateway_release_governance WHERE workspace_id IS NULL OR (workspace_id=$1 AND project_id=$2)`,
		target.WorkspaceID, target.ProjectID).Scan(&enabled, &global, &local)
	if err != nil {
		t.Fatal(err)
	}
	grants := map[string]int64{}
	dispatch := "allow-queue"
	if target.RequireOnline {
		dispatch = "require-online"
	}
	policy := object{"dispatchPolicy": dispatch, "policyRevision": policyRevision, "requiredTools": tools, "resourceHashes": empty,
		"governance": object{"Enabled": enabled, "GlobalVersion": global, "ProjectVersion": local}, "grants": grants}
	var managed pq.StringArray
	var versions pq.Int64Array
	err = tx.QueryRow(`SELECT array_agg(m.agent_id ORDER BY m.position),array_agg(g.revision ORDER BY m.position),
 array_agg(m.agent_id ORDER BY m.position) FILTER (WHERE m.kind='managed')
 FROM gateway_publication_members m LEFT JOIN gateway_agent_grants g USING (workspace_id,agent_id)
 WHERE m.workspace_id=$1 AND m.project_id=$2 AND m.publication_id=$3 AND m.revision=$4`,
		target.WorkspaceID, target.ProjectID, pub, revision).Scan(&members, &versions, &managed)
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range members {
		grants[id] = versions[i]
	}
	policy["order"] = strings.Join(members, ",")
	slices.Sort(members)
	for _, id := range managed {
		if target.ManagedSnapshot == nil {
			t.Fatal("managed publication needs an effective snapshot resolver")
		}
		snapshot, err := target.ManagedSnapshot(tx, pub, revision, id)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		policy["snapshot:"+id] = hash(string(raw))
	}
	contract := encode(object{"capabilities": caps, "inputSchema": input, "outputSchema": output, "skills": empty, "harnesses": empty})
	ceiling := encode(object{"capabilities": caps, "tools": tools, "skills": empty, "harnesses": empty})
	digest := hash(encode(object{
		"requirementRevision": 1, "target": object{"id": pub, "revision": revision},
		"skills": empty, "harnesses": empty, "members": members, "requiredTools": tools, "overrides": object{}, "policy": policy,
	}))

	scope := []any{target.WorkspaceID, target.ProjectID, client}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(query, append(scope, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO gateway_registration_candidates
 (workspace_id,project_id,access_client_id,id,kind,full_name,behavior_hash,declaration,status)
 VALUES ($1,$2,$3,$4,'agent',$5,$6,$7,'enabled')`, candidate, target.Name, hash(declaration), declaration)
	exec(`INSERT INTO gateway_agent_requirements VALUES ($1,$2,$3,$4,$5)`, requirement, target.Name)
	exec(`INSERT INTO gateway_requirement_revisions VALUES ($1,$2,$3,$4,1,$5,$6)`, requirement, candidate, hash(declaration))
	exec(`INSERT INTO gateway_agent_bindings VALUES ($1,$2,$3,$4,$5)`, pin.ID, requirement)
	exec(`INSERT INTO gateway_binding_revisions
 (workspace_id,project_id,access_client_id,binding_id,requirement_id,requirement_revision,
 publication_id,publication_revision,candidate_hash,contract_snapshot,policy_snapshot,dispatch_policy,status)
 VALUES ($1,$2,$3,$4,$5,1,$6,$7,$8,$9,$10,$11,'reviewing')`, pin.ID, requirement, pub, revision, digest, contract, encode(policy), dispatch)

	// Preserve routing order independently of the sorted set used for hashing.
	res, err := tx.Exec(`INSERT INTO gateway_binding_members
 SELECT m.workspace_id,m.project_id,$3,$4,1,m.publication_id,m.revision,m.agent_id,m.position,$7
 FROM gateway_publication_members m
 JOIN gateway_agent_grants g USING (workspace_id,agent_id)
 JOIN gateway_company_agents a ON a.id=m.agent_id
 JOIN gateway_project_agents pa ON (pa.workspace_id,pa.project_id,pa.agent_id)=(m.workspace_id,m.project_id,m.agent_id)
 LEFT JOIN gateway_remote_agents r ON r.agent_id=m.agent_id
 LEFT JOIN gateway_release_revisions v ON (v.catalog_agent_id,v.revision)=(m.agent_id,m.company_revision)
 WHERE m.workspace_id=$1 AND m.project_id=$2 AND m.publication_id=$5 AND m.revision=$6
 AND g.enabled AND a.enabled AND a.deleted_at IS NULL AND a.capability=$8
 AND NOT EXISTS (SELECT FROM gateway_target_availability s
     WHERE (s.workspace_id,s.project_id,s.target_kind,s.target_id)=(m.workspace_id,m.project_id,'agent',m.agent_id)
     AND NOT s.enabled)
 AND ((m.kind='remote' AND NOT r.incompatible AND r.approved_revision=m.remote_revision AND pa.remote_revision=m.remote_revision)
   OR (pa.company_revision=m.company_revision AND v.settings->>'capability'=$8 AND v.settings @> '{"enabled":true}'))
 AND (cardinality($9::text[])=0 OR v.settings->'tools' ?& $9::text[])`,
		target.WorkspaceID, target.ProjectID, client, pin.ID, pub, revision, ceiling, capability, pq.Array(tools))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 || n != int64(len(members)) {
		t.Fatalf("eligible publication members %d/%d: %v", n, len(members), err)
	}
	exec(`INSERT INTO gateway_binding_evidence
 (workspace_id,project_id,access_client_id,binding_id,binding_revision,id,candidate_hash,
 case_versions,policy_snapshot,actor_id,passed,result)
 VALUES ($1,$2,$3,$4,1,$5,$6,'{"fixture":1}',$7,'fixture-tester',true,'{"passed":true}')`,
		pin.ID, "ev_"+suffix, digest, encode(policy))
	exec(`INSERT INTO gateway_binding_decisions
 (workspace_id,project_id,access_client_id,binding_id,binding_revision,evidence_id,actor_id,
 operation_id,expected_revision,action,reason,outcome)
 VALUES ($1,$2,$3,$4,1,$5,'fixture-reviewer',$6,1,'approve_and_enable','business fixture','{"status":"enabled"}')`,
		pin.ID, "ev_"+suffix, suffix)
	exec(`UPDATE gateway_binding_revisions SET status='enabled',is_default=true
 WHERE workspace_id=$1 AND project_id=$2 AND access_client_id=$3 AND binding_id=$4 AND revision=1`, pin.ID)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return pin
}
