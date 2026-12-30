package a2a

import (
	"context"
	"maps"
	"slices"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/protocol"
)

type directStreamAcc struct {
	s             *dispatch
	p             Route
	msg           protocol.Message
	attach        attachFunc
	local         protocol.Task
	initialized   bool
	upstreamTask  sdk.TaskID
	upstreamCtx   string
	artifacts     map[sdk.ArtifactID]*sdk.Artifact
	artifactOrder []sdk.ArtifactID
	meta          map[string]any
}

func (a *directStreamAcc) handle(ctx context.Context, ev sdk.Event, yield func(sdk.Event, error) bool) bool {
	info := ev.TaskInfo()
	if info.TaskID != "" {
		a.upstreamTask = info.TaskID
	}
	if info.ContextID != "" {
		a.upstreamCtx = info.ContextID
	}
	a.observe(ev)

	switch v := ev.(type) {
	case *sdk.Message:
		return a.handleMessage(ctx, v, yield)
	case *sdk.Task:
		return a.handleTask(ctx, v, yield)
	case *sdk.TaskArtifactUpdateEvent:
		return a.handleArtifact(ctx, v, yield)
	case *sdk.TaskStatusUpdateEvent:
		return a.handleStatus(ctx, v, yield)
	default:
		return true
	}
}

// observe keeps the metadata for the final record. Reports of loaded resources
// may be spread over several events. Mount metadata is then removed, because an
// upstream may echo the message with its content and consumers must not see it.
func (a *directStreamAcc) observe(ev sdk.Event) {
	parts := []map[string]any{ev.Meta()}
	switch v := ev.(type) {
	case *sdk.Task:
		parts = append(parts, messageMeta(v.Status.Message))
		mount.Hide(nil, v.Artifacts...)
		for _, m := range v.History {
			mount.Hide(m)
		}
	case *sdk.TaskStatusUpdateEvent:
		parts = append(parts, messageMeta(v.Status.Message))
	case *sdk.TaskArtifactUpdateEvent:
		mount.Hide(nil, v.Artifact)
	}
	loaded := mount.Confirmed(a.meta)
	for _, meta := range parts {
		for _, l := range mount.Confirmed(meta) {
			if !slices.Contains(loaded, l) {
				loaded = append(loaded, l)
			}
		}
		delete(meta, mount.URI)
		maps.Copy(a.meta, meta)
	}
	a.meta = mount.Report(a.meta, loaded)
}

func messageMeta(m *sdk.Message) map[string]any {
	if m == nil {
		return nil
	}
	return m.Metadata
}

func (a *directStreamAcc) handleMessage(ctx context.Context, m *sdk.Message, yield func(sdk.Event, error) bool) bool {
	record := *m
	record.Metadata = a.meta
	t, err := a.persist(ctx, &record)
	if err != nil {
		yield(nil, apiError(err))
		return false
	}
	out := &sdk.Task{
		ID:        sdk.TaskID(t.ID),
		ContextID: t.ContextID,
		Status:    sdk.TaskStatus{State: sdk.TaskStateCompleted},
	}
	if len(m.Parts) > 0 {
		out.Artifacts = []*sdk.Artifact{{ID: "result", Parts: m.Parts}}
	}
	if err := a.applyAttach(ctx, t, out); err != nil {
		yield(nil, err)
		return false
	}
	return yield(out, nil)
}

func (a *directStreamAcc) handleTask(ctx context.Context, t *sdk.Task, yield func(sdk.Event, error) bool) bool {
	for _, art := range t.Artifacts {
		a.recordArtifact(art)
	}
	if isDoneA2AState(t.Status.State) {
		return a.finishTask(ctx, t, yield)
	}
	local, err := a.ensureWorking(ctx)
	if err != nil {
		yield(nil, apiError(err))
		return false
	}
	return yield(localTask(t, local), nil)
}

// localTask replaces upstream IDs with the Gateway's own.
func localTask(t *sdk.Task, local protocol.Task) *sdk.Task {
	out := *t
	out.ID, out.ContextID = sdk.TaskID(local.ID), local.ContextID
	return &out
}

// finishTask sends the whole task when it is the first event, or otherwise the
// artifacts and final status that the client has not seen.
func (a *directStreamAcc) finishTask(ctx context.Context, t *sdk.Task, yield func(sdk.Event, error) bool) bool {
	started := a.initialized
	synth := *t
	synth.Artifacts = a.orderedArtifacts()
	synth.Metadata = a.meta
	local, err := a.persist(ctx, &synth)
	if err != nil {
		yield(nil, apiError(err))
		return false
	}
	if !started {
		out := localTask(t, local)
		if err := a.applyAttach(ctx, local, out); err != nil {
			yield(nil, err)
			return false
		}
		return yield(out, nil)
	}
	for _, art := range synth.Artifacts {
		if !yield(&sdk.TaskArtifactUpdateEvent{TaskID: sdk.TaskID(local.ID), ContextID: local.ContextID, Artifact: art, LastChunk: true}, nil) {
			return false
		}
	}
	ev := &sdk.TaskStatusUpdateEvent{TaskID: sdk.TaskID(local.ID), ContextID: local.ContextID, Status: t.Status}
	if err := a.attachStatus(ctx, local, ev); err != nil {
		yield(nil, err)
		return false
	}
	return yield(ev, nil)
}

