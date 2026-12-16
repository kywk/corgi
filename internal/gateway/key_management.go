package gateway

import (
	"encoding/json"
	"slices"
	"strconv"
	"time"
)

type ProjectKey struct {
	AccessClient string     `json:"accessClient"`
	ID           string     `json:"id"`
	LineageID    string     `json:"lineageId"`
	WorkspaceID  string     `json:"workspaceId"`
	ProjectID    string     `json:"-"`
	Name         string     `json:"name"`
	CreatedAt    time.Time  `json:"createdAt"`
	ExpiresAt    *time.Time `json:"expiresAt"`
	RevokedAt    *time.Time `json:"revokedAt"`
	LastUsedAt   *time.Time `json:"lastUsedAt"`

	SupersedesKeyID *string    `json:"supersedesKeyId"`
	RevokeAfter     *time.Time `json:"revokeAfter"`
	TokenMask       string     `json:"maskedKey"`
	Grants          []keyGrant `json:"grants"`
	Revision        int64      `json:"revision"`
	keyMetadata
	keyGovernanceProjection
	suspendedAt *time.Time
}

const keyListAction = workbenchKeyIssue + " or " + workbenchSettingsRead
const workspaceKeys = "/v1/admin/workspaces/{workspace_id}/api-keys"
const workspaceKey = workspaceKeys + "/{lineage}"

func (g *Gateway) workspaceKeyRoutes() {
	g.route("GET "+workspaceKeys, keyListAction, "", listKeys)
	g.route("GET "+workspaceKey, workbenchKeyIssue, "", getKey)
	g.route("POST "+workspaceKeys, workbenchKeyIssue, "key.issue", issueKey)
	g.route("PATCH "+workspaceKey, workbenchKeyIssue, "key.metadata.update", updateKeyMetadata)
	g.route("POST "+workspaceKey+"/rotate", workbenchKeyIssue, "key.rotate", rotateKey)
	g.route("POST "+workspaceKey+"/revoke", workbenchKeyIssue, "key.revoke", revokeKey)
	g.route("POST "+workspaceKey+"/suspend", workbenchKeySuspend, workbenchKeySuspend, suspendKey)
	g.route("POST "+workspaceKey+"/resume", workbenchKeySuspend, "key.resume", resumeKey)
	g.keyReviewRoutes()
	g.keyRequestRoutes()
	g.keyLeakRoutes()
}

// Scope and revision are locked before any grant or credential changes.
func (op *operation) keyWorkspace(action string, revision *int64) (string, error) {
	if !op.namedReleaseActor() {
		return "", errForbidden
	}
	w := op.request.PathValue("workspace_id")
	if err := op.authorizeScope(action, w, ""); err != nil {
		return "", err
	}
	op.event.WorkspaceID = w
	var current int64
	var status string
	lock := " FOR SHARE"
	if op.request.Method != "GET" && op.request.Method != "HEAD" {
		lock = " FOR UPDATE"
	}
	if err := op.row("SELECT availability_revision,status FROM gateway_workspaces WHERE id=$1"+lock, w).Scan(&current, &status); err != nil {
		return "", missing(err)
	}
	if op.request.Method != "GET" && op.request.Method != "HEAD" {
		if status != "active" {
			return "", errState
		}
		if revision == nil {
			return "", invalid("revision is required")
		}
		if current != *revision {
			return "", &apiError{409, "revision_conflict", "Workspace revision changed"}
		}
	}
	op.event.Revision = current
	return w, nil
}

func (op *operation) bumpKeyRevision(w string) error {
	var next int64
	if err := op.row("UPDATE gateway_workspaces SET availability_revision=availability_revision+1 WHERE id=$1 RETURNING availability_revision", w).Scan(&next); err != nil {
		return err
	}
	op.event.PreviousRevision = next - 1
	op.event.Revision = next
	return nil
}

