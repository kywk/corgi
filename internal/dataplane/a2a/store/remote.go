package store

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/registry"
)

// Use only a single pinned remote member and a deployment-approved endpoint.
// Mixed groups cannot safely be treated as local scheduler work.
func (s Tasks) remote(ctx context.Context, p *a2a.Route, id string) error {
	var endpoint string
	var body []byte
	var count int
	err := s.Pool.QueryRow(ctx, `SELECT count(*),coalesce(max(r.endpoint),''),max(v.agent_card::text)
 FROM catalog_publication_members m JOIN catalog_agents a USING(workspace_id,project_id,agent_id)
 LEFT JOIN catalog_remote_agents r USING(workspace_id,project_id,agent_id)
 LEFT JOIN catalog_remote_agent_versions v ON (v.workspace_id,v.project_id,v.agent_id,v.version)=(m.workspace_id,m.project_id,m.agent_id,m.agent_version)
 WHERE m.workspace_id=$1 AND m.project_id=$2 AND m.alias=$3 AND m.revision=$4`, s.WorkspaceID, p.PublicationProjectID, p.Alias, p.Revision).Scan(&count, &endpoint, &body)
	if err != nil {
		return err
	}
	if endpoint == "" {
		return nil
	}
	if count != 1 || !slices.Contains(s.RemoteEndpoints, endpoint) || p.Amount != "" {
		return protocol.ErrDenied
	}
	var card sdk.AgentCard
	if json.Unmarshal(body, &card) != nil {
		return protocol.ErrInvalid
	}
	for _, i := range card.SupportedInterfaces {
		if i != nil && i.URL == endpoint && i.ProtocolVersion == sdk.Version {
			p.Remote = &registry.Interface{URL: endpoint, Binding: string(i.ProtocolBinding), ProtocolVersion: string(i.ProtocolVersion), Tenant: i.Tenant}
			break
		}
	}
	if p.Remote == nil {
		return protocol.ErrDenied
	}
	if id != "" {
		return s.Pool.QueryRow(ctx, `SELECT m.metadata->>'task',m.metadata->>'context' FROM scheduler_tasks t JOIN scheduler_task_messages m USING(workspace_id,project_id,task_id)
 WHERE `+owner+` AND t.task_id=$5 AND m.message_id='remote'`, s.args(id)...).Scan(&p.RemoteTask, &p.RemoteContext)
	}
	return nil
}

var remoteStates = map[sdk.TaskState]string{
	sdk.TaskStateSubmitted: "working", sdk.TaskStateWorking: "working", sdk.TaskStateCompleted: "completed", sdk.TaskStateFailed: "failed", sdk.TaskStateCanceled: "canceled", sdk.TaskStateRejected: "rejected", sdk.TaskStateInputRequired: "input-required", sdk.TaskStateAuthRequired: "auth-required",
}

// RecordRemote never uses an upstream identifier as a local task ID. Remote
// tasks remain outside the local claim queue, even when upstream is queued.
func (s Tasks) RecordRemote(ctx context.Context, p a2a.Route, m protocol.Message, result sdk.SendMessageResult) (protocol.Task, error) {
	var outputs []sdk.ContentParts
	state := "completed"
	switch v := result.(type) {
	case *sdk.Task:
		state = remoteStates[v.Status.State]
		if state == "" || v.ID == "" || v.ContextID == "" {
			return protocol.Task{}, protocol.ErrInvalid
		}
		for _, a := range v.Artifacts {
			if a != nil {
				outputs = append(outputs, a.Parts)
			}
		}
	case *sdk.Message:
		outputs = append(outputs, v.Parts)
	default:
		return protocol.Task{}, protocol.ErrInvalid
	}
	id := m.TaskID
	err := database.WithTx(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if id == "" {
			id = rand.Text()
			if m.ContextID == "" {
				m.ContextID = rand.Text()
			}
			if _, err := tx.Exec(ctx, `INSERT INTO scheduler_contexts(workspace_id,project_id,client_id,tenant,context_id) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, s.args(m.ContextID)...); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO scheduler_tasks(workspace_id,project_id,client_id,tenant,task_id,context_id,alias,revision,status,publication_project_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, s.args(id, m.ContextID, p.Alias, p.Revision, state, p.PublicationProjectID)...); err != nil {
				return err
			}
			info := result.TaskInfo()
			metadata, _ := json.Marshal(map[string]string{"task": string(info.TaskID), "context": info.ContextID})
			if _, err := tx.Exec(ctx, `INSERT INTO scheduler_task_messages(workspace_id,project_id,task_id,message_id,role,parts,metadata) VALUES($1,$2,$3,'remote','user',$4,$5)`, s.WorkspaceID, s.ProjectID, id, m.Input, json.RawMessage(metadata)); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE scheduler_tasks t SET status=$6,updated_at=now(),version=version+1 WHERE `+owner+` AND t.task_id=$5 AND t.status IN ('working','input-required','auth-required') AND t.status<>$6`, s.args(id, state)...)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
		}
		if state == "completed" {
			for _, parts := range outputs {
				for _, part := range parts {
					if part == nil {
						continue
					}
					if _, ok := part.Content.(sdk.Data); !ok {
						return protocol.ErrInvalid
					}
					data, err := json.Marshal(part.Data())
					if err != nil {
						return err
					}
					if _, err = tx.Exec(ctx, `INSERT INTO scheduler_task_artifacts(workspace_id,project_id,task_id,artifact_id,parts) VALUES($1,$2,$3,$4,$5)`, s.WorkspaceID, s.ProjectID, id, rand.Text(), json.RawMessage(data)); err != nil {
						return err
					}
				}
			}
		}
		return events.TaskChanged(ctx, tx, s.WorkspaceID, s.ProjectID, id, state)
	})
	if err != nil {
		return protocol.Task{}, err
	}
	return s.Get(ctx, p.Alias, id, true)
}
