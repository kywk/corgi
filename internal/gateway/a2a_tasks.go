package gateway

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"time"

	"github.com/lib/pq"
)

type a2aSendParams struct {
	Tenant  string `json:"tenant"`
	Message struct {
		ID               string                     `json:"messageId"`
		TaskID           string                     `json:"taskId"`
		ContextID        string                     `json:"contextId"`
		Role             string                     `json:"role"`
		Parts            []a2aPart                  `json:"parts"`
		Metadata         map[string]json.RawMessage `json:"metadata"`
		Extensions       []string                   `json:"extensions"`
		ReferenceTaskIDs []string                   `json:"referenceTaskIds"`
	} `json:"message"`
	Configuration struct {
		AcceptedOutputModes []string        `json:"acceptedOutputModes"`
		HistoryLength       int32           `json:"historyLength"`
		ReturnImmediately   bool            `json:"returnImmediately"`
		PushConfig          json.RawMessage `json:"taskPushNotificationConfig"`
	} `json:"configuration"`
	Metadata map[string]json.RawMessage `json:"metadata"`
}

type a2aPart struct {
	Text      *string                    `json:"text,omitempty"`
	Data      json.RawMessage            `json:"data,omitempty"`
	Raw       *string                    `json:"raw,omitempty"`
	URL       *string                    `json:"url,omitempty"`
	MediaType string                     `json:"mediaType,omitempty"`
	Filename  string                     `json:"filename,omitempty"`
	Metadata  map[string]json.RawMessage `json:"metadata,omitempty"`
}

func (p *a2aSendParams) input() (json.RawMessage, error) {
	m := p.Message
	if p.Tenant != "" || !validLabel(m.ID, 512) || m.Role != "ROLE_USER" || len(m.Parts) == 0 ||
		(m.TaskID != "" && !validID(m.TaskID)) || (m.ContextID != "" && !validID(m.ContextID)) ||
		p.Configuration.HistoryLength < 0 {
		return nil, invalid("Expected a ROLE_USER message with messageId, parts and valid task or context IDs")
	}
	if p.Configuration.PushConfig != nil && string(p.Configuration.PushConfig) != "null" {
		return nil, errA2APush
	}
	refs, err := ids(m.ReferenceTaskIDs)
	if err != nil {
		return nil, err
	}
	p.Message.ReferenceTaskIDs = refs
	parts := make([]a2aPart, 0, len(m.Parts))
	for _, part := range m.Parts {
		media := ""
		if part.MediaType != "" {
			media, _, err = mime.ParseMediaType(part.MediaType)
			if err != nil {
				return nil, errA2AContent
			}
		}
		switch {
		case part.Raw != nil || part.URL != nil:
			if part.Text != nil || part.Data != nil || (part.Raw != nil && part.URL != nil) {
				return nil, invalid("Each part must contain exactly one content field")
			}
			return nil, errA2AContent
		case part.Text != nil && part.Data == nil:
			if media != "" && media != "text/plain" {
				return nil, errA2AContent
			}
		case part.Data != nil && part.Text == nil:
			if media != "" && media != "application/json" {
				return nil, errA2AContent
			}
		default:
			return nil, invalid("Each part must contain exactly one content field")
		}
		parts = append(parts, a2aPart{Text: part.Text, Data: part.Data})
	}
	raw, err := json.Marshal(struct {
		Parts            []a2aPart `json:"parts"`
		ReferenceTaskIDs []string  `json:"referenceTaskIds,omitempty"`
	}{parts, refs})
	if err != nil {
		return nil, err
	}
	return canonicalJSON(raw)
}

type a2aTaskParams struct {
	Tenant        string                     `json:"tenant"`
	ID            string                     `json:"id"`
	HistoryLength int32                      `json:"historyLength"`
	Metadata      map[string]json.RawMessage `json:"metadata"`
}