// A lineage has one head, even while earlier credentials remain valid.
const keySelect = `SELECT k.id,l.lineage_id,l.access_client_id,l.workspace_id,l.name,k.created_at,k.expires_at,l.revoked_at,
 (SELECT max(u.last_used_at) FROM gateway_keys u WHERE (u.workspace_id,u.lineage_id)=(l.workspace_id,l.lineage_id)),
 k.supersedes_key_id,k.revoke_after,l.environment,l.owner_actor_id,l.owning_team,l.description,
 l.suspended_at,l.suspended_reason,l.rate_limit_rps,l.max_concurrency,l.handover_state,k.token_mask,w.availability_revision,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('projectId',c.project_id,'enabled',c.enabled,'actions',c.actions,'targets',c.targets,'createSubproject',c.create_subproject) ORDER BY c.project_id)
 FROM gateway_consumers c WHERE c.workspace_id=l.workspace_id AND c.lineage_id=l.lineage_id AND (c.enabled OR cardinality(c.actions)>0 OR cardinality(c.targets)>0)),'[]')
 FROM gateway_key_lineages l JOIN gateway_workspaces w ON w.id=l.workspace_id
 JOIN gateway_keys k ON (k.workspace_id,k.lineage_id)=(l.workspace_id,l.lineage_id)
 WHERE k.revoke_after IS NULL `

func (op *operation) scanKey(row scanner) (ProjectKey, error) {
	var k ProjectKey
	var grants []byte
	err := row.Scan(&k.ID, &k.LineageID, &k.AccessClient, &k.WorkspaceID, &k.Name, &k.CreatedAt, &k.ExpiresAt, &k.RevokedAt, &k.LastUsedAt, &k.SupersedesKeyID, &k.RevokeAfter,
		&k.Environment, &k.OwnerActorID, &k.OwningTeam, &k.Description, &k.suspendedAt, &k.SuspendedReason, &k.RateLimitRPS, &k.MaxConcurrency, &k.HandoverState, &k.TokenMask, &k.Revision, &grants)
	if err != nil {
		return k, missing(err)
	}
	asUTC(&k.CreatedAt)
	asUTC(k.ExpiresAt)
	asUTC(k.RevokedAt)
	asUTC(k.LastUsedAt)
	k.projectGovernance(op.now)
	return k, json.Unmarshal(grants, &k.Grants)
}

func (op *operation) lineage(w, id string) (ProjectKey, error) {
	return op.scanKey(op.row(keySelect+" AND l.workspace_id=$1 AND l.lineage_id=$2", w, id))
}

// A Workspace permission may have narrower project revocations. A single
// lineage mutation affects all of its grants, including grants omitted by PATCH.
func (op *operation) coversGrants(action, w string, grants []keyGrant) bool {
	actions := Gate(action).actions()
	return !slices.ContainsFunc(grants, func(g keyGrant) bool {
		return op.revokedAction(actions, Scope{WorkspaceID: w, ProjectID: g.ProjectID})
	})
}

func (op *operation) manageKey(action string, rev *int64) (ProjectKey, error) {
	w, err := op.keyWorkspace(action, rev)
	if err != nil {
		return ProjectKey{}, err
	}
	k, err := op.lineage(w, op.request.PathValue("lineage"))
	if err == nil && !op.coversGrants(action, w, k.Grants) {
		return ProjectKey{}, errNotFound
	}
	op.event.CredentialID = k.ID
	op.event.ResourceID = k.LineageID
	return k, err
}

