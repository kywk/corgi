package store

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/registry"
	"github.com/whippet/corgi/internal/scheduler"
)

func (s Tasks) remote(ctx context.Context, p *a2a.Route, id string) error {
	rows, err := s.Pool.Query(ctx, `SELECT a.project_id,a.agent_id,a.connection_mode,a.role,a.endpoint,a.auth_type,a.auth_config,
 coalesce(a.credential_ref,''),a.capacity,coalesce(v.agent_card,a.agent_card),coalesce(v.version,a.version),a.enabled
 FROM catalog_publication_members m
 JOIN catalog_upstream_agents a USING(workspace_id,project_id,agent_id)
 LEFT JOIN catalog_upstream_agent_versions v ON (v.workspace_id,v.project_id,v.agent_id,v.version)=(m.workspace_id,m.project_id,m.agent_id,m.agent_version)
 WHERE m.workspace_id=$1 AND m.project_id=$2 AND m.alias=$3 AND m.revision=$4
 ORDER BY m.priority,a.agent_id`,
		s.WorkspaceID, p.PublicationProjectID, p.Alias, p.Revision)
	if err != nil {
		return err
	}
	defer rows.Close()

	var members []a2a.TargetMember
	pinned, outbound := 0, 0
	for rows.Next() {
		var m a2a.TargetMember
		var enabled bool
		if err := rows.Scan(&m.ProjectID, &m.AgentID, &m.ConnectionMode, &m.Role, &m.Endpoint, &m.AuthType, &m.AuthConfig, &m.CredentialRef, &m.Capacity, &m.AgentCard, &m.Version, &enabled); err != nil {
			return err
		}
		pinned++
		if m.ConnectionMode == "outbound" {
			outbound++
		}
		if !enabled {
			continue // Members holds only those that may receive work.
		}
		if err := readDirectCard(&m); err != nil {
			return err
		}
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	p.Members, p.PinnedOutbound = members, pinned > 0 && outbound == pinned
	if len(members) == 1 && members[0].ConnectionMode == "direct" {
		if members[0].Interface == nil {
			return protocol.ErrDenied
		}
		p.Remote = members[0].Interface
		p.RemoteMember = &members[0]
	}
	if id != "" {
		return s.loadRemoteBinding(ctx, p, id)
	}
	return nil
}

func matchInterface(ifaces []*sdk.AgentInterface, endpoint string) *registry.Interface {
	for _, i := range ifaces {
		if i == nil || i.URL != endpoint || i.ProtocolVersion != sdk.Version {
			continue
		}
		if i.ProtocolBinding == sdk.TransportProtocolHTTPJSON || i.ProtocolBinding == sdk.TransportProtocolJSONRPC {
			return &registry.Interface{URL: endpoint, Binding: string(i.ProtocolBinding), ProtocolVersion: string(i.ProtocolVersion), Tenant: i.Tenant}
		}
	}
	return nil
}

func (s Tasks) loadRemoteBinding(ctx context.Context, p *a2a.Route, id string) error {
	var agentID string
	err := s.Pool.QueryRow(ctx, `SELECT coalesce(m.metadata->>'task',''),coalesce(m.metadata->>'context',''),coalesce(m.metadata->>'agentId','')
 FROM scheduler_tasks t JOIN scheduler_task_messages m USING(workspace_id,project_id,task_id)
 WHERE `+owner+` AND t.task_id=$5 AND m.message_id='remote'`, s.args(id)...).Scan(&p.RemoteTask, &p.RemoteContext, &agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if agentID != "" {
		for i := range p.Members {
			if p.Members[i].AgentID == agentID && p.Members[i].ConnectionMode == "direct" && p.Members[i].Interface != nil {
				m := p.Members[i]
				p.Remote = m.Interface
				p.RemoteMember = &m
				break
			}
		}
	}
	return nil
}

var remoteStates = map[sdk.TaskState]string{
	sdk.TaskStateSubmitted: "working", sdk.TaskStateWorking: "working", sdk.TaskStateCompleted: "completed", sdk.TaskStateFailed: "failed", sdk.TaskStateCanceled: "canceled", sdk.TaskStateRejected: "rejected", sdk.TaskStateInputRequired: "input-required", sdk.TaskStateAuthRequired: "auth-required",
}

func (s Tasks) RecordRemote(ctx context.Context, p a2a.Route, m protocol.Message, result sdk.SendMessageResult) (protocol.Task, error) {
	t, _, err := s.RecordRemoteAttempt(ctx, p, m, result)
	return t, err
}

// RecordRemoteAttempt persists direct agent state, attempts, multimodal artifacts,
// and signed execution receipts while keeping local task IDs isolated from upstream.
func (s Tasks) RecordRemoteAttempt(ctx context.Context, p a2a.Route, m protocol.Message, result sdk.SendMessageResult) (protocol.Task, string, error) {
	state, outputs, err := remoteOutcome(result)
	if err != nil {
		return protocol.Task{}, "", err
	}
	run := scheduler.Execution{TaskKey: scheduler.TaskKey{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID}, AgentID: resolveMemberAgentID(p)}
	err = database.WithTx(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var err error
		run.TaskID, err = s.upsertRemoteTask(ctx, tx, p, &m, result, run.AgentID, state)
		if err != nil {
			return err
		}
		if run.AgentID != "" {
			run.AttemptID, err = s.syncRemoteAttempt(ctx, tx, p, run.TaskID, run.AgentID, state)
			if err != nil {
				return err
			}
			if err := scheduler.ConfirmMounts(ctx, tx, run, mount.Confirmed(a2a.ResultMeta(result))); err != nil {
				return err
			}
		}
		if state == "completed" {
			if err := s.completeRemote(ctx, tx, run, outputs); err != nil {
				return err
			}
			recordRemoteUsage(ctx, tx, run, result)
		}
		if err := scheduler.ObserveRemote(ctx, tx, run.TaskKey, run.AttemptID, scheduler.Status(state)); err != nil {
			return err
		}
		return events.TaskChanged(ctx, tx, s.WorkspaceID, s.ProjectID, run.TaskID, state)
	})
	if err != nil {
		return protocol.Task{}, "", err
	}
	t, err := s.Get(ctx, p.Alias, run.TaskID, true)
	return t, run.AttemptID, err
}

// remoteOutcome reads the state and outputs of an upstream reply. A plain
// message is a completed task.
func remoteOutcome(result sdk.SendMessageResult) (string, []sdk.ContentParts, error) {
	switch v := result.(type) {
	case *sdk.Task:
		state := remoteStates[v.Status.State]
		if state == "" || v.ID == "" || v.ContextID == "" {
			return "", nil, protocol.ErrInvalid
		}
		var outputs []sdk.ContentParts
		for _, a := range v.Artifacts {
			if a != nil {
				outputs = append(outputs, a.Parts)
			}
		}
		return state, outputs, nil
	case *sdk.Message:
		return "completed", []sdk.ContentParts{v.Parts}, nil
	}
	return "", nil, protocol.ErrInvalid
}

func (s Tasks) completeRemote(ctx context.Context, tx pgx.Tx, run scheduler.Execution, outputs []sdk.ContentParts) error {
	digest, err := s.insertRemoteArtifacts(ctx, tx, run.TaskID, outputs)
	if err != nil || run.AgentID == "" || len(s.ReceiptSigner) != ed25519.PrivateKeySize {
		return err
	}
	return s.insertRemoteReceipt(ctx, tx, run.TaskID, run.AttemptID, run.AgentID, digest)
}

func resolveMemberAgentID(p a2a.Route) string {
	if p.RemoteMember != nil && p.RemoteMember.AgentID != "" {
		return p.RemoteMember.AgentID
	}
	if len(p.Members) == 1 {
		return p.Members[0].AgentID
	}
	return ""
}

// readDirectCard takes the interface of a direct Agent from its pinned card.
func readDirectCard(m *a2a.TargetMember) error {
	if m.ConnectionMode != "direct" {
		return nil
	}
	var card sdk.AgentCard
	if json.Unmarshal(m.AgentCard, &card) != nil {
		return protocol.ErrInvalid
	}
	m.Streaming = card.Capabilities.Streaming
	m.Interface = matchInterface(card.SupportedInterfaces, m.Endpoint)
	return nil
}

func (s Tasks) upsertRemoteTask(ctx context.Context, tx pgx.Tx, p a2a.Route, m *protocol.Message, result sdk.SendMessageResult, agentID, state string) (string, error) {
	id := m.TaskID
	if id == "" {
		return s.insertRemoteTask(ctx, tx, p, m, result, agentID, state)
	}
	if state == "working" {
		var current string
		err := tx.QueryRow(ctx, `SELECT t.status FROM scheduler_tasks t WHERE `+owner+` AND t.task_id=$5 FOR UPDATE`, s.args(id)...).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", protocol.ErrState
		}
		if err != nil {
			return "", err
		}
		if current == "working" {
			return id, nil
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE scheduler_tasks t SET status=$6,updated_at=now(),version=version+1 WHERE `+owner+` AND t.task_id=$5 AND t.status IN ('working','input-required','auth-required') AND t.status<>$6`, s.args(id, state)...)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", protocol.ErrState
	}
	return id, nil
}

func (s Tasks) insertRemoteTask(ctx context.Context, tx pgx.Tx, p a2a.Route, m *protocol.Message, result sdk.SendMessageResult, agentID, state string) (string, error) {
	id := rand.Text()
	if m.ContextID == "" {
		m.ContextID = rand.Text()
	}
	if _, err := tx.Exec(ctx, `INSERT INTO scheduler_contexts(workspace_id,project_id,client_id,tenant,context_id) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, s.args(m.ContextID)...); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO scheduler_tasks(workspace_id,project_id,client_id,tenant,task_id,context_id,alias,revision,status,publication_project_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		s.args(id, m.ContextID, p.Alias, p.Revision, state, p.PublicationProjectID)...); err != nil {
		return "", err
	}
	info := result.TaskInfo()
	metadata, _ := json.Marshal(map[string]string{"task": string(info.TaskID), "context": info.ContextID, "agentId": agentID})
	if _, err := tx.Exec(ctx, `INSERT INTO scheduler_task_messages(workspace_id,project_id,task_id,message_id,role,parts,metadata) VALUES($1,$2,$3,'remote','user',$4,$5)`,
		s.WorkspaceID, s.ProjectID, id, m.Input, json.RawMessage(metadata)); err != nil {
		return "", err
	}
	return id, nil
}

func (s Tasks) syncRemoteAttempt(ctx context.Context, tx pgx.Tx, p a2a.Route, taskID, agentID, state string) (string, error) {
	pubProj := p.PublicationProjectID
	if pubProj == "" {
		pubProj = s.ProjectID
	}
	open := state == "working" || state == "auth-required"
	var attemptID string
	err := tx.QueryRow(ctx, `SELECT attempt_id FROM scheduler_task_attempts WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND finished_at IS NULL`,
		s.WorkspaceID, s.ProjectID, taskID).Scan(&attemptID)
	if errors.Is(err, pgx.ErrNoRows) {
		attemptID = rand.Text()
		var finished any
		if !open {
			finished = time.Now().UTC()
		}
		_, err = tx.Exec(ctx, `INSERT INTO scheduler_task_attempts
 (publication_project_id,workspace_id,project_id,task_id,attempt_id,agent_id,lease_expires_at,finished_at,created_at)
 VALUES($1,$2,$3,$4,$5,$6,clock_timestamp()+interval '180 seconds',$7,coalesce($8::timestamptz,now()))`,
			pubProj, s.WorkspaceID, s.ProjectID, taskID, attemptID, agentID, finished, p.RemoteDispatch)
		if err != nil {
			return "", err
		}
		run := scheduler.Execution{TaskKey: scheduler.TaskKey{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID, TaskID: taskID}, PublicationProjectID: pubProj, AgentID: agentID, AttemptID: attemptID}
		if p.Mounts == nil { // Nothing was sent: the upstream continued by itself.
			return attemptID, scheduler.CopyMounts(ctx, tx, run)
		}
		return attemptID, scheduler.RecordMounts(ctx, tx, run, p.Mounts)
	}
	if err != nil {
		return "", err
	}
	if !open {
		_, err = tx.Exec(ctx, `UPDATE scheduler_task_attempts SET finished_at=clock_timestamp()
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND attempt_id=$4 AND finished_at IS NULL`,
			s.WorkspaceID, s.ProjectID, taskID, attemptID)
	}
	return attemptID, err
}

func (s Tasks) insertRemoteArtifacts(ctx context.Context, tx pgx.Tx, taskID string, outputs []sdk.ContentParts) ([]byte, error) {
	var dataDigestBytes, fallbackBytes []byte
	baseTime := time.Now().UTC()
	idx := 0
	for _, parts := range outputs {
		for _, part := range parts {
			if part == nil {
				continue
			}
			kind, media, body, sha, err := encodePart(part)
			if err != nil {
				return nil, err
			}
			createdAt := baseTime.Add(time.Duration(idx) * time.Microsecond)
			idx++
			if _, err := tx.Exec(ctx, `INSERT INTO scheduler_task_artifacts(workspace_id,project_id,task_id,artifact_id,part_kind,parts,sha256,media_type,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
				s.WorkspaceID, s.ProjectID, taskID, rand.Text(), kind, json.RawMessage(body), sha, media, createdAt); err != nil {
				return nil, err
			}
			if kind == "data" && dataDigestBytes == nil {
				dataDigestBytes = body
			} else if fallbackBytes == nil {
				fallbackBytes = body
			}
		}
	}
	if dataDigestBytes != nil {
		return dataDigestBytes, nil
	}
	return fallbackBytes, nil
}

// encodePart returns the stored form of a part and the digest of its content.
func encodePart(part *sdk.Part) (kind, media string, body []byte, sha string, err error) {
	var digested []byte
	switch part.Content.(type) {
	case sdk.Data:
		kind, media = "data", "application/json"
		if body, err = json.Marshal(part.Data()); err == nil {
			body, err = scheduler.CanonicalOutput(body)
		}
		digested = body
	case sdk.Text:
		kind, media, digested = "text", "text/plain", []byte(part.Text())
		body, err = json.Marshal(part.Text())
	case sdk.URL:
		kind, media = "file", "application/octet-stream"
		body, err = json.Marshal(map[string]string{"url": string(part.URL()), "filename": part.Filename})
		digested = body
	case sdk.Raw:
		kind, media, digested = "file", "application/octet-stream", part.Raw()
		body, err = json.Marshal(map[string]any{"raw": part.Raw(), "filename": part.Filename})
	default:
		err = protocol.ErrInvalid
	}
	if err != nil {
		return "", "", nil, "", protocol.ErrInvalid
	}
	return kind, cmp.Or(part.MediaType, media), body, sha256Hex(digested), nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s Tasks) insertRemoteReceipt(ctx context.Context, tx pgx.Tx, taskID, attemptID, agentID string, digestBytes []byte) error {
	if len(digestBytes) == 0 {
		digestBytes = []byte("{}")
	}
	outHash := sha256Hex(digestBytes)
	claims := scheduler.ReceiptClaims{
		ReceiptID:    rand.Text(),
		TaskID:       taskID,
		AttemptID:    attemptID,
		AgentID:      agentID,
		OutputSHA256: outHash,
		IssuedAt:     time.Now().UTC().Truncate(time.Microsecond),
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return err
	}
	jws, err := crypto.SignJWS(s.ReceiptSigner, s.KeyID, raw)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO scheduler_execution_receipts
 (receipt_id,workspace_id,project_id,task_id,attempt_id,agent_id,output_sha256,issued_at,jws)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
 ON CONFLICT (workspace_id,project_id,task_id,attempt_id) DO NOTHING`,
		claims.ReceiptID, s.WorkspaceID, s.ProjectID, taskID, attemptID, agentID, outHash, claims.IssuedAt, jws)
	return err
}
