package gateway

import (
	"encoding/json"
	"time"
)

type Policy struct {
	Capabilities       []string `json:"capabilities"`
	Tools              []string `json:"tools"`
	ResourcePools      []string `json:"resource_pools"`
	ModelIDs           []string `json:"model_ids"`
	MaxConcurrency     int      `json:"max_concurrency"`
	ModelRequestBudget int64    `json:"model_request_budget"`
	RateLimitRPS       *int64   `json:"rate_limit_rps,omitempty"`
}

type Project struct {
	WorkspaceID           string    `json:"workspace_id"`
	ID                    string    `json:"id"`
	Name                  string    `json:"name"`
	Background            string    `json:"background"`
	PolicyVersion         int64     `json:"policy_version"`
	Limits                Policy    `json:"limits"`
	Policy                Policy    `json:"policy"`
	ModelRequestsUsed     int64     `json:"model_requests_used"`
	ModelRequestsReserved int64     `json:"model_requests_reserved"`
	CreatedAt             time.Time `json:"created_at"`
	projectStatusFields
}

type Workspace struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
}

type ProjectKey struct {
	ID          string     `json:"id"`
	LineageID   string     `json:"lineage_id"`
	WorkspaceID string     `json:"workspace_id"`
	ProjectID   string     `json:"project_id"`
	Name        string     `json:"name"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   *time.Time `json:"expires_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`

	SupersedesKeyID *string    `json:"supersedes_key_id"`
	RevokeAfter     *time.Time `json:"revoke_after"`
	keyMetadata
	keyGovernanceProjection
	suspendedAt *time.Time
}

func (g *Gateway) projectRoutes() {
	g.scopeRoutes()
	const project = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}"
	g.route("PUT "+project+"/status", workbenchProjectWrite, "project.status.update", setProjectStatus)
	g.route("PUT "+project+"/policy", workbenchProjectWrite, "policy.update", updatePolicy)
	g.route("GET "+project+"/consumers", workbenchKeyIssue, "", getConsumers)
	g.route("GET "+project+"/consumers/{consumer_id}", workbenchKeyIssue, "", getConsumers)
	g.route("PUT "+project+"/consumers/{consumer_id}", workbenchKeyIssue, "consumer.update", putConsumer)
	g.route("GET "+project+"/keys", workbenchKeyIssue, "", listKeys)
	g.route("POST "+project+"/keys", workbenchKeyIssue, "key.issue", issueKey)
	g.route("PATCH "+project+"/keys/{key_id}", workbenchKeyIssue, "key.metadata.update", updateKeyMetadata)
	g.route("POST "+project+"/keys/{key_id}/rotate", workbenchKeyIssue, "key.rotate", rotateKey)
	g.route("DELETE "+project+"/keys/{key_id}", workbenchKeyIssue, "key.revoke", revokeKey)
	g.keySuspensionRoutes()
	g.keyReviewRoutes()
	g.keyRequestRoutes()
	g.keyLeakRoutes()
	g.route("GET /v1/admin/audit", workbenchAuditRead, "", listAudit)
	g.governanceSettingsRoutes()
}

func normalizePolicy(p *Policy) error {
	if p.MaxConcurrency < 0 || p.ModelRequestBudget < 0 || projectRateLimit(*p) < 0 {
		return invalid("Policy quotas must be non-negative")
	}
	for _, values := range []*[]string{&p.Capabilities, &p.Tools, &p.ResourcePools, &p.ModelIDs} {
		normalized, err := ids(*values)
		if err != nil {
			return err
		}
		*values = normalized
	}
	return nil
}

func (p Policy) within(ceiling Policy) bool {
	return subset(p.Capabilities, ceiling.Capabilities) &&
		subset(p.Tools, ceiling.Tools) && subset(p.ResourcePools, ceiling.ResourcePools) &&
		subset(p.ModelIDs, ceiling.ModelIDs) && p.MaxConcurrency <= ceiling.MaxConcurrency &&
		p.ModelRequestBudget <= ceiling.ModelRequestBudget
}

