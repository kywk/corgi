package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/modelmeter"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/scheduler"
)

var providerClient = &http.Client{Transport: &http.Transport{DialContext: httpkit.SafeDialContext, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: time.Minute}}

// One gateway model call consumes one pre-admitted task reservation. The
// node cannot select the provider, credential, route or amount to settle.
func (g gateway) model(ctx context.Context, n scheduler.NodeKey, attempt, action string, body json.RawMessage) (any, error) {
	var in struct{ Request map[string]json.RawMessage }
	if action != "attempts/{attemptId}/model" || json.Unmarshal(body, &in) != nil {
		return nil, identity.ErrDenied
	}
	if _, ok := modelmeter.BoundedChat(in.Request); !ok {
		return nil, billing.ErrInvalid
	}
	var r billing.Reservation
	var alias string
	var deadline time.Time
	err := g.pool.QueryRow(ctx, `SELECT DISTINCT a.workspace_id,a.project_id,a.task_id,b.reservation_id,t.alias,least(a.lease_expires_at,b.expires_at)
 FROM scheduler_task_attempts a JOIN scheduler_tasks t USING(workspace_id,project_id,task_id)
 JOIN billing_budget_reservations b USING(workspace_id,project_id,task_id)
 WHERE a.workspace_id=$1 AND a.node_id=$2 AND a.attempt_id=$3 AND t.status='working'
 AND a.finished_at IS NULL AND a.lease_expires_at>now() AND b.expires_at>now() AND b.settled_at IS NULL`, n.WorkspaceID, n.NodeID, attempt).Scan(&r.WorkspaceID, &r.ProjectID, &r.TaskID, &r.ID, &alias, &deadline)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	t, err := g.billing.Resolve(ctx, r.WorkspaceID, r.ProjectID, alias)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(t.Provider.Endpoint, "https://") {
		return nil, billing.ErrInvalid
	}
	in.Request["model"], _ = json.Marshal(t.Model.ModelID)
	in.Request["stream"] = json.RawMessage("false")
	in.Request["n"] = json.RawMessage("1")
	data, err := json.Marshal(in.Request)
	if err != nil {
		return nil, err
	}
	ok, err := g.engine.Sessions.Client.SetNX(ctx, "model:dispatch:"+r.ID, "1", g.engine.TaskTimeout).Result()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, scheduler.ErrConflict
	}
	resp, code := modelmeter.PostProvider(ctx, providerClient, t.Provider.Endpoint, string(t.Credential), data)
	if resp == nil {
		return nil, errors.New(code)
	}
	defer resp.Body.Close()
	const limit = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit || resp.StatusCode != 200 || !json.Valid(raw) {
		return nil, errors.New("invalid provider response")
	}
	usage := modelmeter.ChatUsage(raw)
	if usage.Invalid || !usage.Valid() || !usage.Complete() {
		return nil, billing.ErrInvalid
	}
	settle, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	receipt := billing.ModelUsageReceipt{ReceiptID: r.ID, RouteID: t.Route.RouteID, InputTokens: *usage.InputTokens, OutputTokens: *usage.OutputTokens}
	entry := billing.CostLedger{EntryID: r.ID, Currency: t.Model.Currency}
	if err = g.pool.QueryRow(settle, `SELECT ($1::text::numeric*$2::bigint+$3::text::numeric*$4::bigint)::text`, t.Model.InputRate, receipt.InputTokens, t.Model.OutputRate, receipt.OutputTokens).Scan(&entry.Amount); err != nil {
		return nil, err
	}
	if err = g.billing.Reconcile(settle, r, receipt, entry); err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}
