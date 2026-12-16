package gateway

import (
	"database/sql"
	"encoding/json"
	"slices"
	"testing"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

func (f fixture) withResourceHosts(route string, scopes []Scope, nodes ...string) fixture {
	f.resourceHosts = slices.Clone(f.resourceHosts)
	for _, scope := range scopes {
		for _, node := range nodes {
			f.resourceHosts = append(f.resourceHosts, AgentResourcePolicyHostApproval{
				NodeID: node, WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, ModelRoute: route,
				RuntimeCapabilities: []string{agentresources.LayeredLoad},
			})
		}
	}
	return f
}

func (f fixture) adminConfig() AdminConfig {
	return AdminConfig{Identity: testAdminIdentity, AgentResourcePolicyHostApprovals: f.resourceHosts}
}

// Stable project IDs preserve ordering and allow the same ID in different Workspaces.
const (
	fixtureAlpha          = "prj_00000000-0000-4000-8000-000000000101"
	fixtureApp            = "prj_00000000-0000-4000-8000-000000000102"
	fixtureBeta           = "prj_00000000-0000-4000-8000-000000000103"
	fixtureDemo           = "prj_00000000-0000-4000-8000-000000000104"
	fixtureEvaluation     = "prj_00000000-0000-4000-8000-000000000105"
	fixtureGamma          = "prj_00000000-0000-4000-8000-000000000106"
	fixtureNotesProject   = "prj_00000000-0000-4000-8000-000000000107"
	fixtureOps            = "prj_00000000-0000-4000-8000-000000000108"
	fixtureOther          = "prj_00000000-0000-4000-8000-000000000109"
	fixtureOtherProject   = "prj_00000000-0000-4000-8000-000000000110"
	fixtureP              = "prj_00000000-0000-4000-8000-000000000111"
	fixtureP1             = "prj_00000000-0000-4000-8000-000000000112"
	fixtureP2             = "prj_00000000-0000-4000-8000-000000000113"
	fixturePr1            = "prj_00000000-0000-4000-8000-000000000114"
	fixturePrIntake       = "prj_00000000-0000-4000-8000-000000000115"
	fixturePrNotes        = "prj_00000000-0000-4000-8000-000000000116"
	fixturePrOther        = "prj_00000000-0000-4000-8000-000000000117"
	fixturePrPrivate      = "prj_00000000-0000-4000-8000-000000000118"
	fixturePrRecords      = "prj_00000000-0000-4000-8000-000000000119"
	fixturePrUnconfirmed  = "prj_00000000-0000-4000-8000-000000000120"
	fixtureProduction     = "prj_00000000-0000-4000-8000-000000000121"
	fixtureProjectA       = "prj_00000000-0000-4000-8000-000000000122"
	fixtureProjectB       = "prj_00000000-0000-4000-8000-000000000123"
	fixtureProjectC       = "prj_00000000-0000-4000-8000-000000000124"
	fixturePw01Alpha      = "prj_00000000-0000-4000-8000-000000000125"
	fixturePw09Other      = "prj_00000000-0000-4000-8000-000000000126"
	fixturePw09Production = "prj_00000000-0000-4000-8000-000000000127"
	fixturePw09Project    = "prj_00000000-0000-4000-8000-000000000128"
	fixturePw10Project    = "prj_00000000-0000-4000-8000-000000000136"
	fixtureQ              = "prj_00000000-0000-4000-8000-000000000129"
	fixtureQA             = "prj_00000000-0000-4000-8000-000000000130"
	fixtureRouteProject   = "prj_00000000-0000-4000-8000-000000000131"
	fixtureSibling        = "prj_00000000-0000-4000-8000-000000000132"
	fixtureSiblingProject = "prj_00000000-0000-4000-8000-000000000133"
	fixtureStaging        = "prj_00000000-0000-4000-8000-000000000134"
	fixtureMissing        = "prj_00000000-0000-4000-8000-000000000137"
	fixtureWork           = "prj_00000000-0000-4000-8000-000000000135"
)

// seedScope creates a Workspace and a Project directly in the database for
// fixtures that need a scope without going through the admin API.
func seedScope(t testing.TB, db *sql.DB, workspaceID, projectID string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO gateway_workspaces (id,name) VALUES ($1,$1) ON CONFLICT DO NOTHING`, workspaceID); err != nil {
		t.Fatal(err)
	}
	if projectID == "" {
		return
	}
	seedFixtureProject(t, db, workspaceID, projectID, "", Policy{}, Policy{})
}

func seedFixtureProject(t testing.TB, db *sql.DB, workspaceID, projectID, background string, policy, limits Policy) {
	t.Helper()
	if err := normalizePolicy(&limits); err != nil {
		t.Fatal(err)
	}
	if err := normalizePolicy(&policy); err != nil {
		t.Fatal(err)
	}
	if policy.RateLimitRPS != nil || !policy.within(limits) {
		t.Fatal("invalid fixture project policy")
	}
	rawPolicy, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	rawLimits, err := json.Marshal(limits)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`WITH project AS (
 INSERT INTO gateway_projects (workspace_id,id,name,background,policy_version,limits,policy,rps_limit)
 VALUES ($1,$2,$2,$3,1,$4,$5,$6)
 RETURNING workspace_id,id,policy_version,limits,policy
 )
 INSERT INTO gateway_policy_versions (workspace_id,project_id,version,limits,policy)
 SELECT workspace_id,id,policy_version,limits,policy FROM project`, workspaceID, projectID, background, rawLimits, rawPolicy, projectRateLimit(limits))
	if err != nil {
		t.Fatal(err)
	}
}

func (f fixture) revokeFixtureAction(db *sql.DB, actor, action string, scope Scope) {
	f.t.Helper()
	releaseExec(f.t, db, `INSERT INTO gateway_admin_actors (id,issuer,subject) VALUES ($1,'fixture',$1)
		ON CONFLICT (id) DO NOTHING`, actor)
	f.want(204, "PUT", "/admin/actors/"+actor+"/grant-revocations", testAdmin, "", map[string]any{
		"permission": action, "scope": scope, "revoked": true, "reason": "Fixture action revocation",
	})
}

func (f fixture) externalProvider(workspace, id string, models ...string) {
	f.t.Helper()
	path := providerAdminPath + "/" + id
	f.want(200, "PUT", path, testAdmin, "", map[string]any{
		"kind": providerManager, "name": id, "connection_mode": "outbound", "enabled": true, "expected_version": 0,
	})
	credential := unpack[ProviderCredential](f.t, f.want(201, "POST", path+"/credentials", testAdmin, "", nil))
	client := outboundClient{t: f.t, f: f, id: id, token: credential.Token}
	if got := client.open(1, 1, 0, models...); got.code != 200 {
		f.t.Fatalf("open fixture Provider session: HTTP %d", got.code)
	}
	f.grantProvider(workspace, id)
}

// seedScopedTask records task history for tests that only read accounting or projections.
func seedScopedTask(t *testing.T, db *sql.DB, key ProjectKey, task Task) {
	t.Helper()
	releaseExec(t, db, `INSERT INTO gateway_tasks
		(id,workspace_id,project_id,key_id,key_lineage_id,user_id,capability,tools,model_id,model_requests,input,background,
		policy_version,status,reason_code,result_ref,idempotency_key,request_hash,created_at,updated_at)
		VALUES ($1,$2,$3,$4,$5,'fixture-user','work','{}','',0,$6,'',1,$7,$8,$9,$1,$6,$10,$10)`,
		task.ID, key.WorkspaceID, key.ProjectID, key.ID, key.LineageID, []byte("{}"),
		task.Status, task.ReasonCode, task.ResultRef, task.CreatedAt)
}

// seedAgentTask starts at task persistence for tests of scheduling and accounting.
func seedAgentTask(t *testing.T, g *Gateway, key ProjectKey, snapshot CompanyAgentSnapshot, idempKey string) (string, error) {
	t.Helper()
	workspaceID, projectID := key.WorkspaceID, key.ProjectID
	ctx := t.Context()
	a := principal{Identity: Identity{WorkspaceID: workspaceID, ProjectID: projectID}, keyID: key.ID, keyLineageID: key.LineageID}
	err := g.db.QueryRowContext(ctx, `SELECT c.id,c.access_client_id,`+effectiveActions+`,`+effectiveTargets+`
 FROM gateway_consumers c `+activeClientJoin+` JOIN gateway_keys k ON (k.workspace_id,k.lineage_id)=(c.workspace_id,c.lineage_id)
 JOIN gateway_key_lineages l ON (l.workspace_id,l.lineage_id)=(c.workspace_id,c.lineage_id)
 WHERE c.workspace_id=$1 AND c.project_id=$2 AND c.lineage_id=$3 AND k.id=$4 AND c.enabled
 AND l.suspended_at IS NULL AND l.revoked_at IS NULL AND k.revoked_at IS NULL AND k.expires_at>now()
 AND (k.revoke_after IS NULL OR k.revoke_after>now())`, workspaceID, projectID, key.LineageID, key.ID).Scan(&a.consumerID, &a.accessClientID, pq.Array(&a.consumerActions), pq.Array(&a.consumerTargets))
	if err != nil {
		return "", err
	}
	releaseExec(t, g.db, `INSERT INTO gateway_principals VALUES($1,$2,$3,'alice','service','service',$3) ON CONFLICT DO NOTHING`, workspaceID, projectID, a.consumerID)
	if err = g.db.QueryRow(`SELECT id FROM gateway_principals WHERE workspace_id=$1 AND project_id=$2 AND consumer_id=$3 AND kind='service'`, workspaceID, projectID, a.consumerID).Scan(&a.principalID); err != nil {
		return "", err
	}
	a.UserID = a.principalID
	snapshot = prepareSeedAgent(t, g, a, snapshot)
	tx, now, err := g.transaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{
		ctx: ctx, tx: tx, now: now, gateway: g,
		actor: a,
		event: AuditEvent{At: now, ProjectID: projectID, WorkspaceID: workspaceID, UserID: a.UserID},
	}
	id, err := insertFixtureTask(&op, snapshot, idempKey, json.RawMessage(`{"text":"fixture"}`))
	if err != nil {
		return "", err
	}
	return id, tx.Commit()
}

func insertFixtureTask(op *operation, snapshot CompanyAgentSnapshot, key string, input json.RawMessage) (string, error) {
	p, err := op.project(op.actor.WorkspaceID, op.actor.ProjectID)
	if err != nil {
		return "", err
	}
	id, err := randomID("task-")
	if err != nil {
		return "", err
	}
	if err = op.insertTask(id, p, snapshot, input, op.actor.keyID, key, jsonHash(key), nil); err != nil {
		return "", err
	}
	return id, bindFixtureTask(op, id, WorkbenchTarget{"agent", snapshot.AgentID}, snapshot.AssignmentRevision)
}

// Use the production resolver for fixtures that supply their own publication or Agent revision.
func fixtureResourceSnapshot(op *operation, p Project, snapshot CompanyAgentSnapshot) (CompanyAgentSnapshot, error) {
	assignment := WorkspaceAgentAssignment{
		WorkspaceID: p.WorkspaceID, ProjectID: p.ID, AgentID: snapshot.AgentID, Revision: snapshot.AssignmentRevision,
		AllowProjectCustomization: snapshot.DomainInstructions != "",
		ResourceDelegation:        &agentresources.Delegation{WriteDomainInstructions: snapshot.DomainInstructions != ""},
		Customization:             AgentCustomization{DomainInstructions: snapshot.DomainInstructions},
		Agent: CompanyAgent{ID: snapshot.AgentID, Revision: snapshot.AgentRevision, companyAgentConfig: companyAgentConfig{
			Capability: snapshot.Capability, Tools: snapshot.Tools, Harness: snapshot.Harness, Skills: snapshot.Skills,
		}},
	}
	resolved, err := op.snapshotCompanyAgent(p, assignment)
	if err != nil {
		return CompanyAgentSnapshot{}, err
	}
	snapshot.PolicyVersion = p.PolicyVersion
	snapshot.Resources, snapshot.ResourcePolicy, snapshot.Tools = resolved.Resources, resolved.ResourcePolicy, resolved.Tools
	return snapshot, nil
}