func updatePolicy(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchProjectWrite)
	if err != nil {
		return reply{}, err
	}
	if err := p.checkWritable(); err != nil {
		return reply{}, err
	}
	var body struct {
		ExpectedVersion int64   `json:"expected_version"`
		Policy          *Policy `json:"policy"`
		Limits          *Policy `json:"limits"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.ExpectedVersion <= 0 || body.Policy == nil {
		return reply{}, invalid("expected_version and policy are required")
	}
	if body.Policy.RateLimitRPS != nil {
		return reply{}, invalid("rate_limit_rps belongs to Project limits")
	}
	if body.ExpectedVersion != p.PolicyVersion {
		return reply{}, errVersion
	}
	if body.Limits != nil {
		if err := op.authorizeScope(workbenchPlatformPolicyWrite, p.WorkspaceID, p.ID); err != nil {
			return reply{}, err
		}
		if body.Limits.RateLimitRPS == nil {
			body.Limits.RateLimitRPS = p.Limits.RateLimitRPS
		}
		p.Limits = *body.Limits
	}
	p.Policy = *body.Policy
	if err := normalizePolicy(&p.Policy); err != nil {
		return reply{}, err
	}
	if err := normalizePolicy(&p.Limits); err != nil {
		return reply{}, err
	}
	if !p.Policy.within(p.Limits) {
		return reply{}, errPolicy
	}
	p.PolicyVersion++
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	if _, err := op.exec(`UPDATE gateway_projects SET policy_version=$3,limits=$4,policy=$5,rps_limit=$6 WHERE workspace_id=$1 AND id=$2`,
		p.WorkspaceID, p.ID, p.PolicyVersion, limits, policy, projectRateLimit(p.Limits)); err != nil {
		return reply{}, err
	}
	op.event.PolicyVersion = p.PolicyVersion
	if err := op.recordPolicy(p); err != nil {
		return reply{}, err
	}
	return respond(200, p), op.expire()
}

// workspace verifies the caller's Workspace and loads the Project fixed by its identity.
func (op *operation) workspace(id string, _ bool) (Project, error) {
	if op.actor.WorkspaceID != id {
		return Project{}, errNotFound
	}
	p, err := op.project(op.actor.WorkspaceID, op.actor.ProjectID)
	if err != nil {
		return p, err
	}
	op.event.WorkspaceID, op.event.ProjectID, op.event.PolicyVersion = p.WorkspaceID, p.ID, p.PolicyVersion
	return p, nil
}

const keyFields = `id,lineage_id,workspace_id,project_id,name,created_at,expires_at,revoked_at,last_used_at,supersedes_key_id,revoke_after` + keyMetadataFields + `,suspended_at,suspended_reason,rate_limit_rps,max_concurrency,handover_state`

func scanKey(row scanner) (ProjectKey, error) {
	var k ProjectKey
	err := row.Scan(&k.ID, &k.LineageID, &k.WorkspaceID, &k.ProjectID, &k.Name,
		&k.CreatedAt, &k.ExpiresAt, &k.RevokedAt, &k.LastUsedAt, &k.SupersedesKeyID, &k.RevokeAfter,
		&k.Environment, &k.OwnerActorID, &k.OwningTeam, &k.Description, &k.suspendedAt, &k.SuspendedReason,
		&k.RateLimitRPS, &k.MaxConcurrency, &k.HandoverState)
	asUTC(&k.CreatedAt)
	asUTC(k.ExpiresAt)
	asUTC(k.RevokedAt)
	asUTC(k.LastUsedAt)
	asUTC(k.RevokeAfter)
	return k, missing(err)
}

func listKeys(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchKeyIssue)
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows("SELECT "+keyFields+" FROM gateway_keys WHERE workspace_id=$1 AND project_id=$2 ORDER BY created_at,id",
		p.WorkspaceID, p.ID)
	if err != nil {
		return reply{}, err
	}
	keys, err := collect(rows, op.scanKey)
	return respond(200, map[string][]ProjectKey{"keys": keys}), err
}

func issueKey(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchKeyIssue)
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Name      string     `json:"name"`
		ExpiresAt *time.Time `json:"expires_at"`
		keyMetadataInput
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validLabel(body.Name, 256) {
		return reply{}, invalid("Invalid key name")
	}
	return op.issueKeyWithMetadata(p, ProjectKey{Name: body.Name}, body.keyMetadataInput, body.ExpiresAt)
}

func (op *operation) manageKey(action string) (Project, ProjectKey, error) {
	p, err := op.pathProject(action)
	if err != nil {
		return p, ProjectKey{}, err
	}
	key, err := op.scanKey(op.row("SELECT "+keyFields+" FROM gateway_keys WHERE workspace_id=$1 AND project_id=$2 AND id=$3",
		p.WorkspaceID, p.ID, op.request.PathValue("key_id")))
	if err == nil {
		err = p.checkWritable()
	}
	if err == nil {
		op.event.CredentialID = key.ID
	}
	return p, key, err
}

func (op *operation) saveKey(p Project, key ProjectKey, expiry *time.Time) (reply, error) {
	if err := p.checkWritable(); err != nil {
		return reply{}, err
	}
	expiresAt, err := credentialExpiry(op.now, expiry)
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("key-")
	if err != nil {
		return reply{}, err
	}
	if key.LineageID == "" {
		key.LineageID = id
		// Each approved service key family owns a distinct consumer. Rotation
		// must never re-enable it or widen the permissions set by an admin.
		if _, err := op.exec(`INSERT INTO gateway_consumers
			(id,workspace_id,project_id,enabled,actions,targets,created_at)
			VALUES ($1,$2,$3,true,'{discover,invoke,read,resume,cancel}','{*}',$4)`,
			id, p.WorkspaceID, p.ID, op.now); err != nil {
			return reply{}, err
		}
	}
	key.WorkspaceID = p.WorkspaceID
	key.ProjectID = p.ID
	token, err := newProjectKeyToken()
	if err != nil {
		return reply{}, err
	}
	key, err = op.scanKey(op.row(`INSERT INTO gateway_keys (id,workspace_id,project_id,name,token_hash,created_at,expires_at,lineage_id,supersedes_key_id,
		environment,owner_actor_id,owning_team,description,rate_limit_rps,max_concurrency,consumer_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$8) RETURNING `+keyFields,
		id, key.WorkspaceID, key.ProjectID, key.Name, tokenHash(token), op.now, expiresAt, key.LineageID, key.SupersedesKeyID,
		key.Environment, key.OwnerActorID, key.OwningTeam, key.Description, key.RateLimitRPS, key.MaxConcurrency))
	if err != nil {
		return reply{}, err
	}
	op.event.CredentialID = key.ID
	return respond(201, struct {
		Key   ProjectKey `json:"key"`
		Token string     `json:"token"`
	}{key, token}), nil
}

func revokeKey(op *operation) (reply, error) {
	_, key, err := op.manageKey(workbenchKeyIssue)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.revokeProjectKey(key, "revoked"); err != nil {
		return reply{}, err
	}
	op.event.CredentialID, op.event.ReasonCode = key.ID, "revoked"
	return respond(204, nil), op.expire()
}

func nilID(id string) any {
	if id == "" {
		return nil
	}
	return id
}
