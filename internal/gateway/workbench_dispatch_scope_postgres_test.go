package gateway

import (
	"database/sql"
	"testing"
	"time"
)

// Key and assignment setup use Flyway's tables so consumer tests can run
// independently of the management endpoints that own these records.
func seedConsumerKey(t *testing.T, db *sql.DB, scope Scope, lineage string) issuedKey {
	t.Helper()
	id, err := randomID("key-")
	if err != nil {
		t.Fatal(err)
	}
	key, err := newProjectKeyToken()
	if err != nil {
		t.Fatal(err)
	}
	if lineage == "" {
		lineage = id
		releaseExec(t, db, `INSERT INTO gateway_consumers (id,workspace_id,project_id,enabled,actions,targets)
			VALUES ($1,$2,$3,true,'{discover,invoke,read,resume,cancel}','{*}')`, id, scope.WorkspaceID, scope.ProjectID)
	}
	releaseExec(t, db, `INSERT INTO gateway_keys (id,workspace_id,project_id,name,token_hash,created_at,expires_at,lineage_id,
		environment,owner_actor_id,owning_team,consumer_id,supersedes_key_id)
		VALUES ($1,$2,$3,'fixture',$4,clock_timestamp(),clock_timestamp()+interval '1 day',$5,'non_prod','fixture-owner','fixture-team',$5,NULLIF($5,$1))`,
		id, scope.WorkspaceID, scope.ProjectID, tokenHash(key), lineage)
	return issuedKey{Key: ProjectKey{ID: id, LineageID: lineage}, Token: key}
}

func seedConsumerAgent(t *testing.T, db *sql.DB, scope Scope, agentID string) {
	t.Helper()
	releaseExec(t, db, `INSERT INTO gateway_agent_grants (workspace_id,agent_id,enabled,revision,reason)
		VALUES ($1,$2,true,1,'fixture') ON CONFLICT DO NOTHING`, scope.WorkspaceID, agentID)
	releaseExec(t, db, `INSERT INTO gateway_project_agents (workspace_id,project_id,agent_id,provider_id,model_id,allow_project_customization,company_revision)
		SELECT $1,$2,a.id,a.provider_id,a.model_id,false,max(r.revision)
		FROM gateway_company_agents a JOIN gateway_release_revisions r ON r.catalog_agent_id=a.id
		WHERE a.id=$3 GROUP BY a.id`, scope.WorkspaceID, scope.ProjectID, agentID)
}

func seedConsumerModel(t *testing.T, db *sql.DB, workspaceID string, ref ProviderModelRef) {
	t.Helper()
	releaseExec(t, db, `INSERT INTO gateway_providers (id,kind,name,endpoint,enabled,credential,catalog_verified)
		VALUES ($1,'openai_compatible',$1,'https://example.invalid',true,$2,true) ON CONFLICT DO NOTHING`, ref.ProviderID, []byte{1})
	releaseExec(t, db, `INSERT INTO gateway_provider_models (provider_id,model_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, ref.ProviderID, ref.ModelID)
	releaseExec(t, db, `INSERT INTO gateway_provider_grants (workspace_id,provider_id,enabled)
		VALUES ($1,$2,true) ON CONFLICT DO NOTHING`, workspaceID, ref.ProviderID)
}

type consumerFixturePublication map[Scope][]CompanyAgentSnapshot

func (s consumerFixturePublication) catalog(_ *operation, scope Scope) (int64, []workbenchTargetRoute, error) {
	if len(s[scope]) == 0 {
		return 0, nil, errNotFound
	}
	var routes []workbenchTargetRoute
	for _, snapshot := range s[scope] {
		target := WorkbenchTaskTarget{Type: "agent", ID: snapshot.AgentID}
		routes = append(routes, workbenchTargetRoute{WorkbenchTaskTarget: target, Agents: []string{snapshot.AgentID}})
	}
	return 1, routes, nil
}

func (s consumerFixturePublication) resolve(op *operation, scope Scope, target WorkbenchTaskTarget, agent string,
	_ int64, _ time.Time) (WorkbenchAttemptConfiguration, error) {
	for _, snapshot := range s[scope] {
		if target.Type == "agent" && snapshot.AgentID == agent && target.ID == agent {
			project, err := op.project(scope.WorkspaceID, scope.ProjectID)
			if err != nil {
				return WorkbenchAttemptConfiguration{}, err
			}
			snapshot, err = fixtureResourceSnapshot(op, project, snapshot)
			return WorkbenchAttemptConfiguration{PublicationRevision: 1, Target: target, scope: scope, Snapshot: snapshot}, err
		}
	}
	return WorkbenchAttemptConfiguration{}, errNotFound
}

func (consumerFixturePublication) binding(op *operation, scope Scope, snapshot CompanyAgentSnapshot) (workbenchDispatchModel, error) {
	return (workbenchDispatchOwners{}).binding(op, scope, snapshot)
}

func consumerFixtureSnapshot(agent, capability string, requests int64) CompanyAgentSnapshot {
	return CompanyAgentSnapshot{AgentID: agent, Capability: capability, ProviderID: testProvider, ModelID: testModel,
		ModelRoute: routeGateway, ModelRequests: requests, AgentRevision: 1, AssignmentRevision: 1, PolicyVersion: 1,
		Tools: []string{}, Skills: []string{}, Pricing: AgentPricing{Kind: "free"}}
}

func (f fixture) addConsumerAgent(snapshot CompanyAgentSnapshot) {
	f.t.Helper()
	f.want(201, "POST", "/admin/company-agents", testAdmin, "", map[string]any{
		"id": snapshot.AgentID, "name": snapshot.AgentID, "enabled": true, "capability": snapshot.Capability,
		"provider_id": snapshot.ProviderID, "model_id": snapshot.ModelID, "model_route": snapshot.ModelRoute,
		"model_requests": snapshot.ModelRequests, "tools": snapshot.Tools, "harness": snapshot.Harness, "skills": snapshot.Skills,
		"pricing": snapshot.Pricing,
	})
}
