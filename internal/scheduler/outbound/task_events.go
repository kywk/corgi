package outbound

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"maps"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/scheduler"
)

func (h *Hub) handleA2AEvent(ctx context.Context, agent scheduler.AgentKey, sessionVal string, frame Frame) Frame {
	var ev A2AEventPayload
	if len(frame.Payload) == 0 || json.Unmarshal(frame.Payload, &ev) != nil {
		return errorFrame(frame.CorrelationID, "invalid_event", "malformed a2a.event payload")
	}
	attemptID := ev.AttemptID
	if attemptID == "" {
		attemptID = frame.CorrelationID
	}
	meta, err := h.resolveAttemptMeta(ctx, agent, attemptID, ev)
	if err != nil {
		return errorFrame(frame.CorrelationID, "attempt_not_found", err.Error())
	}
	if meta.Session != sessionVal || (ev.TaskID != "" && ev.TaskID != meta.TaskID) {
		return errorFrame(frame.CorrelationID, "forbidden", "attempt mismatch")
	}
	if ev.TaskID == "" {
		ev.TaskID = meta.TaskID
	}
	h.confirmMounts(ctx, meta, ev)
	hideMounts(ev)
	if ev.Status == nil {
		ev.AttemptID = attemptID
		return h.receiveArtifact(ctx, agent, frame.CorrelationID, meta, ev)
	}
	status, ok := NormalizeTaskState(ev.Status.State)
	if !ok {
		return errorFrame(frame.CorrelationID, "invalid_state", "unknown task state")
	}
	if status == scheduler.Working && !h.renewProgress(ctx, agent, meta, ev) {
		return errorFrame(frame.CorrelationID, "renew_failed", "attempt renewal rejected")
	}
	return h.applyTaskState(ctx, agent, frame.CorrelationID, meta, ev, status)
}

type loadConfirmer interface {
	ConfirmLoaded(context.Context, scheduler.Execution, []mount.Loaded) error
}

// confirmMounts runs before the state change, because a final event may carry
// the report. A lost report leaves the record unconfirmed and the task alone.
func (h *Hub) confirmMounts(ctx context.Context, meta attemptMeta, ev A2AEventPayload) {
	engine, ok := h.engine.(loadConfirmer)
	if !ok {
		return
	}
	loaded := mount.Confirmed(ev.Metadata)
	if len(loaded) == 0 && ev.Status != nil && ev.Status.Message != nil {
		loaded = mount.Confirmed(ev.Status.Message.Metadata)
	}
	run := scheduler.Execution{TaskKey: scheduler.TaskKey{WorkspaceID: meta.WorkspaceID, ProjectID: meta.ProjectID, TaskID: meta.TaskID}, AgentID: meta.AgentID, AttemptID: meta.AttemptID}
	if err := engine.ConfirmLoaded(ctx, run, loaded); err != nil {
		slog.WarnContext(ctx, "resource load report was not recorded", "attemptId", meta.AttemptID, "error", err)
	}
}

func hideMounts(ev A2AEventPayload) {
	delete(ev.Metadata, mount.URI)
	mount.Hide(nil, append(ev.Artifacts, ev.Artifact)...)
	if ev.Status != nil {
		mount.Hide(ev.Status.Message)
	}
}

type attemptRenewer interface {
	RenewAttempt(context.Context, scheduler.AttemptRenewal) (time.Time, error)
}

func (h *Hub) renewProgress(ctx context.Context, agent scheduler.AgentKey, meta attemptMeta, ev A2AEventPayload) bool {
	// LP clients do not echo the server-side registration generation.
	if ev.AttemptID == "" || ev.Version <= 0 || ev.Final || strings.HasPrefix(meta.Session, "lp:") {
		return true
	}
	engine, ok := h.engine.(attemptRenewer)
	if !ok {
		return true
	}
	// The metadata TTL tracks the lease plus one minute of reaper grace.
	// Recheck the binding on every frame, but renew only in the latter half.
	remaining, err := h.redis.PTTL(ctx, h.keys.attempt(meta.AttemptID)).Result()
	if err != nil || remaining <= time.Minute {
		return false
	}
	if remaining > time.Minute+h.attemptLease/2 {
		return true
	}
	current, err := h.redis.Get(ctx, h.keys.session(agent.WorkspaceID, agent.ProjectID, agent.AgentID)).Result()
	if err != nil || current != meta.Session {
		return false
	}
	_, err = engine.RenewAttempt(ctx, scheduler.AttemptRenewal{Agent: agent, AttemptID: meta.AttemptID, Version: meta.Version, Lease: h.attemptLease})
	if err != nil {
		return false
	}
	ttl := h.attemptLease + time.Minute
	if ok, err := h.redis.Expire(ctx, h.keys.attempt(meta.AttemptID), ttl).Result(); err != nil || !ok {
		return false
	}
	return h.redis.Expire(ctx, h.keys.artifacts(meta.AttemptID), ttl).Err() == nil
}

