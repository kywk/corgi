package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/artifact"
)

// RemoteTransport is the trusted adapter for a pinned, host-provisioned route.
// Only send/input/auth may submit business input. Reconcile by DispatchID and
// MessageID if the upstream task ID is missing. Never implement lookup by resend.
// A negative delivery state requires positive proof, never a timeout or HTTP code alone.
type RemoteTransport interface {
	Exchange(context.Context, RemoteRequest) (RemoteReport, error)
}

type RemoteRequest struct {
	Operation                      string // send, input, auth, reconcile, cancel
	DispatchID, MessageID, AgentID string
	Revision                       int64
	RemoteTaskID, RemoteContextID  string
	Endpoint, ProtocolVersion      string
	Binding, Tenant                string
	Client                         *http.Client
	Input                          []byte
}

type RemoteReport struct {
	Delivery                      string // delivered, unknown, not_delivered, rejected_before_start
	Status                        string // running, waiting_input, waiting_auth, succeeded, failed, rejected, cancelled
	RemoteTaskID, RemoteContextID string
	Started, SideEffect, Partial  bool
	Usage                         *int64
	Parts                         []artifact.Part
}

type remoteDriver struct {
	transport RemoteTransport
	store     *artifact.Store
}
type remoteDriverKey struct{}

// WithRemoteDispatch scopes dependencies to one service loop. The artifact
// store's Validate callback must resolve the task's pinned output contract.
// ctx = WithRemoteDispatch(ctx, adapter, store)
// worked, err := g.dispatchRemote(ctx)
func WithRemoteDispatch(ctx context.Context, adapter RemoteTransport, store *artifact.Store) context.Context {
	return context.WithValue(ctx, remoteDriverKey{}, remoteDriver{adapter, store})
}

type remoteEvidence struct {
	Price      AgentPricing `json:"pricing"`
	Sequence   int64        `json:"sequence"`
	Waiting    string       `json:"waiting,omitempty"`
	CancelSent bool         `json:"cancel_sent,omitempty"`
}

type remoteJob struct {
	RemoteRequest
	task, attempt, status        string
	version                      int64
	cancel, groupAllowed, unsafe bool
	evidence                     remoteEvidence
	timeout                      time.Duration
	retention                    []byte
}

func (g *Gateway) dispatchRemote(ctx context.Context) (bool, error) {
	d, ok := ctx.Value(remoteDriverKey{}).(remoteDriver)
	if !ok || d.transport == nil {
		return false, nil
	}
	var j remoteJob
	var worked bool
	err := g.remoteTransaction(ctx, func(op *operation) error {
		var err error
		worked, err = j.claim(op)
		return err
	})
	if err != nil {
		return false, err
	}
	if j.Operation == "" {
		return worked, err
	}
	call, cancel := context.WithTimeout(ctx, j.timeout)
	report, callErr := d.transport.Exchange(call, j.RemoteRequest)
	cancel()
	if callErr != nil {
		report.Delivery = "unknown"
	}
	report = j.normalize(report)
	var output *artifact.Prepared
	if report.Status == "succeeded" {
		output, err = j.prepare(ctx, d.store, report.Parts)
		if err != nil {
			// A storage outage must not turn upstream success into a business failure.
			report.Delivery, report.Status = "unknown", ""
			if d.store != nil && err == artifact.ErrInvalid {
				report.Delivery, report.Status = "delivered", "failed"
			}
			report.Partial = true
		}
	}
	// A cancelled caller or failed commit leaves only a reconciliation job.
	writeErr := g.remoteTransaction(ctx, func(op *operation) error { return j.apply(op, report, output) })
	if writeErr != nil {
		return true, writeErr
	}
	return true, err
}