func (g *Gateway) a2aCall(r *http.Request, call a2aRPCRequest) (any, error) {
	switch call.Method {
	case "SendMessage":
		var p a2aSendParams
		if err := decodeA2AParams(call.Params, &p); err != nil {
			return nil, err
		}
		task, err := g.sendA2AMessage(r, &p, len(call.ID) == 0)
		if err != nil {
			return nil, err
		}
		return map[string]a2aTask{"task": task}, nil
	case "GetTask", "CancelTask":
		var p a2aTaskParams
		if err := decodeA2AParams(call.Params, &p); err != nil {
			return nil, err
		}
		if p.Tenant != "" || !validID(p.ID) || p.HistoryLength < 0 {
			return nil, invalid("Invalid task ID, tenant or historyLength")
		}
		return g.accessA2ATask(r, p.ID, call.Method == "CancelTask")
	case "ListTasks":
		var p a2aListParams
		if err := decodeA2AParams(call.Params, &p); err != nil {
			return nil, err
		}
		out, err := g.execute(r, gateConsumer, "", p.list)
		return out.body, err
	case "SendStreamingMessage", "SubscribeToTask", "GetExtendedAgentCard":
		return nil, errA2AUnsupported
	case "CreateTaskPushNotificationConfig", "GetTaskPushNotificationConfig", "ListTaskPushNotificationConfigs", "DeleteTaskPushNotificationConfig":
		return nil, errA2APush
	default:
		return nil, errA2AMethod
	}
}

const a2aScopedTasks = ` FROM gateway_tasks t WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.user_id=$3
	AND t.agent_id=$4 AND t.a2a_context_id IS NOT NULL
	AND ($5='' OR t.key_lineage_id=$5)`

const a2aTaskSelect = `SELECT t.id,t.a2a_context_id,t.status,t.updated_at,t.result_ref,COALESCE(t.key_lineage_id,'')` + a2aScopedTasks

func (op *operation) a2aProject() (Project, error) {
	a := op.gateway.a2a
	if op.actor.WorkspaceID != a.WorkspaceID || op.actor.ProjectID != a.ProjectID {
		return Project{}, errNotFound
	}
	return op.consumerProject()
}

func (op *operation) a2aScope() ([]any, error) {
	if _, err := op.a2aProject(); err != nil {
		return nil, err
	}
	a := op.gateway.a2a
	return []any{a.WorkspaceID, a.ProjectID, op.actor.UserID, a.AgentID, op.actor.keyLineageID}, nil
}

type a2aTask struct {
	ID        string         `json:"id"`
	ContextID string         `json:"contextId"`
	Status    a2aStatus      `json:"status"`
	Artifacts *[]a2aArtifact `json:"artifacts,omitempty"`
}

type a2aStatus struct {
	State     string    `json:"state"`
	Timestamp time.Time `json:"timestamp"`
}

type a2aArtifact struct {
	ID    string    `json:"artifactId"`
	Parts []a2aPart `json:"parts"`
}

type a2aTaskRecord struct {
	id, contextID, status, resultRef string
	updatedAt                        time.Time
	keyLineageID                     string
}

var a2aStates = map[string]string{
	"queued": "TASK_STATE_SUBMITTED", "running": "TASK_STATE_WORKING", "cancelling": "TASK_STATE_WORKING",
	"waiting_input": "TASK_STATE_INPUT_REQUIRED", "succeeded": "TASK_STATE_COMPLETED",
	"failed": "TASK_STATE_FAILED", "cancelled": "TASK_STATE_CANCELED",
}

func scanA2ATask(row scanner) (a2aTaskRecord, error) {
	var t a2aTaskRecord
	err := row.Scan(&t.id, &t.contextID, &t.status, &t.updatedAt, &t.resultRef, &t.keyLineageID)
	asUTC(&t.updatedAt)
	return t, missing(err)
}

