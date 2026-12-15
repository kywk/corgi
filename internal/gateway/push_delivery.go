package gateway

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"syscall"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/event"
)

// The SDK's HTTPPushSender follows redirects. Use its StreamResponse wire
// format with a direct transport pinned to the approved endpoint instead.
var pushHTTP = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport: &http.Transport{
		IdleConnTimeout: 30 * time.Second,
		DialContext: (&net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			ip := net.ParseIP(host)
			if err != nil || !publicPushIP(ip) {
				return event.ErrNotFound
			}
			return nil
		}}).DialContext,
	},
}

func publicPushIP(ip net.IP) bool { return ip.IsGlobalUnicast() && !ip.IsPrivate() }

type pushTarget struct {
	url, contextID string
}

func (g *Gateway) deliverPush(ctx context.Context) (bool, error) {
	return g.deliverPushWith(ctx, pushHTTP)
}

func (g *Gateway) deliverPushWith(ctx context.Context, client *http.Client) (bool, error) {
	var target pushTarget
	store := event.Store{DB: g.db, Authorize: func(ctx context.Context, _ event.Action, s event.Subscription, e event.Event) error {
		tx, err := g.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		op := operation{ctx: ctx, tx: tx, gateway: g}
		return op.authorizePush(s, e, &target)
	}}
	return store.DeliverOne(ctx, func(ctx context.Context, s event.Subscription, e event.Event) error {
		if route, id := g.connectors.pushRoute(target.url); route != "" {
			remote, err := g.connectors.Client(route, id)
			if err != nil {
				return err
			}
			remote.Timeout = 10 * time.Second
			client = remote
		}
		return target.send(ctx, client, s, e)
	})
}

// Recheck the registering key or OAuth binding, current read grant and
// effective alias on every lease, including retries. Never load content.
func (op *operation) authorizePush(s event.Subscription, e event.Event, target *pushTarget) error {
	issuer := ""
	if op.gateway.oauth != nil {
		issuer = op.gateway.oauth.issuer
	}

	err := op.row(`SELECT a.url,t.a2a_context_id
 FROM gateway_active_push a
 JOIN gateway_tasks t ON (t.id,t.workspace_id,t.project_id,t.consumer_id,t.principal_id,t.user_id,t.publication_id)
 = (a.task_id,a.workspace_id,a.project_id,a.consumer_id,a.principal_id,a.user_id,a.publication_id)
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(t.workspace_id,t.project_id,t.publication_id)
 JOIN gateway_workspaces w ON w.id=a.workspace_id AND w.status='active'
 JOIN gateway_projects j ON (j.workspace_id,j.id)=(a.workspace_id,a.project_id) AND j.status<>'archived'
 JOIN gateway_consumers c ON (c.workspace_id,c.project_id,c.id)=(a.workspace_id,a.project_id,a.consumer_id)
 `+activeClientJoin+` JOIN gateway_principals b ON (b.workspace_id,b.project_id,b.consumer_id,b.id)
 = (a.workspace_id,a.project_id,a.consumer_id,a.principal_id)
 WHERE a.id=$1 AND a.task_id=$2 AND a.workspace_id=$3 AND a.project_id=$4 AND a.consumer_id=$5
 AND a.principal_id=$6 AND a.user_id=$6 AND a.destination_id=$7
 AND 'read'=ANY(cp.actions) AND ('*'=ANY(cp.targets) OR p.alias=ANY(cp.targets))
 AND c.enabled AND 'read'=ANY(c.actions) AND ('*'=ANY(c.targets) OR p.alias=ANY(c.targets))
 AND (CASE WHEN a.push_key_id IS NULL THEN EXISTS (
 SELECT FROM gateway_oauth_clients o WHERE o.consumer_id=c.id AND o.enabled AND o.issuer=$8
 AND (b.kind='service' OR b.issuer=o.issuer))
 ELSE b.kind='service' AND EXISTS (SELECT FROM gateway_keys k WHERE
 (k.workspace_id,k.lineage_id,k.id)=(c.workspace_id,c.lineage_id,a.push_key_id)) END)
 AND ($9<>'artifact' OR (t.payload_purged_at IS NULL AND EXISTS (
 SELECT FROM gateway_artifacts f WHERE f.task_id=t.id AND f.purged_at IS NULL
 AND (f.expires_at IS NULL OR f.expires_at>clock_timestamp()))))`,
		s.ID, s.TaskID, s.WorkspaceID, s.ProjectID, s.ConsumerID, s.PrincipalID, s.DestinationID, issuer, e.Kind).Scan(&target.url, &target.contextID)
	if errors.Is(err, sql.ErrNoRows) {
		return event.ErrNotFound
	}
	if err != nil {
		return err
	}
	if !validPushURL(target.url) {
		return event.ErrNotFound
	}
	return nil
}

var pushStates = map[string]a2a.TaskState{
	"queued": a2a.TaskStateSubmitted, "running": a2a.TaskStateWorking, "cancelling": a2a.TaskStateWorking,
	"waiting_input": a2a.TaskStateInputRequired, "waiting_auth": a2a.TaskStateAuthRequired,
	"succeeded": a2a.TaskStateCompleted, "failed": a2a.TaskStateFailed, "cancelled": a2a.TaskStateCanceled, "rejected": a2a.TaskStateRejected,
}

func (t pushTarget) send(ctx context.Context, client *http.Client, s event.Subscription, e event.Event) error {
	meta := map[string]any{"subscriptionId": s.ID, "eventId": e.ID, "sequence": e.Seq}
	id := a2a.TaskID(s.TaskID)
	var msg a2a.Event
	switch e.Kind {
	case "status":
		state, ok := pushStates[e.Status]
		if !ok {
			return event.ErrNotFound
		}
		msg = &a2a.TaskStatusUpdateEvent{TaskID: id, ContextID: t.contextID, Metadata: meta, Status: a2a.TaskStatus{State: state, Timestamp: &e.CreatedAt}}
	case "artifact":
		// One task-level announcement, even for multi-artifact results. Consumers
		// retrieve the actual artifacts via GetTask under the current policy.
		msg = &a2a.TaskArtifactUpdateEvent{TaskID: id, ContextID: t.contextID, Metadata: meta, LastChunk: true,
			Artifact: &a2a.Artifact{ID: a2a.ArtifactID(e.ID), Parts: a2a.ContentParts{a2a.NewDataPart(map[string]any{"taskId": id})}}}
	default:
		return event.ErrNotFound
	}
	body, err := json.Marshal(a2a.StreamResponse{Event: msg})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("push not acknowledged")
	}
	return nil
}
