package dispatch

import (
	"context"
	"encoding/json"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

type DispatchExtension struct {
	ParentTaskID   string   `json:"parentTaskId"`
	TargetAgentID  string   `json:"targetAgentId,omitempty"`
	RequiredSkills []string `json:"requiredSkills,omitempty"`
	PreferredModel string   `json:"preferredModel,omitempty"`
}

type DispatchResponse struct {
	ChildTaskID string          `json:"childTaskId"`
	Status      string          `json:"status"`
	Artifacts   []*a2a.Artifact `json:"artifacts,omitempty"`
	Metadata    map[string]any  `json:"metadata,omitempty"`
}

// HandleManagerRequest validates manager authorization, selects an eligible worker,
// creates a child task, dispatches it, and blocks until terminal or input-required state.
func (s *Service) HandleManagerRequest(ctx context.Context, agent scheduler.AgentKey, _ string, req outbound.A2ARequestPayload) (json.RawMessage, error) {
	if agent.Role != "manager" {
		return nil, ErrForbidden
	}
	ext, err := parseDispatchExtension(req)
	if err != nil {
		return nil, err
	}
	parent, err := s.store.VerifyActiveParentAttempt(ctx, agent, ext.ParentTaskID)
	if err != nil {
		return nil, err
	}
	chain, depth, err := s.store.InspectAncestorChain(ctx, agent.WorkspaceID, parent.ProjectID, parent.TaskID, MaxDispatchDepth)
	if err != nil {
		return nil, err
	}
	if depth >= MaxDispatchDepth {
		return nil, ErrDepthExceeded
	}
	var (
		worker WorkerRecord
		child  scheduler.Task
		res    *billing.Reservation
	)
	if req.TaskID != "" {
		worker, child, res, err = s.prepareResumedChild(ctx, parent, req, ext)
	} else {
		worker, child, res, err = s.prepareNewChild(ctx, parent, chain, req, ext)
	}
	if err != nil {
		return nil, err
	}
	if err := s.executeChild(ctx, worker, child, res, req); err != nil {
		return nil, err
	}
	return s.buildDispatchResponse(ctx, parent.TaskID, worker.AgentID, child.TaskKey)
}

func parseDispatchExtension(req outbound.A2ARequestPayload) (DispatchExtension, error) {
	if req.Operation != "" && req.Operation != "send" && req.Operation != "input" {
		return DispatchExtension{}, ErrInvalidRequest
	}
	var ext DispatchExtension
	if raw, ok := req.Metadata[ManagerDispatchExtURI]; ok && raw != nil {
		b, err := json.Marshal(raw)
		if err != nil || json.Unmarshal(b, &ext) != nil {
			return DispatchExtension{}, ErrInvalidRequest
		}
	}
	if req.ParentTaskID != "" {
		if ext.ParentTaskID != "" && ext.ParentTaskID != req.ParentTaskID {
			return DispatchExtension{}, ErrInvalidRequest
		}
		ext.ParentTaskID = req.ParentTaskID
	}
	if ext.ParentTaskID == "" {
		return DispatchExtension{}, ErrInvalidRequest
	}
	return ext, nil
}

func (s *Service) selectWorker(ctx context.Context, parent ParentTask, chain []string, ext DispatchExtension) (WorkerRecord, error) {
	scopes := dedupScopes(parent.PublicationProjectID, parent.ProjectID)
	if ext.TargetAgentID != "" {
		return s.selectExplicitWorker(ctx, parent, scopes, chain, ext.TargetAgentID)
	}
	candidates, err := s.loadEnrichedWorkers(ctx, parent.WorkspaceID, scopes, parent.PublicationProjectID, outbound.RosterQueryPayload{
		RequiredSkills: ext.RequiredSkills,
		PreferredModel: ext.PreferredModel,
		IncludeOffline: false,
	})
	if err != nil {
		return WorkerRecord{}, err
	}
	sawCycle := false
	for _, c := range candidates {
		if !c.roster.Online || c.roster.AvailableSlots <= 0 || (c.record.ConnectionMode == "direct" && s.direct == nil) {
			continue
		}
		inCycle, err := s.store.AttemptExistsInChain(ctx, parent.WorkspaceID, parent.ProjectID, chain, c.record.AgentID)
		if err != nil {
			return WorkerRecord{}, err
		}
		if inCycle {
			sawCycle = true
			continue
		}
		return c.record, nil
	}
	if sawCycle {
		return WorkerRecord{}, ErrCycleDetected
	}
	return WorkerRecord{}, ErrNoWorkerAvailable
}

func (s *Service) selectExplicitWorker(ctx context.Context, parent ParentTask, scopes, chain []string, targetID string) (WorkerRecord, error) {
	records, err := s.store.ListWorkersInScopes(ctx, parent.WorkspaceID, scopes)
	if err != nil {
		return WorkerRecord{}, err
	}
	var chosen *WorkerRecord
	for i := range records {
		if records[i].AgentID != targetID {
			continue
		}
		if chosen == nil || records[i].ProjectID == parent.PublicationProjectID {
			rec := records[i]
			chosen = &rec
		}
	}
	if chosen == nil {
		return WorkerRecord{}, ErrNoWorkerAvailable
	}
	inCycle, err := s.store.AttemptExistsInChain(ctx, parent.WorkspaceID, parent.ProjectID, chain, chosen.AgentID)
	if err != nil {
		return WorkerRecord{}, err
	}
	if inCycle {
		return WorkerRecord{}, ErrCycleDetected
	}
	return *chosen, nil
}

func (s *Service) prepareNewChild(ctx context.Context, parent ParentTask, chain []string, req outbound.A2ARequestPayload, ext DispatchExtension) (WorkerRecord, scheduler.Task, *billing.Reservation, error) {
	worker, err := s.selectWorker(ctx, parent, chain, ext)
	if err != nil {
		return WorkerRecord{}, scheduler.Task{}, nil, err
	}
	if worker.PubRevision <= 0 || worker.PubAlias == "" {
		return WorkerRecord{}, scheduler.Task{}, nil, ErrNoWorkerAvailable
	}
	if worker.Amount != "" && (s.billing == nil || worker.Currency == "") {
		return WorkerRecord{}, scheduler.Task{}, nil, ErrBudgetExceeded
	}
	ctxID := req.ContextID
	if ctxID == "" {
		ctxID = parent.ContextID
	}
	child := scheduler.Task{
		TaskKey:              scheduler.TaskKey{WorkspaceID: parent.WorkspaceID, ProjectID: parent.ProjectID},
		PublicationProjectID: worker.ProjectID,
		ParentTaskID:         parent.TaskID,
		ClientID:             parent.ClientID,
		Tenant:               parent.Tenant,
		ContextID:            ctxID,
		Alias:                worker.PubAlias,
		Revision:             worker.PubRevision,
	}
	reqs, gate := budgetRequirements(s.billing, worker)
	created, err := s.engine.Submit(ctx, child, extractRequestInput(req), reqs)
	if err != nil {
		return WorkerRecord{}, scheduler.Task{}, nil, err
	}
	if gate == "" {
		return worker, created, nil, nil
	}
	res, err := s.reserveChildBudget(ctx, created, worker, gate)
	if err != nil {
		return WorkerRecord{}, scheduler.Task{}, nil, err
	}
	return worker, created, res, nil
}

func (s *Service) prepareResumedChild(ctx context.Context, parent ParentTask, req outbound.A2ARequestPayload, ext DispatchExtension) (WorkerRecord, scheduler.Task, *billing.Reservation, error) {
	snap, err := s.store.GetTaskSnapshot(ctx, scheduler.TaskKey{
		WorkspaceID: parent.WorkspaceID, ProjectID: parent.ProjectID, TaskID: req.TaskID,
	})
	if err != nil || snap.Task.ParentTaskID != parent.TaskID {
		return WorkerRecord{}, scheduler.Task{}, nil, ErrForbidden
	}
	worker, err := s.resolvePinnedWorker(ctx, parent, snap.Task, ext.TargetAgentID)
	if err != nil {
		return WorkerRecord{}, scheduler.Task{}, nil, err
	}
	updated, err := s.engine.Supplement(ctx, snap.Task, extractRequestInput(req))
	if err != nil {
		return WorkerRecord{}, scheduler.Task{}, nil, err
	}
	resList, _ := s.store.ListOpenReservations(ctx, updated.TaskKey)
	var res *billing.Reservation
	if len(resList) > 0 {
		res = &resList[0]
	}
	return worker, updated, res, nil
}

func (s *Service) resolvePinnedWorker(ctx context.Context, parent ParentTask, task scheduler.Task, targetAgentID string) (WorkerRecord, error) {
	pinnedID, err := s.store.GetLatestAttemptAgent(ctx, task.TaskKey)
	if err != nil {
		return WorkerRecord{}, err
	}
	if targetAgentID != "" && targetAgentID != pinnedID {
		return WorkerRecord{}, ErrInvalidRequest
	}
	pubProj := task.PublicationProjectID
	if pubProj == "" {
		pubProj = task.ProjectID
	}
	records, err := s.store.ListWorkersInScopes(ctx, parent.WorkspaceID, []string{pubProj})
	if err != nil {
		return WorkerRecord{}, err
	}
	for _, rec := range records {
		if rec.AgentID == pinnedID && rec.ProjectID == pubProj {
			return rec, nil
		}
	}
	return WorkerRecord{}, ErrNoWorkerAvailable
}

func (s *Service) executeChild(ctx context.Context, worker WorkerRecord, child scheduler.Task, res *billing.Reservation, req outbound.A2ARequestPayload) error {
	if worker.ConnectionMode == "direct" {
		return s.executeDirectChild(ctx, worker, child, res, req)
	}
	if s.outbound == nil {
		s.abortUnstartedChild(ctx, child, res)
		return ErrNoWorkerAvailable
	}
	evCh, closeSub, err := s.outbound.SubscribeTaskEvents(ctx, child.TaskID)
	if err == nil {
		defer closeSub()
	}
	if err := s.outbound.DispatchTask(ctx, child.TaskKey, worker.ProjectID, worker.AgentID); err != nil {
		s.abortUnstartedChild(ctx, child, res)
		return err
	}
	snap, err := s.waitForChild(ctx, child.TaskKey, evCh)
	if err != nil {
		return err
	}
	s.finalizeReservation(ctx, snap, worker, res)
	return nil
}

func (s *Service) executeDirectChild(ctx context.Context, worker WorkerRecord, child scheduler.Task, res *billing.Reservation, req outbound.A2ARequestPayload) error {
	if s.direct == nil {
		s.abortUnstartedChild(ctx, child, res)
		return ErrNoWorkerAvailable
	}
	var evCh <-chan outbound.TaskEvent
	if s.outbound != nil {
		ch, closeSub, err := s.outbound.SubscribeTaskEvents(ctx, child.TaskID)
		if err == nil {
			defer closeSub()
			evCh = ch
		}
	}
	att, err := s.engine.StartAttempt(ctx, child.TaskKey, worker.ProjectID, worker.AgentID, s.attemptLease)
	if err != nil {
		s.abortUnstartedChild(ctx, child, res)
		return err
	}
	op := "send"
	if req.TaskID != "" {
		op = "input"
	}
	resOut, err := s.direct.RunDirect(ctx, DirectDispatchInput{
		Operation:            op,
		WorkspaceID:          child.WorkspaceID,
		ProjectID:            child.ProjectID,
		PublicationProjectID: worker.ProjectID,
		ParentTaskID:         child.ParentTaskID,
		TaskID:               child.TaskID,
		ContextID:            child.ContextID,
		AttemptID:            att.AttemptID,
		Agent:                worker,
		Message:              req.Message,
		Input:                att.Input,
		Metadata:             req.Metadata,
	})
	workerKey := scheduler.AgentKey{WorkspaceID: child.WorkspaceID, ProjectID: worker.ProjectID, AgentID: worker.AgentID, Role: worker.Role}
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _, _ = s.engine.FinishAttempt(cleanup, workerKey, att.AttemptID, att.Version, scheduler.Failed, json.RawMessage(`{}`))
		s.releaseReservation(cleanup, res)
		return err
	}
	return s.completeDirectAttempt(ctx, workerKey, worker, child, att, resOut, res, evCh)
}