func (t a2aTaskRecord) view(includeArtifacts bool) a2aTask {
	task := a2aTask{ID: t.id, ContextID: t.contextID, Status: a2aStatus{a2aStates[t.status], t.updatedAt}}
	if includeArtifacts {
		artifacts := []a2aArtifact{}
		if t.resultRef != "" {
			data, _ := json.Marshal(map[string]string{"resultRef": t.resultRef})
			artifacts = append(artifacts, a2aArtifact{ID: "result", Parts: []a2aPart{{Data: data, MediaType: "application/json"}}})
		}
		task.Artifacts = &artifacts
	}
	return task
}

func (op *operation) readA2ATask(scope []any, id string) (a2aTaskRecord, error) {
	return scanA2ATask(op.row(a2aTaskSelect+` AND t.id=$6`, append(scope, id)...))
}

func (op *operation) a2aTaskView(t a2aTaskRecord, includeArtifacts bool) (a2aTask, error) {
	if err := op.authorizeConsumerLineage(t.keyLineageID); err != nil {
		return a2aTask{}, err
	}
	if includeArtifacts && t.resultRef != "" {
		state, err := op.task(t.id)
		if err != nil {
			return a2aTask{}, err
		}
		t.resultRef, err = op.taskResultReference(state)
		if err != nil {
			return a2aTask{}, err
		}
	}
	return t.view(includeArtifacts), nil
}

func (g *Gateway) accessA2ATask(r *http.Request, id string, cancel bool) (a2aTask, error) {
	action := ""
	if cancel {
		action = "task.cancel"
	}
	out, err := g.execute(r, gateConsumer, action, func(op *operation) (reply, error) {
		scope, err := op.a2aScope()
		if err != nil {
			return reply{}, err
		}
		record, err := op.readA2ATask(scope, id)
		if err != nil {
			return reply{}, err
		}
		if cancel {
			t, err := op.task(id)
			if err != nil {
				return reply{}, err
			}
			op.setTaskScope(t)
			switch t.Status {
			case "succeeded", "failed", "cancelled":
				return reply{}, errState
			}
			updated, err := op.cancel(t.Task)
			if err != nil {
				return reply{}, err
			}
			record.status, record.updatedAt, record.resultRef = updated.Status, updated.UpdatedAt, updated.ResultRef
		}
		view, err := op.a2aTaskView(record, true)
		return respond(200, view), err
	})
	if err != nil {
		return a2aTask{}, err
	}
	return out.body.(a2aTask), nil
}

func (op *operation) enqueueAgentTask(p Project, agentID string, input json.RawMessage, idempotencyKey string, a2aContext *string) (string, error) {
	if err := p.checkCreation(); err != nil {
		return "", err
	}
	var err error
	input, err = canonicalJSON(input)
	if err != nil {
		return "", err
	}
	op.event.AgentID = agentID
	assignment, err := op.authorizedCompanyAgent(p, p.WorkspaceID, agentID)
	if err != nil {
		return "", err
	}
	hash := jsonHash(struct {
		Scope          Scope
		UserID         string
		AgentID        string
		Input          json.RawMessage
		IdempotencyKey string
		A2AContext     *string `json:",omitempty"`
	}{Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}, op.actor.UserID, agentID, input, idempotencyKey, a2aContext})
	existingID, existingHash, err := op.taskSubmission(p.WorkspaceID, p.ID, idempotencyKey)
	if err == nil {
		if !bytes.Equal(hash, existingHash) {
			return "", errConflict
		}
		op.event.TaskID = existingID
		if err := op.checkTaskResourcePolicyByID(existingID); err != nil && !errors.Is(err, errResourceRevoked) {
			return "", err
		}
		return existingID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	snapshot, err := op.snapshotCompanyAgent(p, assignment)
	if err != nil {
		return "", err
	}
	id, err := randomID("task-")
	if err != nil {
		return "", err
	}
	if a2aContext != nil && *a2aContext == "" {
		contextID, err := randomID("ctx-")
		if err != nil {
			return "", err
		}
		a2aContext = &contextID
	}
	if err := op.insertTask(id, p, snapshot, input, op.actor.keyID, idempotencyKey, hash, a2aContext); err != nil {
		return "", err
	}
	op.event.TaskID = id
	return id, nil
}