func (g *Gateway) remoteTransaction(ctx context.Context, run func(*operation) error) error {
	tx, now, err := g.beginTransaction(ctx, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = run(&operation{gateway: g, ctx: ctx, tx: tx, now: now}); err != nil {
		return err
	}
	return tx.Commit()
}

func (j remoteJob) prepare(ctx context.Context, store *artifact.Store, parts []artifact.Part) (*artifact.Prepared, error) {
	var r struct {
		Mode    string
		Seconds int64
	}
	if store == nil || json.Unmarshal(j.retention, &r) != nil {
		return nil, artifact.ErrInvalid
	}
	var policy artifact.Policy
	switch r.Mode {
	case "metadata_only":
		policy.Retention = "metadata"
	case "timed":
		if r.Seconds <= 0 || r.Seconds > int64((1<<63-1)/time.Second) {
			return nil, artifact.ErrInvalid
		}
		policy.Retention = "timed"
		policy.TTL = time.Duration(r.Seconds) * time.Second
	case "persistent":
		policy.Retention = "persistent"
		policy.PersistentApproved = true
	default:
		return nil, artifact.ErrInvalid
	}
	return store.Prepare(ctx, artifact.Ref{Task: j.task, Artifact: j.attempt}, parts, policy)
}

func (j remoteJob) normalize(r RemoteReport) RemoteReport {
	r.Partial = r.Partial || (len(r.Parts) > 0 && !(r.Delivery == "delivered" && r.Status == "succeeded"))
	if r.Usage != nil && *r.Usage < 0 {
		r.Usage = nil
		r.Delivery = "unknown"
	}
	if (j.RemoteTaskID != "" && r.RemoteTaskID != "" && j.RemoteTaskID != r.RemoteTaskID) ||
		(j.RemoteContextID != "" && r.RemoteContextID != "" && j.RemoteContextID != r.RemoteContextID) ||
		strings.ContainsRune(r.RemoteTaskID+r.RemoteContextID, 0) {
		return RemoteReport{Delivery: "unknown"}
	}
	switch r.Delivery {
	case "not_delivered", "rejected_before_start":
		if r.Started || r.SideEffect || r.Partial || (r.Usage != nil && *r.Usage > 0) {
			break
		}
		if r.Status == "" || r.Status == "rejected" {
			r.Status = "rejected"
			if r.Delivery == "not_delivered" {
				r.Status = "failed"
			}
			return r
		}
	case "delivered":
		switch r.Status {
		case "succeeded", "failed", "rejected", "cancelled":
			return r
		case "running", "waiting_input", "waiting_auth":
			if (r.RemoteTaskID != "" || j.RemoteTaskID != "") && (r.RemoteContextID != "" || j.RemoteContextID != "") {
				return r
			}
		}
	}
	r.Delivery = "unknown"
	r.Status = ""
	return r
}

func (j remoteJob) canSwitch(r RemoteReport) bool {
	return j.groupAllowed && !j.cancel && !j.unsafe && j.Operation == "send" &&
		(r.Delivery == "not_delivered" || r.Delivery == "rejected_before_start") &&
		!r.Started && !r.SideEffect && !r.Partial && (r.Usage == nil || *r.Usage == 0)
}

// The task lock serializes message selection with resume/cancel. A committed
// in-flight operation is never eligible for another send, even after a crash.
func (j *remoteJob) claim(op *operation) (bool, error) {
	var cfg remoteSettings
	var evidence []byte
	var seq int64
	var action string
	var input, resume []byte
	var seconds int
	err := op.row(`SELECT t.id,t.status,(t.cancel_requested_at IS NOT NULL OR t.status='cancelling'),coalesce(t.attempt_id,''),
 m.agent_id,m.remote_revision,d.card_url,coalesce(d.credential_ref,''),d.connection_mode,d.timeout_seconds,d.cost_policy_id,
 d.endpoint,d.protocol_version,coalesce(d.capabilities->>'binding',''),coalesce(d.capabilities->>'tenant',''),c.timeout_seconds,c.retention,
 v.group_id IS NOT NULL AND v.policy @> '{"allow_failover":true}',
 coalesce(r.dispatch_id,''),coalesce(r.remote_task_id,''),coalesce(r.remote_context_id,''),r.delivery_evidence,
 a.started_at IS NOT NULL OR a.side_effect_at IS NOT NULL OR a.partial_delivery_at IS NOT NULL OR a.continuation_at IS NOT NULL,
 coalesce(msg.seq,0),coalesce(msg.action,''),
 CASE WHEN t.status='queued' AND t.attempt_id IS NULL THEN t.input END,
 CASE WHEN t.status='queued' AND t.attempt_id IS NOT NULL THEN t.resume_input END
 FROM gateway_tasks t
 JOIN gateway_publication_members m ON (m.workspace_id,m.project_id,m.publication_id,m.revision,m.agent_id)=
 (t.workspace_id,t.project_id,t.publication_id,t.publication_revision,t.agent_id) AND m.kind='remote'
 JOIN gateway_publication_revisions v ON (v.workspace_id,v.project_id,v.publication_id,v.revision)=(m.workspace_id,m.project_id,m.publication_id,m.revision)
 JOIN gateway_contract_versions c ON (c.workspace_id,c.project_id,c.contract_id,c.version)=(v.workspace_id,v.project_id,v.contract_id,v.contract_version)
 JOIN gateway_remote_revisions d ON d.agent_id=m.agent_id AND d.revision=m.remote_revision
 LEFT JOIN gateway_attempts a ON a.id=t.attempt_id AND a.reclaimed_at IS NULL
 LEFT JOIN gateway_remote_attempts r ON r.attempt_id=a.id AND r.agent_id=m.agent_id AND r.remote_revision=m.remote_revision
 LEFT JOIN LATERAL (SELECT seq,action FROM gateway_messages WHERE task_id=t.id ORDER BY seq DESC LIMIT 1) msg ON true
 WHERE t.consumer_id<>'' AND t.model_id IS NULL AND (t.attempt_id IS NULL OR r.attempt_id IS NOT NULL)
 AND ((t.status='queued' AND NOT t.reconciliation_pending)
 OR (r.attempt_id IS NOT NULL AND t.status IN ('running','waiting_input','waiting_auth','cancelling')
 AND (t.status IN ('running','cancelling') OR t.cancel_requested_at IS NOT NULL OR t.reconciliation_pending)))
 AND (t.queue_observed_at IS NULL OR t.queue_observed_at<=$1)
 ORDER BY t.updated_at,t.queue_order LIMIT 1 FOR UPDATE OF t SKIP LOCKED`, op.now).Scan(
		&j.task, &j.status, &j.cancel, &j.attempt, &j.AgentID, &j.Revision, &cfg.CardURL, &cfg.CredentialRef, &cfg.ConnectionMode, &cfg.Timeout, &cfg.CostPolicyID,
		&j.Endpoint, &j.ProtocolVersion, &j.Binding, &j.Tenant, &seconds, &j.retention, &j.groupAllowed, &j.DispatchID, &j.RemoteTaskID, &j.RemoteContextID, &evidence, &j.unsafe, &seq, &action, &input, &resume)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if j.cancel && j.attempt == "" {
		return true, j.stop(op, "cancelled", "")
	}
	if evidence != nil {
		if err = json.Unmarshal(evidence, &j.evidence); err != nil {
			return false, err
		}
	}
	target, err := op.gateway.remoteConfig.target(cfg)
	if err != nil || !slices.Contains(target.AllowedEndpoints, j.Endpoint) {
		if j.attempt == "" {
			return true, j.stop(op, "rejected", "remote_route_unavailable")
		}
		return true, j.deferCheck(op, "remote_route_unavailable")
	}
	client := *target.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	j.Client = &client
	j.timeout = time.Duration(min(cfg.Timeout, seconds)) * time.Second
	// Cancellation may race a queued continuation. It supersedes that
	// message, but the upstream task is still waiting for confirmation.
	if j.cancel && j.status == "queued" {
		j.status = "running"
		if j.evidence.Waiting == "waiting_input" || j.evidence.Waiting == "waiting_auth" {
			j.status = j.evidence.Waiting
		}
	}
	switch {
	case j.cancel && j.RemoteTaskID != "" && !j.evidence.CancelSent:
		j.Operation = "cancel"
		j.evidence.CancelSent = true
	case j.cancel || j.status != "queued":
		j.Operation = "reconcile"
	default:
		if j.attempt == "" {
			if seq != 1 || action != "send" {
				return true, j.stop(op, "rejected", "remote_message_invalid")
			}
			j.Input = input
		} else {
			if seq != j.evidence.Sequence+1 || !((action == "input" && j.evidence.Waiting == "waiting_input") || (action == "auth" && j.evidence.Waiting == "waiting_auth")) || j.RemoteTaskID == "" || j.RemoteContextID == "" {
				return true, j.deferCheck(op, "remote_resume_invalid")
			}
			j.Input = resume
		}
		reason, err := j.admit(op, target.Pricing)
		if err != nil {
			return false, err
		}
		if reason != "" {
			if j.attempt != "" || reason == reasonProjectConcurrency || reason == reasonKeyConcurrency {
				return true, j.deferCheck(op, reason)
			}
			return true, j.stop(op, "rejected", reason)
		}
		if j.attempt == "" {
			if err = j.assign(op); err != nil {
				return false, err
			}
			j.evidence.Price = target.Pricing
		} else if _, err = op.exec("UPDATE gateway_attempts SET continuation_at=coalesce(continuation_at,$2) WHERE id=$1", j.attempt, op.now); err != nil {
			return false, err
		}
		j.Operation = action
		j.status = "running"
		j.evidence.Sequence = seq
		j.evidence.Waiting = ""
	}
	j.MessageID = j.DispatchID + "-" + strconv.FormatInt(j.evidence.Sequence, 10)
	raw, _ := json.Marshal(j.evidence)
	if _, err = op.exec(`UPDATE gateway_remote_attempts SET delivery_evidence=$2,reconciliation_state='pending' WHERE attempt_id=$1`, j.attempt, string(raw)); err != nil {
		return false, err
	}
	err = op.row(`UPDATE gateway_tasks SET attempt_id=$2,status=$3,reconciliation_pending=true,updated_at=$4,
 queue_observed_at=$5 WHERE id=$1 RETURNING version`, j.task, j.attempt, j.status, op.now, op.now.Add(j.timeout+time.Second)).Scan(&j.version)
	if err != nil {
		return false, err
	}
	if j.Operation == "reconcile" {
		return true, nil
	}
	return true, j.audit(op, j.Operation, "")
}
