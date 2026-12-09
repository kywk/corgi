package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/lib/pq"
)

const (
	keyHandoverNone             = "none"
	keyHandoverPending          = "pending"
	keyHandoverSuspendedPending = "suspended_pending"
	keyHandoverAbandoned        = "handover_abandoned"
)

type actorOffboarding struct {
	RevokedSessions    int64 `json:"revoked_sessions"`
	RevokedAssignments int64 `json:"revoked_assignments"`
	HandoverKeys       int   `json:"handover_keys"`
}

func (g *Gateway) keyHandoverRoutes() {
	g.route("POST /v1/admin/actors/{actor_id}/offboard", RolePlatformAdmin, "auth.offboard", offboardActor)
	g.route("POST /v1/admin/projects/{project_id}/keys/{key_id}/claim", RoleProjectAdmin, "key.claim", claimProjectKey,
		workbenchWorkspaceRoute(workbenchKeyIssue, RoleProjectAdmin))
}

func offboardActor(op *operation) (reply, error) {
	actorID := op.request.PathValue("actor_id")
	if !validID(actorID) {
		return reply{}, invalid("Invalid actor_id")
	}
	reason, err := keySuspensionReason(op.request)
	if err != nil {
		return reply{}, err
	}
	op.event.TargetActorID = actorID
	var result actorOffboarding
	// The Gateway transaction serializes offboarding across instances. Store
	// the first result with the state changes so retries can return it as-is.
	err = op.row(`SELECT revoked_sessions,revoked_assignments,handover_keys
		FROM gateway_actor_offboardings WHERE actor_id=$1`, actorID).
		Scan(&result.RevokedSessions, &result.RevokedAssignments, &result.HandoverKeys)
	if err == nil {
		op.event.Action = ""
		return respond(http.StatusOK, result), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	var known bool
	if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_admin_actors WHERE id=$1)
		OR EXISTS (SELECT 1 FROM gateway_bootstrap_credentials WHERE actor_id=$1)
		OR EXISTS (SELECT 1 FROM gateway_keys WHERE owner_actor_id=$1)`, actorID).Scan(&known); err != nil {
		return reply{}, err
	}
	if !known {
		return reply{}, errNotFound
	}

	groups, err := op.revokeOffboardSessions(actorID, &result)
	if err != nil {
		return reply{}, err
	}
	result.RevokedAssignments, err = op.revokeOffboardAssignments(actorID, groups)
	if err != nil {
		return reply{}, err
	}
	result.HandoverKeys, err = op.markKeyHandovers(actorID)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_actor_offboardings (actor_id,revoked_sessions,revoked_assignments,handover_keys)
		VALUES ($1,$2,$3,$4)`, actorID, result.RevokedSessions, result.RevokedAssignments, result.HandoverKeys); err != nil {
		return reply{}, err
	}
	op.event.ReasonCode, op.event.Reason = "offboarded", reason
	return respond(http.StatusOK, result), nil
}

func (op *operation) revokeOffboardSessions(actorID string, result *actorOffboarding) ([]string, error) {
	var clientID string
	if op.gateway.oidc != nil {
		clientID = op.gateway.oidc.oauth.ClientID
	}
	// Older sessions may still carry a v1 group grant that is absent from
	// the latest Workbench group observation.
	var groups []string
	err := op.row(`WITH revoked AS (
		DELETE FROM gateway_sessions WHERE actor_id=$1 RETURNING approved_groups,oidc_client_id
	)
	SELECT count(*),ARRAY(SELECT DISTINCT unnest(approved_groups) FROM revoked WHERE oidc_client_id=$2)
	FROM revoked`, actorID, clientID).Scan(&result.RevokedSessions, pq.Array(&groups))
	return groups, err
}