func (h *Hub) applyTaskState(ctx context.Context, agent scheduler.AgentKey, corrID string, meta attemptMeta, ev A2AEventPayload, status scheduler.Status) Frame {
	if status == scheduler.Working || status == scheduler.Submitted {
		if ev.Artifact != nil {
			h.bufferArtifact(ctx, meta.AttemptID, ev.Artifact)
		}
		_ = h.publishTaskEvent(ctx, TaskEvent{
			TaskID: meta.TaskID, ContextID: ev.ContextID, AttemptID: meta.AttemptID,
			Status: string(status), Artifact: ev.Artifact, Append: ev.Append,
			LastChunk: ev.LastChunk, Metadata: ev.Metadata, Timestamp: time.Now().UTC(),
		})
		return ackFrame(corrID, AckPayload{AttemptID: meta.AttemptID, TaskID: meta.TaskID, Status: string(status)})
	}
	if status == scheduler.InputRequired {
		return h.pauseAttempt(ctx, agent, corrID, meta, ev)
	}
	if status == scheduler.Completed {
		return h.completeAttempt(ctx, agent, corrID, meta, ev)
	}
	parts := extractMessageParts(ev.Status, ev.Output)
	if _, _, err := h.engine.FinishAttempt(ctx, agent, meta.AttemptID, meta.Version, status, parts); err != nil {
		return errorFrame(corrID, "finish_failed", err.Error())
	}
	_, _ = h.returnCapacity(ctx, agent, meta, true)
	_ = h.publishTaskEvent(ctx, TaskEvent{
		TaskID: meta.TaskID, ContextID: ev.ContextID, AttemptID: meta.AttemptID,
		Status: string(status), Final: true, Metadata: ev.Metadata, Timestamp: time.Now().UTC(),
	})
	return ackFrame(corrID, AckPayload{AttemptID: meta.AttemptID, TaskID: meta.TaskID, Status: string(status)})
}

func (h *Hub) pauseAttempt(ctx context.Context, agent scheduler.AgentKey, corrID string, meta attemptMeta, ev A2AEventPayload) Frame {
	parts := extractMessageParts(ev.Status, ev.Output)
	if _, err := h.engine.PauseForInput(ctx, agent, meta.AttemptID, meta.Version, parts); err != nil {
		return errorFrame(corrID, "pause_failed", err.Error())
	}
	_, _ = h.returnCapacity(ctx, agent, meta, true)
	_ = h.publishTaskEvent(ctx, TaskEvent{
		TaskID: meta.TaskID, ContextID: ev.ContextID, AttemptID: meta.AttemptID,
		Status: string(scheduler.InputRequired), Final: true, Metadata: ev.Metadata, Timestamp: time.Now().UTC(),
	})
	return ackFrame(corrID, AckPayload{AttemptID: meta.AttemptID, TaskID: meta.TaskID, Status: string(scheduler.InputRequired)})
}

