package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/lib/pq"
)

func ownershipConflict() error {
	return &apiError{409, "revision_conflict", "Subproject ownership conflict"}
}

// The caller holds both workspace locks in ID order, then the parent,
// current child and pending request. All writes share the decision transaction.
func (op *operation) switchSubprojectOwner(child, source, target string, epoch, revision int64) error {
	var parent string
	var name string
	var slug sql.NullString
	var at time.Time
	err := op.row(`SELECT s.parent_workspace_id,p.name,p.slug,GREATEST(e.started_at,$5::timestamptz)
 FROM gateway_subprojects s
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.workspace_id,s.project_id)
 JOIN gateway_subproject_epochs e ON (e.workspace_id,e.project_id,e.epoch)=(s.workspace_id,s.project_id,s.epoch)
 WHERE s.workspace_id=$1 AND s.project_id=$2 AND s.epoch=$3 AND s.revision=$4
 AND s.archived_at IS NULL AND e.ended_at IS NULL AND p.is_subproject AND p.status<>'archived'
 FOR UPDATE OF s,p,e`, source, child, epoch, revision, op.now).Scan(&parent, &name, &slug, &at)
	if err == sql.ErrNoRows || source == target {
		return ownershipConflict()
	}
	if err != nil {
		return err
	}
	if err = op.prepareOwnerProjection(target, child, name, slug); err != nil {
		return err
	}
	if err = op.retireOwnerProjection(source, child); err != nil {
		return err
	}

	// V18 defers the FK to the new interval. The closure trigger checks
	// the advanced pointer, and the insert checks the exact shared boundary.
	_, err = op.exec(`UPDATE gateway_subprojects SET workspace_id=$3,epoch=epoch+1,
 revision=revision+1,activated=false,last_used_at=NULL,
 availability_offset=availability_offset+1+(SELECT sum(availability_revision) FROM gateway_workspaces WHERE id IN ($1,$4))
 WHERE workspace_id=$1 AND project_id=$2`, source, child, target, parent)
	if err != nil {
		return err
	}
	if _, err = op.exec(`UPDATE gateway_subproject_epochs SET ended_at=$3 WHERE project_id=$1 AND epoch=$2`, child, epoch, at); err != nil {
		return err
	}
	if _, err = op.exec(`INSERT INTO gateway_subproject_epochs(project_id,epoch,workspace_id,started_at,actor_id)
 VALUES($1,$2,$3,$4,$5)`, child, epoch+1, target, at, op.actor.Actor.ID); err != nil {
		return err
	}

	// Grants belong to the original source. Each eligible client receives
	// a fresh consumer, even on return to a previously occupied projection.
	var clients pq.StringArray
	err = op.row(`WITH reset AS (
 UPDATE gateway_subproject_access SET can_rename=false,can_archive=false,revision=revision+1
 WHERE project_id=$1 RETURNING *)
 SELECT array_agg(access_client_id ORDER BY access_client_id) FROM reset
 WHERE source_workspace_id=$2 AND NOT denied AND (derived OR independent)`, child, parent).Scan(&clients)
	if err != nil {
		return err
	}
	for _, client := range clients {
		if err = op.ensureSubprojectMapping(parent, client, child); err != nil {
			return err
		}
	}
	_, err = op.exec(`UPDATE gateway_workspaces SET availability_revision=availability_revision+1 WHERE id IN ($1,$2)`, source, target)
	return err
}

func (op *operation) prepareOwnerProjection(w, child, name string, slug sql.NullString) error {
	p := Project{WorkspaceID: w, ID: child, Name: name}
	if slug.Valid {
		p.Slug = &slug.String
	}
	if err := op.validateNewProject(&p); err != nil {
		return err
	}
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	// A matching ID is reusable only if it is our closed projection.
	// Keep its accounting counters and historical policy versions intact.
	err := op.row(`INSERT INTO gateway_projects AS p(workspace_id,id,name,slug,background,policy_version,limits,policy,status,created_at)
 VALUES($1,$2,$3,$4,'',1,$5,$6,'suspended',$7)
 ON CONFLICT(workspace_id,id) DO UPDATE SET name=EXCLUDED.name,slug=EXCLUDED.slug,
 background='',policy_version=p.policy_version+1,limits=EXCLUDED.limits,policy=EXCLUDED.policy,rps_limit=0
 WHERE p.is_subproject AND p.status='suspended' AND EXISTS(
 SELECT FROM gateway_subproject_epochs WHERE workspace_id=p.workspace_id AND project_id=p.id AND ended_at IS NOT NULL)
 RETURNING policy_version`, w, child, name, slug, limits, policy, op.now).Scan(&p.PolicyVersion)
	var pg *pq.Error
	if err == sql.ErrNoRows || errors.As(err, &pg) && pg.Code == "23505" {
		return ownershipConflict()
	}
	if err != nil {
		return err
	}
	return op.recordPolicy(p)
}

func (op *operation) retireOwnerProjection(w, child string) error {
	// Keep immutable pins and historical principals. New work can only
	// resolve through the fresh epoch. Retired pins still serve accepted tasks.
	for _, q := range []string{
		`UPDATE gateway_projects SET status='suspended',status_reason='transferred',status_changed_at=clock_timestamp()
 WHERE workspace_id=$1 AND id=$2`,
		`UPDATE gateway_binding_revisions SET status='retired',is_default=false
 WHERE workspace_id=$1 AND project_id=$2 AND status IN ('approved','enabled','disabled')`,
		`UPDATE gateway_publications SET enabled=false,current_revision=NULL WHERE workspace_id=$1 AND project_id=$2`,
		`UPDATE gateway_access_client_projects SET enabled=false,revision=revision+1
 WHERE workspace_id=$1 AND project_id=$2 AND enabled`,
		`UPDATE gateway_access_clients SET enabled=false WHERE workspace_id=$1 AND subproject_local AND id IN
 (SELECT local_access_client_id FROM gateway_subproject_mappings WHERE workspace_id=$1 AND project_id=$2)`,
		`WITH withdrawn AS (
 UPDATE gateway_event_subscriptions SET enabled=false WHERE workspace_id=$1 AND project_id=$2 RETURNING id)
 UPDATE gateway_event_deliveries SET status='dead',next_attempt_at=NULL
 WHERE subscription_id IN (SELECT id FROM withdrawn) AND status='pending'`,
		`UPDATE gateway_push_destinations SET enabled=false WHERE workspace_id=$1 AND project_id=$2`,
		`WITH retired AS (
 UPDATE gateway_task_subscriptions SET cancelled_at=clock_timestamp()
 WHERE workspace_id=$1 AND project_id=$2 AND cancelled_at IS NULL RETURNING id)
 UPDATE gateway_task_deliveries SET state='cancelled',reason='cancelled',lease=NULL
 WHERE subscription_id IN (SELECT id FROM retired) AND state='pending'`,
	} {
		if _, err := op.exec(q, w, child); err != nil {
			return err
		}
	}
	return nil
}