func (g *Gateway) sendA2AMessage(r *http.Request, p *a2aSendParams, notification bool) (a2aTask, error) {
	input, err := p.input()
	if err != nil {
		return a2aTask{}, err
	}
	action := "task.create"
	if p.Message.TaskID != "" {
		action = "task.resume"
	}
	out, err := g.execute(r, gateConsumer, action, func(op *operation) (reply, error) {
		project, err := op.a2aProject()
		if err != nil {
			return reply{}, err
		}
		a := g.a2a
		scope := []any{a.WorkspaceID, a.ProjectID, op.actor.UserID, a.AgentID, op.actor.keyLineageID}
		m := p.Message
		if len(m.ReferenceTaskIDs) > 0 {
			var count, blocked int
			if err := op.row(`SELECT count(*),count(*) FILTER (WHERE `+taskResourcePolicyEmergency+`)`+
				a2aScopedTasks+` AND t.id=ANY($6)`, append(scope, pq.Array(m.ReferenceTaskIDs))...).
				Scan(&count, &blocked); err != nil {
				return reply{}, err
			}
			if count != len(m.ReferenceTaskIDs) {
				return reply{}, errNotFound
			}
			if blocked > 0 {
				return reply{}, errResourcePolicyEmergencyDisabled
			}
		}
		id := m.TaskID
		if id == "" {
			if m.ContextID != "" {
				var exists bool
				if err := op.row(`SELECT EXISTS (SELECT 1`+a2aScopedTasks+` AND t.a2a_context_id=$6)`,
					append(scope, m.ContextID)...).Scan(&exists); err != nil {
					return reply{}, err
				}
				if !exists {
					return reply{}, invalid("Unknown contextId")
				}
			}
			requestKey := jsonHash([]any{a.WorkspaceID, a.ProjectID, op.actor.UserID, a.AgentID, m.ID})
			id, err = op.enqueueAgentTask(project, a.AgentID, input,
				"a2a/"+base64.RawURLEncoding.EncodeToString(requestKey), &m.ContextID)
		} else {
			err = op.resumeA2ATask(scope, m.TaskID, m.ContextID, m.ID, input)
		}
		if err != nil {
			return reply{}, err
		}
		record, err := op.readA2ATask(scope, id)
		if err != nil {
			return reply{}, err
		}
		view, err := op.a2aTaskView(record, true)
		return respond(200, view), err
	})
	if err != nil {
		return a2aTask{}, err
	}
	task := out.body.(a2aTask)
	if p.Configuration.ReturnImmediately || notification {
		return task, nil
	}
	return g.waitA2ATask(r, task)
}

func (op *operation) resumeA2ATask(scope []any, id, contextID, messageID string, input json.RawMessage) error {
	t, err := op.readA2ATask(scope, id)
	if err != nil {
		return err
	}
	if contextID != "" && contextID != t.contextID {
		return invalid("contextId does not match the task")
	}
	state, err := op.task(id)
	if err != nil {
		return err
	}
	op.setTaskScope(state)
	return op.requeue(state, input, "a2a/"+base64.RawURLEncoding.EncodeToString(tokenHash(messageID)))
}

func (g *Gateway) waitA2ATask(r *http.Request, task a2aTask) (a2aTask, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	// Every poll is a short, separately authorized transaction. Workers can claim and finish meanwhile.
	for task.Status.State == "TASK_STATE_SUBMITTED" || task.Status.State == "TASK_STATE_WORKING" {
		select {
		case <-ctx.Done():
			return a2aTask{}, errA2ATimeout
		case <-ticker.C:
			var err error
			r.Body, _ = r.GetBody()
			task, err = g.accessA2ATask(r, task.ID, false)
			if ctx.Err() != nil {
				return a2aTask{}, errA2ATimeout
			}
			if err != nil {
				return a2aTask{}, err
			}
		}
	}
	return task, nil
}