func (op *operation) revokeOffboardAssignments(actorID string, groups []string) (int64, error) {
	var count int64
	// Revoke direct assignments and only this actor's membership in shared
	// group assignments. Bump Workbench revisions as the individual APIs do.
	err := op.row(`WITH direct AS (
		UPDATE gateway_workbench_role_assignments SET revoked_at=$2,revision=revision+1
		WHERE actor_id=$1 AND revoked_at IS NULL RETURNING id
	), group_revocations AS (
		INSERT INTO gateway_workbench_assignment_revocations (assignment_id,actor_id)
		SELECT a.id,u.id FROM gateway_admin_actors u JOIN gateway_workbench_role_assignments a
		ON a.issuer=u.issuer AND a.group_id=ANY(u.workbench_groups)
		WHERE u.id=$1 AND a.revoked_at IS NULL ON CONFLICT DO NOTHING RETURNING assignment_id
	), revised AS (
		UPDATE gateway_workbench_role_assignments a SET revision=a.revision+1
		FROM group_revocations r WHERE a.id=r.assignment_id RETURNING a.id
	)
	SELECT (SELECT count(*) FROM direct)+(SELECT count(*) FROM revised)`, actorID, op.now).Scan(&count)
	if err != nil || op.gateway.oidc == nil {
		return count, err
	}
	var currentGroups []string
	err = op.row(`SELECT workbench_groups FROM gateway_admin_actors WHERE id=$1 AND issuer=$2`,
		actorID, op.gateway.oidc.issuer).Scan(pq.Array(&currentGroups))
	if errors.Is(err, sql.ErrNoRows) {
		return count, nil
	}
	if err != nil {
		return 0, err
	}
	grants, err := op.oidcGrants(actorID, append(currentGroups, groups...))
	if err != nil {
		return 0, err
	}
	for _, grant := range grants {
		if _, err := op.exec(`INSERT INTO gateway_admin_grant_revocations (actor_id,role,project_id,workspace_id,permission)
			VALUES ($1,$2,$3,$4,'') ON CONFLICT DO NOTHING`, actorID, grant.Role, grant.Scope.ProjectID, grant.Scope.WorkspaceID); err != nil {
			return 0, err
		}
		count++
	}
	return count, nil
}

func (op *operation) markKeyHandovers(actorID string) (int, error) {
	settings, err := op.loadGovernanceSettings()
	if err != nil {
		return 0, err
	}
	due, err := governanceDeadline(op.now, settings.HandoverSuspendDays)
	if err != nil {
		return 0, err
	}
	rows, err := op.rows(`UPDATE gateway_keys SET handover_state='pending',handover_due_at=$2
		WHERE owner_actor_id=$1 AND handover_state='none' AND revoked_at IS NULL
		AND (expires_at IS NULL OR expires_at>$3) RETURNING `+keyFields, actorID, due, op.now)
	if err != nil {
		return 0, err
	}
	keys, err := collect(rows, op.scanKey)
	if err != nil {
		return 0, err
	}
	for _, key := range keys {
		if err := op.emit(key.governanceEvent("key.handover_pending", map[string]string{
			"previous_owner_actor_id": actorID,
			"due_at":                  due.Format(time.RFC3339Nano),
		})); err != nil {
			return 0, err
		}
	}
	return len(keys), nil
}

func claimProjectKey(op *operation) (reply, error) {
	_, key, err := op.manageKey()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		OwningTeam json.RawMessage `json:"owning_team"`
	}
	if err := decode(op.request, &body, true); err != nil {
		return reply{}, err
	}
	metadata, err := (keyMetadataInput{OwningTeam: body.OwningTeam}).metadata()
	if err != nil {
		return reply{}, err
	}
	updated, err := op.scanKey(op.row(`UPDATE gateway_keys SET owner_actor_id=$3,owning_team=COALESCE($4,owning_team),
		handover_state='none',handover_due_at=NULL,handover_suspended_at=NULL
		WHERE project_id=$1 AND id=$2 AND handover_state IN ('pending','suspended_pending')
		AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$5) RETURNING `+keyFields,
		key.ProjectID, key.ID, op.actor.Actor.ID, metadata.OwningTeam, op.now))
	if err == errNotFound {
		return reply{}, errKeySuspensionState
	}
	if err != nil {
		return reply{}, err
	}
	op.event.CredentialID, op.event.TargetActorID = key.ID, op.actor.Actor.ID
	op.event.ReasonCode = "handover_claimed"
	if len(key.WorkspaceIDs) == 1 {
		op.event.WorkspaceID = key.WorkspaceIDs[0]
	}
	return respond(http.StatusOK, updated), nil
}