func (h *Hub) completeAttempt(ctx context.Context, agent scheduler.AgentKey, corrID string, meta attemptMeta, ev A2AEventPayload) Frame {
	artifacts := h.collectArtifacts(ctx, meta.AttemptID, ev)
	outputJSON, err := h.persistFileArtifactsAndExtractJSON(ctx, meta, ev, artifacts)
	if err != nil {
		return errorFrame(corrID, "artifact_error", err.Error())
	}
	_, receipt, err := h.engine.CompleteAttempt(ctx, agent, scheduler.Completion{
		AttemptID: meta.AttemptID, Version: meta.Version, Output: outputJSON, Record: h.usageRecord(meta, ev, artifacts),
	})
	if err != nil {
		return errorFrame(corrID, "finish_failed", err.Error())
	}
	_, _ = h.returnCapacity(ctx, agent, meta, true)

	eventMeta := map[string]any{}
	maps.Copy(eventMeta, ev.Metadata)
	if receipt != nil {
		eventMeta[scheduler.ReceiptURI] = receipt
	}
	_ = h.publishTaskEvent(ctx, TaskEvent{
		TaskID: meta.TaskID, ContextID: ev.ContextID, AttemptID: meta.AttemptID,
		Status: string(scheduler.Completed), Final: true, Metadata: eventMeta, Timestamp: time.Now().UTC(),
	})
	return ackFrame(corrID, AckPayload{AttemptID: meta.AttemptID, TaskID: meta.TaskID, Status: string(scheduler.Completed)})
}

func (h *Hub) persistFileArtifactsAndExtractJSON(ctx context.Context, meta attemptMeta, ev A2AEventPayload, artifacts []*a2a.Artifact) (json.RawMessage, error) {
	var out attemptOutput
	for _, art := range artifacts {
		if art == nil {
			continue
		}
		for _, p := range art.Parts {
			if raw := out.add(p); raw != nil {
				if err := h.storeRawArtifact(ctx, meta, raw, p.MediaType); err != nil {
					return nil, err
				}
			}
		}
	}
	return out.json(ev)
}

type attemptOutput struct {
	data []any
	text []map[string]string
}

// add returns the content of a raw part, which must be stored as a file.
func (o *attemptOutput) add(p *a2a.Part) a2a.Raw {
	if p == nil {
		return nil
	}
	switch c := p.Content.(type) {
	case a2a.Data:
		o.data = append(o.data, c.Value)
	case a2a.Text:
		o.text = append(o.text, map[string]string{"text": string(c)})
	case a2a.Raw:
		if c == nil {
			return a2a.Raw{}
		}
		return c
	}
	return nil
}

// json prefers the output the Agent declared over the parts it sent.
func (o attemptOutput) json(ev A2AEventPayload) (json.RawMessage, error) {
	switch {
	case len(ev.Output) > 0 && json.Valid(ev.Output):
		return ev.Output, nil
	case len(o.data) == 1 && len(o.text) == 0:
		return json.Marshal(o.data[0])
	case len(o.data) > 0:
		return json.Marshal(o.data)
	case len(o.text) > 0:
		return json.Marshal(o.text)
	case ev.Status != nil && ev.Status.Message != nil:
		return extractMessageParts(ev.Status, nil), nil
	}
	return json.RawMessage(`{}`), nil
}

