package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"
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
	g.route("POST /v1/admin/actors/{actor_id}/offboard", workbenchAssign, "auth.offboard", offboardActor)
	g.route("POST "+workspaceKey+"/claim", workbenchKeyIssue, "key.claim", claimProjectKey)
}

func offboardActor(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	if err := op.authorizeScope(workbenchAssign, "", ""); err != nil {
		return reply{}, err
	}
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
		OR EXISTS (SELECT 1 FROM gateway_key_lineages WHERE owner_actor_id=$1)`, actorID).Scan(&known); err != nil {
		return reply{}, err
	}
	if !known {
		return reply{}, errNotFound
	}

	sessions, err := op.exec(`DELETE FROM gateway_sessions WHERE actor_id=$1`, actorID)
	if err != nil {
		return reply{}, err
	}
	result.RevokedSessions, err = sessions.RowsAffected()
	if err != nil {
		return reply{}, err
	}
	result.RevokedAssignments, err = op.revokeOffboardAssignments(actorID)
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

func (op *operation) revokeOffboardAssignments(actorID string) (int64, error) {
	var count int64
	// Revoke direct assignments and only this actor's membership in shared
	// group assignments. Bump Workbench revisions as the individual APIs do.
	err := op.row(`WITH direct AS (
		UPDATE gateway_role_assignments SET revoked_at=$2,revision=revision+1
		WHERE actor_id=$1 AND revoked_at IS NULL RETURNING id
	), group_revocations AS (
		INSERT INTO gateway_role_assignment_revocations (assignment_id,actor_id)
		SELECT a.id,u.id FROM gateway_admin_actors u JOIN gateway_role_assignments a
		ON a.issuer=u.issuer AND a.group_id=ANY(u.ldap_groups)
		WHERE u.id=$1 AND a.revoked_at IS NULL ON CONFLICT DO NOTHING RETURNING assignment_id
	), revised AS (
		UPDATE gateway_role_assignments a SET revision=a.revision+1
		FROM group_revocations r WHERE a.id=r.assignment_id RETURNING a.id
	)
	SELECT (SELECT count(*) FROM direct)+(SELECT count(*) FROM revised)`, actorID, op.now).Scan(&count)
	return count, err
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
	rows, err := op.rows(keySelect+` AND l.owner_actor_id=$1 AND l.handover_state='none' AND l.revoked_at IS NULL AND k.expires_at>$2 ORDER BY l.workspace_id,l.lineage_id`, actorID, op.now)
	if err != nil {
		return 0, err
	}
	keys, err := collect(rows, op.scanKey)
	if err != nil {
		return 0, err
	}
	for _, key := range keys {
		if err := op.bumpKeyRevision(key.WorkspaceID); err != nil {
			return 0, err
		}
		if _, err := op.exec("UPDATE gateway_key_lineages SET handover_state='pending',handover_due_at=$3 WHERE workspace_id=$1 AND lineage_id=$2", key.WorkspaceID, key.LineageID, due); err != nil {
			return 0, err
		}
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
	var body struct {
		Revision   *int64          `json:"revision"`
		OwningTeam json.RawMessage `json:"owningTeam"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	key, err := op.manageKey(workbenchKeyIssue, body.Revision)
	if err != nil {
		return reply{}, err
	}
	if key.HandoverState == "none" || key.OwnerActorID == op.actor.Actor.ID || key.RevokedAt != nil || !key.ExpiresAt.After(op.now) {
		return reply{}, errState
	}
	metadata, err := (keyMetadataInput{OwningTeam: body.OwningTeam}).metadata()
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`UPDATE gateway_key_lineages SET owner_actor_id=$3,owning_team=COALESCE(NULLIF($4,''),owning_team),handover_state='none',handover_due_at=NULL,handover_suspended_at=NULL WHERE workspace_id=$1 AND lineage_id=$2`, key.WorkspaceID, key.LineageID, op.actor.Actor.ID, metadata.OwningTeam)
	if err != nil {
		return reply{}, err
	}
	op.event.TargetActorID = op.actor.Actor.ID
	op.event.ReasonCode = "handover_claimed"
	return op.keyResult(key)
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
		SELECT 1 FROM gateway_key_lineages WHERE revoked_at IS NULL AND handover_state='pending'
	) OR EXISTS (
		SELECT 1 FROM gateway_key_lineages WHERE revoked_at IS NULL AND handover_state='suspended_pending'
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
	rows, err := op.rows(keySelect+` AND l.revoked_at IS NULL AND (
		(handover_state='pending' AND handover_due_at<=$1 AND expires_at>$1) OR
		(handover_state='suspended_pending' AND handover_suspended_at<=$2)
	) ORDER BY l.workspace_id,l.lineage_id`, op.now, cutoff)
	if err != nil {
		return err
	}
	keys, err := collect(rows, op.scanKey)
	if err != nil {
		return err
	}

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
			if _, err := op.exec(`UPDATE gateway_key_lineages SET handover_state='none',handover_due_at=NULL,
				handover_suspended_at=NULL WHERE lineage_id=$1 AND workspace_id=$2`, key.LineageID, key.WorkspaceID); err != nil {
				return err
			}
			if err := op.auditHandoverKey(key, "key.revoke", keyHandoverAbandoned); err != nil {
				return err
			}

		}
	}

	return nil
}

func (op *operation) suspendOverdueHandover(key ProjectKey) error {
	if key.suspendedAt == nil {
		_, changed, err := op.suspendProjectKey(key.WorkspaceID, key.LineageID, key.ID, keyHandoverOverdue, "")
		if err != nil || !changed {
			return err
		}
	}
	if key.suspendedAt != nil {
		if err := op.bumpKeyRevision(key.WorkspaceID); err != nil {
			return err
		}
	}
	// Keep any existing suspension and start the full handover grace period
	// when the sweep records the overdue state.
	if _, err := op.exec(`UPDATE gateway_key_lineages SET handover_state='suspended_pending',handover_suspended_at=$3
		WHERE lineage_id=$1 AND workspace_id=$2`, key.LineageID, key.WorkspaceID, op.now); err != nil {
		return err
	}
	return op.auditHandoverKey(key, workbenchKeySuspend, keyHandoverOverdue)
}

func (op *operation) auditHandoverKey(key ProjectKey, action, reason string) error {
	return op.audit(AuditEvent{At: op.now, Action: action, Outcome: "ok", ReasonCode: reason,
		WorkspaceID: key.WorkspaceID, CredentialID: key.ID,
		Actor: &Actor{Kind: "system", ID: "gateway"}})
}
