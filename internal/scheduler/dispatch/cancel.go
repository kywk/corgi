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
// forwards cancel signals to assigned workers, and releases budget reservations.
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
	cur := child
	for range 2 {
		// A version conflict may have replaced the active attempt.
		att, hasAtt, err := s.store.GetActiveAttempt(ctx, cur.TaskKey)
		if err != nil {
			return err
		}
		_, err = s.engine.Cancel(ctx, cur)
		if err == nil {
			s.publishCanceledEvent(ctx, cur.TaskID)
			if hasAtt {
				s.notifyWorkerCancel(ctx, cur.TaskKey, att)
			}
			s.releaseChildReservations(ctx, cur.TaskKey)
			return nil
		}
		if errors.Is(err, scheduler.ErrTransition) {
			return nil
		}
		if !errors.Is(err, scheduler.ErrConflict) {
			return err
		}
		snap, gErr := s.store.GetTaskSnapshot(ctx, cur.TaskKey)
		if gErr != nil {
			return gErr
		}
		if isTerminalStatus(snap.Task.Status) {
			return nil
		}
		cur = snap.Task
	}
	return scheduler.ErrConflict
}

func (s *Service) notifyWorkerCancel(ctx context.Context, key scheduler.TaskKey, att ActiveAttemptInfo) {
	switch att.ConnectionMode {
	case "outbound":
		if s.outbound != nil {
			agent := scheduler.AgentKey{WorkspaceID: key.WorkspaceID, ProjectID: att.PublicationProjectID, AgentID: att.AgentID}
			_ = s.outbound.CancelTask(ctx, key, agent, att.AttemptID)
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
		_ = redis.Publish(ctx, s.redis, outbound.TaskEventsChannel(s.keys, taskID), string(b))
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

// settleDirectUsage settles the reservation of a completed child. The usage
// itself was recorded together with the completion.
func (s *Service) settleDirectUsage(ctx context.Context, worker WorkerRecord, report *billing.UsageReport, res *billing.Reservation) {
	if s.billing == nil || res == nil {
		return
	}
	if report != nil {
		_ = s.billing.Settle(ctx, *res, report.EstimatedCost)
	} else if worker.Amount != "" {
		_ = s.billing.Settle(ctx, *res, worker.Amount)
	}
}

func billingTask(t scheduler.Task) billing.Task {
	return billing.Task{WorkspaceID: t.WorkspaceID, ProjectID: t.ProjectID, TaskID: t.TaskID}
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
	if req.Message == nil || len(req.Message.Parts) == 0 {
		return json.RawMessage(`{}`)
	}
	parts := req.Message.Parts
	if len(parts) == 1 {
		if b := encodeSingle(parts[0]); b != nil {
			return b
		}
	}
	if b, err := json.Marshal(map[string]any{"parts": parts}); err == nil {
		return b
	}
	return json.RawMessage(`{}`)
}

// encodeSingle unwraps a lone data or text part, and returns nil for others.
func encodeSingle(p *a2a.Part) json.RawMessage {
	var value any
	switch c := p.Content.(type) {
	case a2a.Data:
		value = c.Value
	case a2a.Text:
		value = map[string]string{"text": string(c)}
	default:
		return nil
	}
	b, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return b
}

func extractDirectOutput(res DirectDispatchResult) json.RawMessage {
	if len(res.Output) > 0 && json.Valid(res.Output) {
		return res.Output
	}
	if b := firstData(res.Artifacts); b != nil {
		return b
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

// firstData returns the first data part that can be encoded, or nil.
func firstData(artifacts []*a2a.Artifact) json.RawMessage {
	for _, art := range artifacts {
		if art == nil {
			continue
		}
		for _, p := range art.Parts {
			if b := partData(p); b != nil {
				return b
			}
		}
	}
	return nil
}

func partData(p *a2a.Part) json.RawMessage {
	if p == nil {
		return nil
	}
	d, ok := p.Content.(a2a.Data)
	if !ok {
		return nil
	}
	b, err := json.Marshal(d.Value)
	if err != nil {
		return nil
	}
	return b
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
