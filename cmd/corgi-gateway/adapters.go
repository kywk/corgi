package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"time"

	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

type outboundDispatcherAdapter struct{ hub *outbound.Hub }

func (a outboundDispatcherAdapter) Available(ctx context.Context, ws, proj, agentID string) (bool, error) {
	st, online, err := a.hub.RuntimeState(ctx, ws, proj, agentID)
	return online && st.AvailableSlots > 0, err
}

func (a outboundDispatcherAdapter) DispatchTask(ctx context.Context, task scheduler.Task) error {
	return a.hub.WakeOne(ctx, task.TaskKey)
}

type outboundEventsAdapter struct{ hub *outbound.Hub }

func (a outboundEventsAdapter) SubscribeTaskEvents(ctx context.Context, taskID string) (<-chan struct{}, func(), error) {
	ch, cancel, err := a.hub.SubscribeTaskEvents(ctx, taskID)
	if err != nil {
		return nil, nil, err
	}
	sig := make(chan struct{}, 16)
	go func() {
		defer close(sig)
		for range ch {
			select {
			case sig <- struct{}{}:
			default:
			}
		}
	}()
	return sig, cancel, nil
}

type groupRepo struct{ cat catalog.Store }

func toCPGroup(g catalog.GroupInfo, p catalog.Publication) cp.AgentGroupDTO {
	return cp.AgentGroupDTO{
		ID: g.ID, Revision: g.Revision, Enabled: g.Enabled,
		Published: p.Live, PublicationRevision: max(p.Revision, 1), PublishableRevision: p.Publishable,
		Alias: g.Alias, Name: g.Name, AgentIDs: g.AgentIDs,
	}
}

func (r groupRepo) ListGroups(ctx context.Context, q catalog.Scope) ([]cp.AgentGroupDTO, error) {
	items, err := r.cat.ListGroups(ctx, q)
	if err != nil {
		return nil, err
	}
	published, err := r.cat.Publications(ctx, q, "")
	if err != nil {
		return nil, err
	}
	out := make([]cp.AgentGroupDTO, 0, len(items))
	for _, item := range items {
		out = append(out, toCPGroup(item, published[item.Alias]))
	}
	return out, nil
}

func (r groupRepo) GetGroup(ctx context.Context, q catalog.Scope, id string) (cp.AgentGroupDTO, error) {
	g, err := r.cat.GetGroup(ctx, q, id)
	if err != nil {
		return cp.AgentGroupDTO{}, err
	}
	return r.withPublication(ctx, q, g)
}

func (r groupRepo) UpdateGroup(ctx context.Context, q catalog.Scope, id string, expectedRev int64, draft cp.AgentGroupDraft) (cp.AgentGroupDTO, error) {
	g, err := r.cat.UpdateGroup(ctx, q, id, expectedRev, catalog.GroupDraft{
		Alias: draft.Alias, Name: draft.Name, AgentIDs: draft.AgentIDs,
	})
	if err != nil {
		return cp.AgentGroupDTO{}, err
	}
	return r.withPublication(ctx, q, g)
}

func (r groupRepo) withPublication(ctx context.Context, q catalog.Scope, g catalog.GroupInfo) (cp.AgentGroupDTO, error) {
	published, err := r.cat.Publications(ctx, q, g.Alias)
	return toCPGroup(g, published[g.Alias]), err
}

type reviewRepo struct {
	cat catalog.Store
	gov governance.Store
}

func (r reviewRepo) ResolveTargetAlias(ctx context.Context, q catalog.Scope, targetType, targetID string) (string, error) {
	return r.cat.ResolveTargetAlias(ctx, q, targetType, targetID)
}