func listKeys(op *operation) (reply, error) {
	w, err := op.keyWorkspace(keyListAction, nil)
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(keySelect+" AND l.workspace_id=$1 ORDER BY l.created_at,l.lineage_id", w)
	if err != nil {
		return reply{}, err
	}
	keys, err := collect(rows, op.scanKey)
	if err != nil {
		return reply{}, err
	}
	keys = slices.DeleteFunc(keys, func(k ProjectKey) bool { return !op.coversGrants(keyListAction, w, k.Grants) })
	// A management assignment in another Workspace must not unmask this list.
	if len(op.assignmentsFor([]string{workbenchKeyIssue}, Scope{WorkspaceID: w})) == 0 {
		items := make([]map[string]any, len(keys))
		for i, k := range keys {
			grants := make([]map[string]any, len(k.Grants))
			for j, g := range k.Grants {
				grants[j] = map[string]any{"projectId": g.ProjectID, "enabled": g.Enabled, "actions": []string{}, "targets": []string{}}
			}
			// The UI needs a row identity only within this response.
			items[i] = map[string]any{
				"id": "row-" + strconv.Itoa(i+1), "workspaceId": w, "name": k.Name, "environment": k.Environment,
				"status": k.Status, "createdAt": k.CreatedAt, "expiresAt": k.ExpiresAt, "lastUsedAt": k.LastUsedAt,
				"revokedAt": k.RevokedAt, "grants": grants,
			}
		}
		return respond(200, map[string]any{"items": items, "revision": op.event.Revision}), nil
	}
	return respond(200, map[string]any{"items": keys, "revision": op.event.Revision}), nil
}

func getKey(op *operation) (reply, error) {
	k, err := op.manageKey(workbenchKeyIssue, nil)
	return respond(200, k), err
}

func (op *operation) keyResult(k ProjectKey) (reply, error) {
	if err := op.bumpKeyRevision(k.WorkspaceID); err != nil {
		return reply{}, err
	}
	updated, err := op.lineage(k.WorkspaceID, k.LineageID)
	return respond(200, updated), err
}

func (op *operation) saveKey(k ProjectKey, expiry *time.Time) (reply, error) {
	if k.Environment == keyEnvironmentNonProd {
		settings, err := op.loadGovernanceSettings()
		if err != nil {
			return reply{}, err
		}
		latest, err := governanceDeadline(op.now, settings.NonProdMaxDays)
		if err != nil {
			return reply{}, err
		}
		if expiry == nil {
			expiry = &latest
		} else if expiry.Truncate(time.Microsecond).After(latest) {
			return reply{}, invalid("expiresAt exceeds non-production lifetime")
		}
	}
	until, err := credentialExpiry(op.now, expiry)
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("key-")
	if err != nil {
		return reply{}, err
	}
	if k.LineageID == "" {
		if err := op.validateGrants(&k, true); err != nil {
			return reply{}, err
		}
		if k.AccessClient == "" {
			k.AccessClient, err = op.createCredentialClient(k.WorkspaceID, k.Name, k.Grants)
			if err != nil {
				return reply{}, err
			}
		}
		k.LineageID, err = randomID("lineage-")
		if err != nil {
			return reply{}, err
		}
		_, err = op.exec(`INSERT INTO gateway_key_lineages(workspace_id,lineage_id,name,created_at,environment,owner_actor_id,owning_team,description,rate_limit_rps,max_concurrency,access_client_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, k.WorkspaceID, k.LineageID, k.Name, op.now, k.Environment, k.OwnerActorID, k.OwningTeam, k.Description, k.RateLimitRPS, k.MaxConcurrency, k.AccessClient)
		if err != nil {
			return reply{}, err
		}
		if err := op.replaceGrants(k); err != nil {
			return reply{}, err
		}
	} else if err := op.checkClientGrants(workbenchKeyIssue, k.WorkspaceID, k.AccessClient, k.Grants, true); err != nil {
		return reply{}, err
	}
	token, err := workspaceToken(k.Environment)
	if err != nil {
		return reply{}, err
	}
	mask := token[:len(projectKeyPrefix)] + "…" + token[len(token)-6:]
	_, err = op.exec(`INSERT INTO gateway_keys(id,workspace_id,lineage_id,token_hash,token_mask,created_at,expires_at,supersedes_key_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, k.WorkspaceID, k.LineageID, tokenHash(token), mask, op.now, until, k.SupersedesKeyID)
	if err != nil {
		return reply{}, err
	}
	op.event.CredentialID = id
	op.event.ResourceID = k.LineageID
	out, err := op.keyResult(k)
	if err != nil {
		return reply{}, err
	}
	out = respond(201, map[string]any{"key": out.body, "token": token})

	return out, nil
}