func (a *directStreamAcc) handleArtifact(ctx context.Context, ev *sdk.TaskArtifactUpdateEvent, yield func(sdk.Event, error) bool) bool {
	a.recordArtifact(ev.Artifact)
	local, err := a.ensureWorking(ctx)
	if err != nil {
		yield(nil, apiError(err))
		return false
	}
	out := *ev
	out.TaskID = sdk.TaskID(local.ID)
	out.ContextID = local.ContextID
	return yield(&out, nil)
}

func (a *directStreamAcc) handleStatus(ctx context.Context, ev *sdk.TaskStatusUpdateEvent, yield func(sdk.Event, error) bool) bool {
	local, err := a.ensureWorking(ctx)
	if err != nil {
		yield(nil, apiError(err))
		return false
	}
	out := *ev
	out.TaskID = sdk.TaskID(local.ID)
	out.ContextID = local.ContextID
	if isDoneA2AState(ev.Status.State) {
		synth := &sdk.Task{
			ID:        a.upstreamTask,
			ContextID: a.upstreamCtx,
			Status:    ev.Status,
			Artifacts: a.orderedArtifacts(),
			Metadata:  a.meta,
		}
		local, err = a.persist(ctx, synth)
		if err != nil {
			yield(nil, apiError(err))
			return false
		}
		if err := a.attachStatus(ctx, local, &out); err != nil {
			yield(nil, err)
			return false
		}
	}
	return yield(&out, nil)
}

func (a *directStreamAcc) ensureWorking(ctx context.Context) (protocol.Task, error) {
	if a.initialized {
		return a.local, nil
	}
	if a.local.ID != "" {
		a.initialized = true
		return a.local, nil
	}
	taskID := a.upstreamTask
	if taskID == "" {
		taskID = "stream"
	}
	ctxID := a.upstreamCtx
	if ctxID == "" {
		ctxID = "stream"
	}
	return a.persist(ctx, &sdk.Task{ID: taskID, ContextID: ctxID, Status: sdk.TaskStatus{State: sdk.TaskStateWorking}, Metadata: a.meta})
}

func (a *directStreamAcc) persist(ctx context.Context, res sdk.SendMessageResult) (protocol.Task, error) {
	msg := a.msg
	if a.local.ID != "" {
		msg.TaskID = a.local.ID
		msg.ContextID = a.local.ContextID
	}
	local, err := a.s.recordRemote(ctx, a.p, msg, res)
	if err != nil {
		return protocol.Task{}, err
	}
	a.local = local
	a.initialized = true
	return local, nil
}

func (a *directStreamAcc) applyAttach(ctx context.Context, local protocol.Task, out *sdk.Task) error {
	if a.attach == nil {
		return nil
	}
	return a.attach(ctx, local, out)
}

func (a *directStreamAcc) attachStatus(ctx context.Context, local protocol.Task, ev *sdk.TaskStatusUpdateEvent) error {
	if a.attach == nil {
		return nil
	}
	var holder sdk.Task
	if err := a.attach(ctx, local, &holder); err != nil {
		return err
	}
	if len(holder.Metadata) > 0 {
		if ev.Metadata == nil {
			ev.Metadata = map[string]any{}
		}
		maps.Copy(ev.Metadata, holder.Metadata)
	}
	return nil
}

func (a *directStreamAcc) recordArtifact(art *sdk.Artifact) {
	if art == nil {
		return
	}
	id := art.ID
	if cur, ok := a.artifacts[id]; ok {
		cur.Parts = append(cur.Parts, art.Parts...)
		return
	}
	cp := *art
	cp.Parts = append(sdk.ContentParts(nil), art.Parts...)
	a.artifacts[id] = &cp
	a.artifactOrder = append(a.artifactOrder, id)
}

func (a *directStreamAcc) orderedArtifacts() []*sdk.Artifact {
	out := make([]*sdk.Artifact, 0, len(a.artifactOrder))
	for _, id := range a.artifactOrder {
		out = append(out, a.artifacts[id])
	}
	return out
}

func isDoneA2AState(s sdk.TaskState) bool {
	switch s {
	case sdk.TaskStateCompleted, sdk.TaskStateFailed, sdk.TaskStateCanceled, sdk.TaskStateRejected, sdk.TaskStateInputRequired, sdk.TaskStateAuthRequired:
		return true
	default:
		return false
	}
}