func (r reviewRepo) ListReviews(ctx context.Context, q catalog.Scope) ([]cp.ReleaseReviewDTO, error) {
	items, err := r.gov.ListReviews(ctx, q.WorkspaceID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	asked := []catalog.Snapshot{}
	for _, it := range items {
		if it.Status == "pending" { // Afterwards the comparison means nothing.
			asked = append(asked, catalog.Snapshot{Alias: it.Alias, Revision: it.Request.Revision})
		}
	}
	mounts, err := r.cat.MountChanges(ctx, q, asked)
	if err != nil {
		return nil, err
	}
	out := make([]cp.ReleaseReviewDTO, 0, len(items))
	for _, it := range items {
		var changes []catalog.MountChange
		if it.Status == "pending" {
			changes = mounts[catalog.Snapshot{Alias: it.Alias, Revision: it.Request.Revision}]
		}
		out = append(out, cp.ReleaseReviewDTO{
			ReviewID: it.ReviewID,
			Request: cp.ReviewRequestDTO{
				TargetType: it.Request.TargetType,
				TargetID:   it.Request.TargetID,
				Revision:   it.Request.Revision,
				Action:     it.Request.Action,
				Reason:     it.Request.Reason,
			},
			RequestedBy: it.RequestedBy,
			Status:      it.Status,
			RequestedAt: it.RequestedAt.UTC(),
			ReviewedBy:  it.ReviewedBy,
			ReviewedAt:  utc(it.ReviewedAt),
			Decision:    it.Decision,
			Mounts:      changes,
		})
	}
	return out, nil
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := t.UTC()
	return &v
}

type children struct{ store catalog.SubprojectStore }

func toSubprojectCaller(c cp.Caller) catalog.SubprojectCaller {
	return catalog.SubprojectCaller{
		WorkspaceID: c.WorkspaceID, ClientID: c.ClientID, ProjectID: c.ProjectID,
		KeyID: c.KeyID, Aliases: c.Aliases, CanCreate: c.CanCreate,
	}
}

func toCPChild(s catalog.Subproject) cp.Child {
	agents := make([]cp.AgentStatus, len(s.Agents))
	for i, a := range s.Agents {
		agents[i] = cp.AgentStatus{Alias: a.Alias, Enabled: a.Enabled, Available: a.Available}
	}
	return cp.Child{Project: s.Project, Rename: s.Rename, Archive: s.Archive, Agents: agents}
}

func mapCatalogErr(err error) error {
	if errors.Is(err, catalog.ErrDenied) {
		return identity.ErrDenied
	}
	return err
}

func (s children) Get(ctx context.Context, c cp.Caller, id string) (cp.Child, error) {
	sub, err := s.store.Get(ctx, toSubprojectCaller(c), id)
	return toCPChild(sub), mapCatalogErr(err)
}

func (s children) List(ctx context.Context, c cp.Caller, f cp.Filter) ([]cp.Child, string, error) {
	items, next, err := s.store.List(ctx, toSubprojectCaller(c), catalog.SubprojectFilter{
		ExternalProjectID: f.ExternalProjectID, Status: f.Status, Cursor: f.Cursor, Limit: f.Limit,
	})
	if err != nil {
		return nil, "", mapCatalogErr(err)
	}
	out := make([]cp.Child, 0, len(items))
	for _, it := range items {
		out = append(out, toCPChild(it))
	}
	return out, next, nil
}

func (s children) Create(ctx context.Context, c cp.Caller, key, external, name string) (cp.Child, bool, error) {
	sub, created, err := s.store.Create(ctx, toSubprojectCaller(c), key, external, name)
	return toCPChild(sub), created, mapCatalogErr(err)
}

func (s children) Rename(ctx context.Context, c cp.Caller, id string, v int64, name string) (cp.Child, error) {
	sub, err := s.store.Rename(ctx, toSubprojectCaller(c), id, v, name)
	return toCPChild(sub), mapCatalogErr(err)
}

func (s children) Archive(ctx context.Context, c cp.Caller, id string, v int64, reason string) (cp.Child, error) {
	sub, err := s.store.Archive(ctx, toSubprojectCaller(c), id, v, reason)
	return toCPChild(sub), mapCatalogErr(err)
}

type costBudgetRepo struct{ g gateway }

func (r costBudgetRepo) ListCosts(ctx context.Context, actor string, q url.Values) (any, error) {
	if r.g.billing == nil {
		return nil, billing.ErrInvalid
	}
	wsIDs, err := r.resolveWorkspaces(ctx, actor, q.Get("workspaceId"))
	if err != nil {
		return nil, err
	}
	filter, err := parseCostFilter(wsIDs, q)
	if err != nil {
		return nil, err
	}
	return r.g.billing.ListCosts(ctx, filter)
}

func (r costBudgetRepo) resolveWorkspaces(ctx context.Context, actor, ws string) ([]string, error) {
	if ws != "" {
		return []string{ws}, nil
	}
	scopes, err := r.g.scopes(ctx, actor)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(scopes))
	wsIDs := make([]string, 0, len(scopes))
	for _, s := range scopes {
		if _, ok := seen[s.WorkspaceID]; !ok {
			seen[s.WorkspaceID] = struct{}{}
			wsIDs = append(wsIDs, s.WorkspaceID)
		}
	}
	return wsIDs, nil
}

