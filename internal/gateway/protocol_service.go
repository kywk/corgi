package gateway

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/protocol"
)

type protocolService struct {
	receipts []func() error
	g        *Gateway
	r        *http.Request
}

var _ protocol.Service = (*protocolService)(nil)

// Every operation is a separate transaction. Long polls never retain a lock.
func (s *protocolService) run(ctx context.Context, action string, fn func(*operation) error) error {
	_, err := s.g.execute(s.r.WithContext(ctx), gateConsumer, action, func(op *operation) (reply, error) { return reply{}, fn(op) })
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errUnauthenticated):
		return protocol.ErrAuth
	case errors.Is(err, errNotFound), errors.Is(err, sql.ErrNoRows):
		return protocol.ErrMissing
	case errors.Is(err, errConflict):
		return protocol.ErrInvalid
	case errors.Is(err, errState):
		return protocol.ErrState
	}
	var fault *apiError
	if errors.As(err, &fault) {
		switch fault.status {
		case 400:
			return protocol.ErrInvalid
		case 403:
			return protocol.ErrDenied
		}
	}
	return err
}

func (s *protocolService) Discover(ctx context.Context, alias string) (pubs []protocol.Publication, err error) {
	err = s.run(ctx, "", func(op *operation) error {
		p := op.actor
		entries, e := op.effectivePublications(Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ProjectID}, alias)
		if e != nil {
			return e
		}
		for _, entry := range entries {
			if !p.allows("discover", entry.Alias) {
				continue
			}
			c := entry.Contract
			push, e := op.pushAvailable(entry.Alias)
			if e != nil {
				return e
			}
			pubs = append(pubs, protocol.Publication{Alias: entry.Alias, ToolName: entry.ToolName, Capability: c.capability(), Version: fmt.Sprintf("%s.%d", c.ID, c.Version), Input: c.Input, Output: c.Output, Streaming: c.Capabilities["streaming"], Cancel: c.Capabilities["cancel"] && p.allows("cancel", entry.Alias), MultiTurn: c.Capabilities["multi_turn"], InputRequired: c.Capabilities["input_required"], Timeout: time.Duration(c.Timeout) * time.Second, Push: push})
		}
		if alias != "" && len(pubs) == 0 {
			return errNotFound
		}
		return nil
	})
	return
}

const protocolTaskFrom = ` FROM gateway_tasks t JOIN gateway_publications p
 ON (p.workspace_id,p.project_id,p.id)=(t.workspace_id,t.project_id,t.publication_id)
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.consumer_id=$3 AND t.principal_id=$4 AND p.enabled AND ($5='' OR p.alias=$5)`
const protocolTaskColumns = `t.id,t.a2a_context_id,p.alias,t.status,t.reason_code,t.created_at,t.updated_at,t.version`

func protocolArgs(p principal, alias string) []any {
	return []any{p.WorkspaceID, p.ProjectID, p.consumerID, p.principalID, alias}
}
func taskFields(t *protocol.Task) []any {
	return []any{&t.ID, &t.ContextID, &t.Alias, &t.Status, &t.Reason, &t.CreatedAt, &t.UpdatedAt, &t.Version}
}
func (op *operation) protocolTask(alias, id, action string) (t protocol.Task, err error) {
	err = op.row("SELECT "+protocolTaskColumns+protocolTaskFrom+" AND t.id=$6", append(protocolArgs(op.actor, alias), id)...).Scan(taskFields(&t)...)
	if err != nil {
		return t, missing(err)
	}
	if !op.actor.allows(action, t.Alias) {
		return protocol.Task{}, errNotFound
	}
	_, err = op.invocationTarget(t.Alias, action)
	return
}