func (s *Service) completeDirectAttempt(ctx context.Context, workerKey scheduler.AgentKey, worker WorkerRecord, child scheduler.Task, att scheduler.Attempt, resOut DirectDispatchResult, res *billing.Reservation, evCh <-chan outbound.TaskEvent) error {
	targetStatus := resOut.Status
	if targetStatus == "" {
		targetStatus = scheduler.Completed
	}
	if targetStatus == scheduler.Working || targetStatus == scheduler.Submitted {
		snap, err := s.waitForChild(ctx, child.TaskKey, evCh)
		if err != nil {
			return err
		}
		s.finalizeReservation(ctx, snap, worker, res)
		return nil
	}
	outJSON := extractDirectOutput(resOut)
	if targetStatus == scheduler.InputRequired {
		_, err := s.engine.PauseForInput(ctx, workerKey, att.AttemptID, att.Version, outJSON)
		return err
	}
	if _, _, err := s.engine.FinishAttempt(ctx, workerKey, att.AttemptID, att.Version, targetStatus, outJSON); err != nil {
		return err
	}
	if targetStatus == scheduler.Completed {
		s.reconcileDirectUsage(ctx, child, worker, att.AttemptID, resOut.Metadata, res)
	} else {
		s.releaseReservation(ctx, res)
	}
	return nil
}