func parseCostFilter(wsIDs []string, q url.Values) (billing.CostFilter, error) {
	f := billing.CostFilter{
		WorkspaceIDs: wsIDs, ProjectID: q.Get("projectId"), TaskID: q.Get("taskId"),
		AgentID: q.Get("agentId"), Currency: q.Get("currency"),
	}
	if v := q.Get("from"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return f, billing.ErrInvalid
		}
		f.From = t.UTC()
	}
	if v := q.Get("before"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return f, billing.ErrInvalid
		}
		f.Before = t.UTC()
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			return f, billing.ErrInvalid
		}
		f.Limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return f, billing.ErrInvalid
		}
		f.Offset = n
	}
	return f, nil
}

func (r costBudgetRepo) GetTaskBudget(ctx context.Context, ws string, q url.Values) (any, error) {
	if r.g.billing == nil {
		return nil, billing.ErrInvalid
	}
	return r.g.billing.GetTaskBudget(ctx, billing.TaskBudgetQuery{
		WorkspaceID: ws, Scope: q.Get("scope"), SubjectID: q.Get("subjectId"),
		Period: q.Get("period"), Currency: q.Get("currency"),
	})
}

func (r costBudgetRepo) PutTaskBudget(ctx context.Context, ws string, body json.RawMessage) (any, error) {
	if r.g.billing == nil {
		return nil, billing.ErrInvalid
	}
	var req struct {
		Scope, SubjectID, Period, Currency, Mode, LimitMicros, Reason string
		ExpectedVersion                                               int64
	}
	if json.Unmarshal(body, &req) != nil {
		return nil, billing.ErrInvalid
	}
	var clientID string
	if req.Scope == "key" {
		var err error
		clientID, err = r.g.ids.LookupAPIKeyClient(ctx, ws, req.SubjectID)
		if err != nil {
			return nil, err
		}
	}
	return r.g.billing.PutTaskBudget(ctx, billing.TaskBudgetInput{
		WorkspaceID: ws, Scope: req.Scope, SubjectID: req.SubjectID, ClientID: clientID,
		Period: req.Period, Currency: req.Currency, Mode: req.Mode, LimitMicros: req.LimitMicros,
		ExpectedVersion: req.ExpectedVersion, Reason: req.Reason,
	})
}

func (r costBudgetRepo) PutCostBudget(ctx context.Context, q catalog.Scope, currency string, body json.RawMessage) (any, error) {
	if r.g.billing == nil {
		return nil, billing.ErrInvalid
	}
	var req struct {
		ExpectedVersion            int64
		Period, Mode               string
		WarningMicros, LimitMicros string
	}
	if json.Unmarshal(body, &req) != nil {
		return nil, billing.ErrInvalid
	}
	return r.g.billing.PutCostBudget(ctx, billing.CostBudgetInput{
		WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, Currency: currency,
		ExpectedVersion: req.ExpectedVersion, Period: req.Period, Mode: req.Mode,
		WarningMicros: req.WarningMicros, LimitMicros: req.LimitMicros,
	})
}
