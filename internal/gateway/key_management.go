package gateway

import "time"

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

func (g *Gateway) workspaceKeyRoutes() {
	const project = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}"
	g.route("GET "+project+"/keys", workbenchKeyIssue, "", listKeys)
	g.route("POST "+project+"/keys", workbenchKeyIssue, "key.issue", issueKey)
	g.route("PATCH "+project+"/keys/{key_id}", workbenchKeyIssue, "key.metadata.update", updateKeyMetadata)
	g.route("POST "+project+"/keys/{key_id}/rotate", workbenchKeyIssue, "key.rotate", rotateKey)
	g.route("DELETE "+project+"/keys/{key_id}", workbenchKeyIssue, "key.revoke", revokeKey)
	g.keySuspensionRoutes()
	g.keyReviewRoutes()
	g.keyRequestRoutes()
	g.keyLeakRoutes()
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
