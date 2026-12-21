package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

// CancelChildren iteratively cancels all non-terminal descendant tasks of parentTaskID,
// forwards cancel signals to assigned workers, and releases slots and budget reservations.
func (s *Service) CancelChildren(ctx context.Context, workspaceID, projectID, parentTaskID string) error {
	if workspaceID == "" || projectID == "" || parentTaskID == "" {
		return nil
	}
	queue := []string{parentTaskID}
	visited := map[string]bool{parentTaskID: true}
	var errs []error
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		children, err := s.store.ListDirectChildren(ctx, workspaceID, projectID, cur)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, child := range children {
			if !visited[child.TaskID] {
				visited[child.TaskID] = true
				queue = append(queue, child.TaskID)
			}
			if isTerminalStatus(child.Status) {
				continue
			}
			if err := s.cancelSingleChild(ctx, child); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (s *Service) cancelSingleChild(ctx context.Context, child scheduler.Task) error {
	att, hasAtt, err := s.store.GetActiveAttempt(ctx, child.TaskKey)
	if err != nil {
		return err
	}
	canceled, err := s.cancelTaskWithRetry(ctx, child)
	if err != nil {
		return err
	}
	if !canceled {
		return nil
	}
	s.publishCanceledEvent(ctx, child.TaskID)
	if hasAtt {
		s.notifyWorkerCancel(ctx, child.TaskKey, att)
	}
	s.releaseChildReservations(ctx, child.TaskKey)
	return nil
}

func (s *Service) cancelTaskWithRetry(ctx context.Context, child scheduler.Task) (bool, error) {
	cur := child
	for range 2 {
		_, err := s.engine.Cancel(ctx, cur)
		if err == nil {
			return true, nil
		}
		if errors.Is(err, scheduler.ErrTransition) {
			return false, nil
		}
		if !errors.Is(err, scheduler.ErrConflict) {
			return false, err
		}
		snap, gErr := s.store.GetTaskSnapshot(ctx, cur.TaskKey)
		if gErr != nil {
			return false, gErr
		}
		if isTerminalStatus(snap.Task.Status) {
			return false, nil
		}
		cur = snap.Task
	}
	return false, scheduler.ErrConflict
}

func (s *Service) notifyWorkerCancel(ctx context.Context, key scheduler.TaskKey, att ActiveAttemptInfo) {
	switch att.ConnectionMode {
	case "outbound":
		if s.outbound != nil {
			_ = s.outbound.CancelTask(ctx, key, att.PublicationProjectID, att.AgentID, att.AttemptID)
			_ = s.outbound.ReleaseSlot(ctx, key.WorkspaceID, att.PublicationProjectID, att.AgentID)
		}
	case "direct":
		if s.direct != nil {
			_ = s.direct.CancelDirect(ctx, key.WorkspaceID, key.ProjectID, key.TaskID, att.AttemptID, att.AgentID)
		}
	}
}

func (s *Service) releaseChildReservations(ctx context.Context, key scheduler.TaskKey) {
	if s.billing == nil {
		return
	}
	list, err := s.store.ListOpenReservations(ctx, key)
	if err != nil {
		return
	}
	for _, r := range list {
		_ = s.billing.Release(ctx, r)
	}
}

func (s *Service) publishCanceledEvent(ctx context.Context, taskID string) {
	if s.redis == nil || taskID == "" {
		return
	}
	b, err := json.Marshal(outbound.TaskEvent{
		TaskID:    taskID,
		Status:    string(scheduler.Canceled),
		Final:     true,
		Timestamp: time.Now().UTC(),
	})
	if err == nil {
		_ = redis.Publish(ctx, s.redis, "task:events:"+taskID, string(b))
	}
}

func (s *Service) finalizeReservation(ctx context.Context, snap ChildTaskSnapshot, worker WorkerRecord, res *billing.Reservation) {
	if res == nil || s.billing == nil {
		return
	}
	switch snap.Task.Status {
	case scheduler.Completed:
		if snap.Usage != nil && snap.Usage.EstimatedCost != "" {
			_ = s.billing.Settle(ctx, *res, snap.Usage.EstimatedCost)
		} else if worker.Amount != "" {
			_ = s.billing.Settle(ctx, *res, worker.Amount)
		}
	case scheduler.Failed, scheduler.Canceled, scheduler.Rejected:
		s.releaseReservation(ctx, res)
	}
}

func (s *Service) reconcileDirectUsage(ctx context.Context, child scheduler.Task, worker WorkerRecord, attemptID string, md map[string]any, res *billing.Reservation) {
	if s.billing == nil {
		return
	}
	if report, ok, err := billing.ParseUsageExtension(md); err == nil && ok && report != nil {
		if res != nil {
			_ = s.billing.ReconcileUsage(ctx, *res, worker.AgentID, attemptID, *report)
			return
		}
		_ = s.billing.ReconcileUsage(ctx, billing.Reservation{Task: billing.Task{
			WorkspaceID: child.WorkspaceID, ProjectID: child.ProjectID, TaskID: child.TaskID,
		}}, worker.AgentID, attemptID, *report)
		return
	}
	if res != nil && worker.Amount != "" {
		_ = s.billing.Settle(ctx, *res, worker.Amount)
	}
}

func (s *Service) abortUnstartedChild(ctx context.Context, child scheduler.Task, res *billing.Reservation) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = s.engine.Reject(cleanup, child)
	s.releaseReservation(cleanup, res)
}

func (s *Service) releaseReservation(ctx context.Context, res *billing.Reservation) {
	if res != nil && s.billing != nil {
		_ = s.billing.Release(ctx, *res)
	}
}

func budgetRequirements(bill BillingService, worker WorkerRecord) (map[string]string, string) {
	if bill == nil || worker.Amount == "" || worker.Currency == "" {
		return nil, ""
	}
	gate := fmt.Sprintf("gate-%d", time.Now().UnixNano())
	return map[string]string{budgetGateKey: gate}, gate
}

func (s *Service) reserveChildBudget(ctx context.Context, created scheduler.Task, worker WorkerRecord, gate string) (*billing.Reservation, error) {
	res, err := s.billing.Reserve(ctx, billing.Task{
		WorkspaceID: created.WorkspaceID, ProjectID: created.ProjectID, TaskID: created.TaskID,
	}, "", worker.Amount, worker.Currency, time.Now().UTC().Add(s.taskTimeout))
	reserved := err == nil
	if reserved {
		err = s.store.AdmitBudgetGate(ctx, res, gate)
	}
	if err == nil {
		return &res, nil
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = s.engine.Reject(cleanup, created)
	if reserved {
		_ = s.billing.Release(cleanup, res)
	}
	if errors.Is(err, billing.ErrBudget) || errors.Is(err, billing.ErrNoPolicy) {
		return nil, ErrBudgetExceeded
	}
	return nil, err
}

func extractRequestInput(req outbound.A2ARequestPayload) json.RawMessage {
	if len(req.Input) > 0 && json.Valid(req.Input) {
		return req.Input
	}
	if req.Message != nil && len(req.Message.Parts) > 0 {
		if len(req.Message.Parts) == 1 {
			switch p := req.Message.Parts[0].Content.(type) {
			case a2a.Data:
				if b, err := json.Marshal(p.Value); err == nil {
					return b
				}
			case a2a.Text:
				if b, err := json.Marshal(map[string]string{"text": string(p)}); err == nil {
					return b
				}
			}
		}
		if b, err := json.Marshal(map[string]any{"parts": req.Message.Parts}); err == nil {
			return b
		}
	}
	return json.RawMessage(`{}`)
}

func extractDirectOutput(res DirectDispatchResult) json.RawMessage {
	if len(res.Output) > 0 && json.Valid(res.Output) {
		return res.Output
	}
	for _, art := range res.Artifacts {
		if art == nil {
			continue
		}
		for _, p := range art.Parts {
			if p == nil {
				continue
			}
			if d, ok := p.Content.(a2a.Data); ok {
				if b, err := json.Marshal(d.Value); err == nil {
					return b
				}
			}
		}
	}
	if len(res.Artifacts) > 0 {
		if b, err := json.Marshal(res.Artifacts); err == nil {
			return b
		}
	}
	if len(res.Metadata) > 0 {
		metaCopy := map[string]any{}
		maps.Copy(metaCopy, res.Metadata)
		if b, err := json.Marshal(metaCopy); err == nil {
			return b
		}
	}
	return json.RawMessage(`{}`)
}

func isChildReady(st scheduler.Status) bool {
	return isTerminalStatus(st) || st == scheduler.InputRequired
}

func isTerminalStatus(st scheduler.Status) bool {
	switch st {
	case scheduler.Completed, scheduler.Failed, scheduler.Canceled, scheduler.Rejected:
		return true
	default:
		return false
	}
}