func (s *protocolService) Send(ctx context.Context, m protocol.Message) (t protocol.Task, err error) {
	audit := "task.create"
	if m.TaskID != "" {
		audit = "task.resume"
	}
	err = s.run(ctx, audit, func(op *operation) error {
		action, permission := "send", "invoke"
		if m.TaskID != "" {
			prev, e := op.protocolTask(m.Alias, m.TaskID, "resume")
			if e != nil {
				return e
			}
			m.Alias = prev.Alias
			permission = "resume"
			// Look up the original action on replay, including after completion.
			e = op.row("SELECT action FROM gateway_messages WHERE task_id=$1 AND message_id=$2", m.TaskID, m.MessageID).Scan(&action)
			if e == sql.ErrNoRows {
				action = "input"
				if prev.Status == "waiting_auth" {
					if op.actor.principalKind != "delegated" {
						return errForbidden
					}
					action = "auth"
				}
			} else if e != nil {
				return e
			}
		}
		id, e := op.invokePublished(invocationMessage{Alias: m.Alias, MessageID: m.MessageID, ContextID: m.ContextID, TaskID: m.TaskID, Action: action, Input: m.Input})
		if e != nil {
			return e
		}
		t, e = op.protocolTask(m.Alias, id, permission)
		return e
	})
	return
}
func (s *protocolService) Get(ctx context.Context, alias, id string, results bool) (t protocol.Task, err error) {
	err = s.run(ctx, "", func(op *operation) error { var e error; t, e = op.protocolTask(alias, id, "read"); return e })
	if err == nil && results && t.Status == "succeeded" {
		access, owner, e := s.g.artifactRequest(s.r.WithContext(ctx), t.Alias)
		if e != nil {
			return protocol.Task{}, protocol.ErrDenied
		}
		var ack func() error
		t.Artifacts, ack, err = s.g.artifacts.StageDelivery(access, owner, t.ID)
		if err == nil {
			s.receipts = append(s.receipts, ack)
		}
		if errors.Is(err, artifact.ErrDenied) {
			err = nil
		}
	}
	return
}
func (s *protocolService) Cancel(ctx context.Context, alias, id string) (t protocol.Task, err error) {
	err = s.run(ctx, "task.cancel", func(op *operation) error {
		task, e := op.protocolTask(alias, id, "cancel")
		if e != nil {
			return e
		}
		if e = op.cancelPublished(task.Alias, id); e != nil {
			return e
		}
		t, e = op.protocolTask(task.Alias, id, "cancel")
		return e
	})
	return
}

func (s *protocolService) Watch(ctx context.Context, alias, id string, emit func(protocol.Task) error) error {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	var version int64
	for {
		t, e := s.Get(ctx, alias, id, true)
		if e != nil {
			return e
		}
		if version != t.Version {
			if e = emit(t); e != nil {
				return e
			}
			version = t.Version
		}
		if t.Terminal() || t.Interrupted() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func (s *protocolService) Push(ctx context.Context, alias, id, action string, cfg protocol.PushConfig) (out []protocol.PushConfig, err error) {
	err = s.run(ctx, "agent.push."+action, func(op *operation) error { var e error; out, e = op.protocolPush(alias, id, action, cfg); return e })
	return
}

func (s *protocolService) List(ctx context.Context, q protocol.Query) (page protocol.Page, err error) {
	if q.Limit < 1 || q.Limit > 100 || q.Alias == "" {
		return page, protocol.ErrInvalid
	}
	err = s.run(ctx, "", func(op *operation) error {
		pub, e := op.invocationTarget(q.Alias, "read")
		if e != nil {
			return e
		}
		args := append(protocolArgs(op.actor, q.Alias), q.ContextID, q.Status, q.Since.UTC(), pub.Revision)
		binding := base64.RawURLEncoding.EncodeToString(jsonHash(args))
		offset := 0
		if q.Cursor != "" {
			raw, e := base64.RawURLEncoding.DecodeString(q.Cursor)
			if e != nil {
				return invalid("Invalid page token")
			}
			v, e := s.g.openCredential("task-page", binding, raw)
			if e != nil {
				return invalid("Invalid page token")
			}
			if offset, e = strconv.Atoi(v); e != nil || offset < 0 {
				return invalid("Invalid page token")
			}
		}
		rows, e := op.rows("SELECT "+protocolTaskColumns+",count(*) OVER()"+protocolTaskFrom+`
 AND ($6='' OR t.a2a_context_id=$6) AND ($7='' OR t.status=$7 OR ($7='running' AND t.status='cancelling')) AND t.updated_at >= $8
 ORDER BY t.updated_at DESC,t.id DESC LIMIT $9 OFFSET $10`, append(args[:8], q.Limit, offset)...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var t protocol.Task
			if e = rows.Scan(append(taskFields(&t), &page.Total)...); e != nil {
				return e
			}
			page.Tasks = append(page.Tasks, t)
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if offset += len(page.Tasks); offset < page.Total {
			raw, e := s.g.sealCredential("task-page", binding, strconv.Itoa(offset))
			if e != nil {
				return e
			}
			page.Next = base64.RawURLEncoding.EncodeToString(raw)
		}
		return nil
	})
	return
}
