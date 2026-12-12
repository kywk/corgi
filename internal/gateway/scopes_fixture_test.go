package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"testing"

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
	if _, err := db.Exec(`INSERT INTO gateway_projects (workspace_id,id,name,background,policy_version,limits,policy)
		VALUES ($1,$2,$2,'',1,'{}','{}') ON CONFLICT DO NOTHING`, workspaceID, projectID); err != nil {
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
	ctx := context.Background()
	tx, now, err := g.transaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{
		ctx: ctx, tx: tx, now: now, gateway: g,
		actor: principal{
			Identity:      Identity{WorkspaceID: workspaceID, ProjectID: projectID, UserID: "alice"},
			AdminIdentity: AdminIdentity{Actor: Actor{Kind: "consumer", ID: "alice"}},
			keyID:         key.ID, keyLineageID: key.LineageID,
		},
		event: AuditEvent{At: now, ProjectID: projectID, WorkspaceID: workspaceID, UserID: "alice"},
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
	snapshot, err = fixtureResourceSnapshot(op, p, snapshot)
	if err != nil {
		return "", err
	}
	id, err := randomID("task-")
	if err != nil {
		return "", err
	}
	return id, op.insertTask(id, p, snapshot, input, op.actor.keyID, key, jsonHash(key), nil)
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
