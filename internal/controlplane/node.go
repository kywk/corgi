package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/scheduler"
)

type Scheduler interface {
	FinishAttempt(context.Context, scheduler.NodeKey, string, int64, scheduler.Status, json.RawMessage) (scheduler.Task, *scheduler.Receipt, error)
	Heartbeat(context.Context, scheduler.NodeKey, string, time.Duration) error
	ClaimNextTask(context.Context, scheduler.NodeKey, time.Duration) (scheduler.Attempt, error)
}
type Nodes struct {
	Authenticate func(context.Context, string) (scheduler.NodeKey, error)
	Scheduler    Scheduler
	Instance     string
	// Model checks the attempt lease and applies billing before dispatch.
	Model func(context.Context, scheduler.NodeKey, string, string, json.RawMessage) (any, error)
}

func (n Nodes) mount(mux *http.ServeMux) {
	for _, action := range []string{"register", "heartbeat", "attempts/{attemptId}/model", "attempts/{attemptId}/model/reserve", "attempts/{attemptId}/model/start", "attempts/{attemptId}/model/settle"} {
		mux.HandleFunc("POST /v1/nodes/{nodeId}/"+action, func(w http.ResponseWriter, r *http.Request) {
			if err := n.handle(w, r, route{Name: action, Media: "application/json", Required: r.PathValue("attemptId") != ""}); err != nil {
				problem(w, err)
			}
		})
	}
}
func (n Nodes) handle(w http.ResponseWriter, r *http.Request, op route) error {
	action := op.Name
	ctx := r.Context()
	token, err := bearer(r)
	if err != nil {
		return err
	}
	if n.Authenticate == nil {
		return status(503)
	}
	key, err := n.Authenticate(ctx, token)
	if err != nil {
		return err
	}
	if key.WorkspaceID == "" || key.NodeID != r.PathValue("nodeId") {
		return identity.ErrDenied
	}
	attempt := r.PathValue("attemptId")
	in, err := op.input(r)
	if err != nil {
		return err
	}
	if action == "finishAttempt" {
		if n.Scheduler == nil {
			return status(503)
		}
		var req struct {
			Version int64
			Status  scheduler.Status
			Output  json.RawMessage
		}
		if json.Unmarshal(in.Body, &req) != nil {
			return status(400)
		}
		task, receipt, err := n.Scheduler.FinishAttempt(ctx, key, attempt, req.Version, req.Status, req.Output)
		if err != nil {
			return err
		}
		return op.respond(w, map[string]any{"taskId": task.TaskID, "version": task.Version, "status": task.Status, "receipt": receipt})
	}
	if attempt != "" {
		if n.Model == nil {
			return status(503)
		}
		result, err := n.Model(ctx, key, attempt, action, in.Body)
		if err != nil {
			return err
		}
		return respond(w, 200, result)
	}
	if n.Scheduler == nil {
		return status(503)
	}
	if action == "claimTask" {
		req := struct {
			LeaseSeconds int `json:"leaseSeconds"`
		}{LeaseSeconds: 180}
		if len(in.Body) > 0 && json.Unmarshal(in.Body, &req) != nil {
			return status(400)
		}
		a, err := n.Scheduler.ClaimNextTask(ctx, key, time.Duration(req.LeaseSeconds)*time.Second)
		if errors.Is(err, pgx.ErrNoRows) {
			return respond(w, 204, nil)
		}
		if err != nil {
			return err
		}
		if a.WorkspaceID != key.WorkspaceID || a.NodeID != key.NodeID {
			return identity.ErrDenied
		}
		return op.respond(w, map[string]any{"assignment": map[string]any{
			"workspaceId": a.WorkspaceID, "projectId": a.ProjectID, "taskId": a.TaskID, "attemptId": a.AttemptID, "nodeId": a.NodeID,
			"targetAlias": a.Alias, "version": a.Version, "leaseExpiresAt": a.LeaseExpiresAt.UTC(), "input": a.Input,
		}})
	}
	if err = n.Scheduler.Heartbeat(ctx, key, n.Instance, 30*time.Second); err != nil {
		return err
	}
	return respond(w, 200, map[string]any{"nodeId": key.NodeID, "heartbeatIntervalSeconds": 10, "leaseTtlSeconds": 30})
}