func (s *Service) waitForChild(ctx context.Context, key scheduler.TaskKey, evCh <-chan outbound.TaskEvent) (ChildTaskSnapshot, error) {
	for {
		snap, err := s.store.GetTaskSnapshot(ctx, key)
		if err != nil {
			return ChildTaskSnapshot{}, err
		}
		if isChildReady(snap.Task.Status) {
			return snap, nil
		}
		select {
		case <-ctx.Done():
			return ChildTaskSnapshot{}, ctx.Err()
		case ev, ok := <-evCh:
			if !ok {
				evCh = nil
			} else if isChildReady(scheduler.Status(ev.Status)) || ev.Final {
				continue
			}
		case <-time.After(s.pollInterval):
		}
	}
}

func (s *Service) buildDispatchResponse(ctx context.Context, parentTaskID, workerID string, key scheduler.TaskKey) (json.RawMessage, error) {
	snap, err := s.store.GetTaskSnapshot(ctx, key)
	if err != nil {
		return nil, err
	}
	md := map[string]any{
		"parentTaskId":  parentTaskID,
		"targetAgentId": workerID,
	}
	if snap.Receipt != nil {
		md[scheduler.ReceiptURI] = snap.Receipt
	}
	if snap.Usage != nil {
		md[billing.UsageExtURI] = snap.Usage
	}
	if len(snap.AgentMsg) > 0 && json.Valid(snap.AgentMsg) {
		var msgVal any
		if json.Unmarshal(snap.AgentMsg, &msgVal) == nil {
			md["message"] = msgVal
		}
	}
	resp := DispatchResponse{
		ChildTaskID: snap.Task.TaskID,
		Status:      string(snap.Task.Status),
		Artifacts:   snap.Artifacts,
		Metadata:    md,
	}
	return json.Marshal(resp)
}