func (h *Hub) storeRawArtifact(ctx context.Context, meta attemptMeta, raw []byte, mediaType string) error {
	if h.objects == nil || h.tasks == nil {
		return nil
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	if err := h.objects.Put(ctx, digest, raw); err != nil {
		return err
	}
	return h.tasks.RecordFileArtifact(ctx, scheduler.TaskKey{
		WorkspaceID: meta.WorkspaceID, ProjectID: meta.ProjectID, TaskID: meta.TaskID,
	}, rand.Text(), digest, digest, mediaType)
}

// receiveArtifact buffers a partial result until the attempt completes.
func (h *Hub) receiveArtifact(ctx context.Context, agent scheduler.AgentKey, corrID string, meta attemptMeta, ev A2AEventPayload) Frame {
	if ev.Artifact == nil {
		return errorFrame(corrID, "invalid_event", "status or artifact is required")
	}
	if !h.renewProgress(ctx, agent, meta, ev) {
		return errorFrame(corrID, "renew_failed", "attempt renewal rejected")
	}
	h.bufferArtifact(ctx, ev.AttemptID, ev.Artifact)
	_ = h.publishTaskEvent(ctx, TaskEvent{
		TaskID: ev.TaskID, ContextID: ev.ContextID, AttemptID: ev.AttemptID,
		Artifact: ev.Artifact, Append: ev.Append, LastChunk: ev.LastChunk,
		Metadata: ev.Metadata, Timestamp: time.Now().UTC(),
	})
	return ackFrame(corrID, AckPayload{AttemptID: ev.AttemptID, TaskID: ev.TaskID, Status: "working"})
}

// usageRecord returns nil without a valid report, which leaves no ledger entry.
func (h *Hub) usageRecord(meta attemptMeta, ev A2AEventPayload, artifacts []*a2a.Artifact) func(context.Context, pgx.Tx) {
	if h.billing == nil {
		return nil
	}
	var md map[string]any
	if len(ev.Metadata) > 0 && ev.Metadata[billing.UsageExtURI] != nil {
		md = ev.Metadata
	} else if ev.Status != nil && ev.Status.Message != nil && ev.Status.Message.Metadata[billing.UsageExtURI] != nil {
		md = ev.Status.Message.Metadata
	} else {
		for _, a := range artifacts {
			if a != nil && a.Metadata[billing.UsageExtURI] != nil {
				md = a.Metadata
			}
		}
	}
	report, ok, err := billing.ParseUsageExtension(md)
	if !ok || err != nil {
		return nil
	}
	task := billing.Task{WorkspaceID: meta.WorkspaceID, ProjectID: meta.ProjectID, TaskID: meta.TaskID}
	return func(ctx context.Context, tx pgx.Tx) {
		h.billing.RecordUsage(ctx, tx, task, meta.AgentID, meta.AttemptID, *report)
	}
}

func newAttemptMeta(att scheduler.Attempt, pubProj, session string) attemptMeta {
	return attemptMeta{
		Session: session, WorkspaceID: att.WorkspaceID, ProjectID: att.ProjectID, PublicationProjectID: pubProj,
		TaskID: att.TaskID, AttemptID: att.AttemptID, AgentID: att.AgentID, Version: att.Version,
	}
}

func (h *Hub) storeAttemptMeta(ctx context.Context, att scheduler.Attempt, pubProj, session string) error {
	b, err := json.Marshal(newAttemptMeta(att, pubProj, session))
	if err != nil {
		return err
	}
	return h.redis.Set(ctx, h.keys.attempt(att.AttemptID), string(b), h.attemptLease+time.Minute).Err()
}

func (h *Hub) resolveAttemptMeta(ctx context.Context, agent scheduler.AgentKey, attemptID string, ev A2AEventPayload) (attemptMeta, error) {
	if attemptID == "" {
		return attemptMeta{}, ErrInvalidPayload
	}
	raw, err := h.redis.Get(ctx, h.keys.attempt(attemptID)).Bytes()
	var meta attemptMeta
	if err != nil || json.Unmarshal(raw, &meta) != nil || meta.Session == "" || meta.AttemptID != attemptID {
		return attemptMeta{}, ErrInvalidPayload
	}
	if meta.WorkspaceID != agent.WorkspaceID || meta.PublicationProjectID != agent.ProjectID || meta.AgentID != agent.AgentID || (ev.Version > 0 && ev.Version != meta.Version) {
		return attemptMeta{}, ErrUnauthorized
	}
	return meta, nil
}

func (h *Hub) bufferArtifact(ctx context.Context, attemptID string, art *a2a.Artifact) {
	b, err := json.Marshal(art)
	if err != nil {
		return
	}
	k := h.keys.artifacts(attemptID)
	_ = h.redis.RPush(ctx, k, string(b)).Err()
	_ = h.redis.Expire(ctx, k, h.attemptLease+time.Minute).Err()
}

func (h *Hub) collectArtifacts(ctx context.Context, attemptID string, ev A2AEventPayload) []*a2a.Artifact {
	var out []*a2a.Artifact
	if len(ev.Artifacts) > 0 {
		return ev.Artifacts
	}
	items, err := h.redis.LRange(ctx, h.keys.artifacts(attemptID), 0, -1).Result()
	if err == nil {
		for _, item := range items {
			var a a2a.Artifact
			if json.Unmarshal([]byte(item), &a) == nil {
				out = append(out, &a)
			}
		}
	}
	if ev.Artifact != nil {
		out = append(out, ev.Artifact)
	}
	return out
}

func extractMessageParts(st *EventStatus, fallback json.RawMessage) json.RawMessage {
	if len(fallback) > 0 && json.Valid(fallback) {
		return fallback
	}
	if st != nil && st.Message != nil && len(st.Message.Parts) > 0 {
		if b, err := json.Marshal(st.Message.Parts); err == nil {
			return b
		}
	}
	return json.RawMessage(`{}`)
}