func (g *Gateway) startKeyHandoverSweep(ctx context.Context) {
	g.background.Add(1)
	go func() {
		defer g.background.Done()
		ticker := time.NewTicker(g.heartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := g.sweepKeyHandovers(ctx); err != nil && ctx.Err() == nil {
					log.Print("gateway: Key handover sweep could not commit")
				}
			}
		}
	}()
}

func (g *Gateway) sweepKeyHandovers(ctx context.Context) error {
	// An empty handover queue needs no scheduling lock.
	var pending bool
	err := g.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM gateway_keys WHERE revoked_at IS NULL AND handover_state='pending'
	) OR EXISTS (
		SELECT 1 FROM gateway_keys WHERE revoked_at IS NULL AND handover_state='suspended_pending'
	)`).Scan(&pending)
	if err != nil || !pending {
		return err
	}
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	if err := op.advanceKeyHandovers(); err != nil {
		return err
	}
	return op.commit()
}

func (op *operation) advanceKeyHandovers() error {
	settings, err := op.loadGovernanceSettings()
	if err != nil {
		return err
	}
	// A cutoff earlier than year 1 cannot match a handover. Bound the
	// subtraction so very large configured day counts do not overflow.
	cutoff := op.now.AddDate(0, 0, -min(settings.HandoverRevokeDays, op.now.Year()*366))
	rows, err := op.rows(`SELECT `+keyFields+` FROM gateway_keys WHERE revoked_at IS NULL AND (
		(handover_state='pending' AND handover_due_at<=$1 AND (expires_at IS NULL OR expires_at>$1)) OR
		(handover_state='suspended_pending' AND handover_suspended_at<=$2)
	) ORDER BY id`, op.now, cutoff)
	if err != nil {
		return err
	}
	keys, err := collect(rows, op.scanKey)
	if err != nil {
		return err
	}
	var revoked bool
	for _, key := range keys {
		if key.HandoverState == keyHandoverPending {
			if err := op.suspendOverdueHandover(key); err != nil {
				return err
			}
			continue
		}
		changed, err := op.revokeProjectKey(key, keyHandoverAbandoned)
		if err != nil {
			return err
		}
		if changed {
			if _, err := op.exec(`UPDATE gateway_keys SET handover_state='none',handover_due_at=NULL,
				handover_suspended_at=NULL WHERE id=$1`, key.ID); err != nil {
				return err
			}
			if err := op.auditHandoverKey(key, "key.revoke", keyHandoverAbandoned); err != nil {
				return err
			}
			revoked = true
		}
	}
	if revoked {
		return op.expire()
	}
	return nil
}

func (op *operation) suspendOverdueHandover(key ProjectKey) error {
	if key.suspendedAt == nil {
		_, changed, err := op.suspendProjectKey(key.ProjectID, key.ID, keyHandoverOverdue, "")
		if err != nil || !changed {
			return err
		}
	}
	// Keep any existing suspension and start the full handover grace period
	// when the sweep records the overdue state.
	if _, err := op.exec(`UPDATE gateway_keys SET handover_state='suspended_pending',handover_suspended_at=$2
		WHERE id=$1`, key.ID, op.now); err != nil {
		return err
	}
	return op.auditHandoverKey(key, workbenchKeySuspend, keyHandoverOverdue)
}

func (op *operation) auditHandoverKey(key ProjectKey, action, reason string) error {
	event := AuditEvent{At: op.now, Action: action, Outcome: "ok", ReasonCode: reason,
		ProjectID: key.ProjectID, CredentialID: key.ID, Actor: &Actor{Kind: "system", ID: "gateway"}}
	if len(key.WorkspaceIDs) == 1 {
		event.WorkspaceID = key.WorkspaceIDs[0]
	}
	return op.audit(event)
}
