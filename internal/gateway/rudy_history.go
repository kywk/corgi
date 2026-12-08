package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

const (
	rudyHistoryPageSize = 30
	rudyExchangeSeal    = "rudy-conversation-exchange"
	rudyQuestionMaxSize = 32 << 10
	rudyAnswerMaxSize   = 128 << 10
)

type rudyConversation struct {
	ID          string    `json:"conversation_id"`
	WorkspaceID string    `json:"workspace_id"`
	HasEvidence bool      `json:"has_evidence"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type rudyConversationExchange struct {
	WorkID    string    `json:"work_id"`
	Question  string    `json:"question"`
	Answer    string    `json:"answer"`
	CreatedAt time.Time `json:"created_at"`
}

const rudyConversationFields = `id,workspace_id,evidence IS NOT NULL,created_at,updated_at`

func (g *Gateway) rudyHistoryRoutes() {
	g.route("GET /v1/admin/workbench/workspaces/{workspace_id}/rudy/conversations", adminSession, "", listRudyConversations)
	g.route("POST /v1/admin/workbench/workspaces/{workspace_id}/rudy/conversations", adminSession, "", createRudyConversation)
	g.route("GET /v1/admin/workbench/workspaces/{workspace_id}/rudy/conversations/{conversation_id}", adminSession, "", getRudyConversation)
	g.route("DELETE /v1/admin/workbench/workspaces/{workspace_id}/rudy/conversations/{conversation_id}", adminSession, "", deleteRudyConversation)
	g.route("GET /v1/admin/workbench/workspaces/{workspace_id}/rudy/conversations/{conversation_id}/evidence", adminSession, "", getRudyConversationEvidence)
	g.route("POST /v1/admin/workbench/workspaces/{workspace_id}/rudy/conversations/{conversation_id}/handoff-preview", adminSession, "", previewRudyHandoff)
	g.route("POST /v1/admin/workbench/workspaces/{workspace_id}/rudy/conversations/{conversation_id}/handoffs", adminSession, "", confirmRudyHandoff)
	g.route("GET /v1/admin/workbench/workspaces/{workspace_id}/rudy/handoffs/{handoff_id}", adminSession, "", getRudyHandoff)
}

func (op *operation) authorizeRudyHistory(workspaceID string) error {
	if !op.namedReleaseActor() {
		return errForbidden
	}
	if !validID(workspaceID) {
		return errNotFound
	}
	_, err := op.authorizeWorkbench(rudyDiagnoseModel, workbenchScope{WorkspaceID: workspaceID})
	return err
}

func (op *operation) rudyConversationOwner(workspaceID, conversationID string) ([]any, error) {
	if err := op.authorizeRudyHistory(workspaceID); err != nil {
		return nil, err
	}
	if !validID(conversationID) {
		return nil, errNotFound
	}
	return []any{workspaceID, op.actor.Actor.ID, conversationID}, nil
}

const rudyConversationOwnerFilter = `workspace_id=$1 AND owner_id=$2 AND id=$3`

// requireRudyConversation checks ownership before a chat request reserves quota
// or dispatches a model call.
func (op *operation) requireRudyConversation(workspaceID, conversationID string) error {
	return op.checkRudyConversation(workspaceID, conversationID, false)
}

func (op *operation) checkRudyConversation(workspaceID, conversationID string, lock bool) error {
	args, err := op.rudyConversationOwner(workspaceID, conversationID)
	if err != nil {
		return err
	}
	query := `SELECT id FROM gateway_rudy_conversations WHERE ` + rudyConversationOwnerFilter
	if lock {
		query += ` FOR UPDATE`
	}
	var id string
	return missing(op.row(query, args...).Scan(&id))
}

func scanRudyConversation(row scanner) (rudyConversation, error) {
	var c rudyConversation
	err := row.Scan(&c.ID, &c.WorkspaceID, &c.HasEvidence, &c.CreatedAt, &c.UpdatedAt)
	asUTC(&c.CreatedAt)
	asUTC(&c.UpdatedAt)
	return c, missing(err)
}

func listRudyConversations(op *operation) (reply, error) {
	workspace := op.request.PathValue("workspace_id")
	if err := op.authorizeRudyHistory(workspace); err != nil {
		return reply{}, err
	}
	q, err := eventQueryValues(op.request.URL.RawQuery, "before")
	if err != nil {
		return reply{}, err
	}
	before := q.Get("before")
	if q.Has("before") && !validID(before) {
		return reply{}, invalid("Invalid conversation cursor")
	}
	rows, err := op.rows(`SELECT `+rudyConversationFields+` FROM gateway_rudy_conversations
		WHERE workspace_id=$1 AND owner_id=$2 AND ($3='' OR ordinal<(
			SELECT ordinal FROM gateway_rudy_conversations WHERE `+rudyConversationOwnerFilter+`
		)) ORDER BY ordinal DESC LIMIT $4`,
		workspace, op.actor.Actor.ID, before, rudyHistoryPageSize+1)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, scanRudyConversation)
	if err != nil {
		return reply{}, err
	}
	result := struct {
		Conversations []rudyConversation `json:"conversations"`
		NextBefore    string             `json:"next_before,omitempty"`
	}{Conversations: items}
	if len(items) > rudyHistoryPageSize {
		result.Conversations = items[:rudyHistoryPageSize]
		result.NextBefore = items[rudyHistoryPageSize-1].ID
	}
	return respond(http.StatusOK, result), nil
}

func createRudyConversation(op *operation) (reply, error) {
	workspace := op.request.PathValue("workspace_id")
	if err := op.authorizeRudyHistory(workspace); err != nil {
		return reply{}, err
	}
	var body struct {
		Evidence *rudyEvidenceRef `json:"evidence"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	var reference []byte
	if body.Evidence != nil {
		if !body.Evidence.valid() {
			return reply{}, invalid("Invalid Rudy evidence reference")
		}
		summary, err := op.readRudyEvidence(workspace, *body.Evidence)
		if err != nil {
			return reply{}, err
		}
		reference, err = json.Marshal(summary.Evidence)
		if err != nil {
			return reply{}, err
		}
	}
	id, err := randomID("rudy-conversation-")
	if err != nil {
		return reply{}, err
	}
	c, err := scanRudyConversation(op.row(`INSERT INTO gateway_rudy_conversations
		(id,workspace_id,owner_id,evidence,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$5) RETURNING `+rudyConversationFields,
		id, workspace, op.actor.Actor.ID, nullableReleaseJSON(reference), op.now))
	return respond(http.StatusCreated, c), err
}

func getRudyConversation(op *operation) (reply, error) {
	workspace, id := op.request.PathValue("workspace_id"), op.request.PathValue("conversation_id")
	args, err := op.rudyConversationOwner(workspace, id)
	if err != nil {
		return reply{}, err
	}
	c, err := scanRudyConversation(op.row(`SELECT `+rudyConversationFields+` FROM gateway_rudy_conversations WHERE `+rudyConversationOwnerFilter, args...))
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT work_id,ciphertext,created_at FROM gateway_rudy_exchanges WHERE conversation_id=$1 ORDER BY ordinal`, id)
	if err != nil {
		return reply{}, err
	}
	exchanges, err := collect(rows, func(row scanner) (rudyConversationExchange, error) { return op.scanRudyExchange(id, row) })
	return respond(http.StatusOK, struct {
		rudyConversation
		Exchanges []rudyConversationExchange `json:"exchanges"`
	}{c, exchanges}), err
}

func deleteRudyConversation(op *operation) (reply, error) {
	workspace, id := op.request.PathValue("workspace_id"), op.request.PathValue("conversation_id")
	if err := op.checkRudyConversation(workspace, id, true); err != nil {
		return reply{}, err
	}
	// The chat service can remove any private replay payload in this same
	// transaction. Its work receipts and formal audit remain independent.
	if chat, ok := any(op).(interface{ deleteRudyChatContent(string, string) error }); ok {
		if err := chat.deleteRudyChatContent(workspace, id); err != nil {
			return reply{}, err
		}
	}
	_, err := op.exec(`DELETE FROM gateway_rudy_conversations WHERE `+rudyConversationOwnerFilter, workspace, op.actor.Actor.ID, id)
	return respond(http.StatusNoContent, nil), err
}

// appendRudyExchange is called in the chat settlement transaction with the
// current actor. A conversation deleted during a call cannot be recreated by
// its late result. Settlement can still commit the official receipt and audit.
func (op *operation) appendRudyExchange(workspaceID, conversationID, workID, question, answer string) (bool, error) {
	if conversationID == "" {
		return false, nil
	}
	if err := op.checkRudyConversation(workspaceID, conversationID, true); err != nil {
		if errors.Is(err, errForbidden) || errors.Is(err, errNotFound) {
			return false, nil
		}
		return false, err
	}
	if !validID(workID) || !validLabel(question, rudyQuestionMaxSize) || !validLabel(answer, rudyAnswerMaxSize) {
		return false, invalid("Invalid Rudy exchange")
	}
	content, err := json.Marshal([2]string{question, answer})
	if err != nil {
		return false, err
	}
	ciphertext, err := op.gateway.sealCredential(rudyExchangeSeal, conversationID+"\x00"+workID, string(content))
	if err != nil {
		return false, err
	}
	_, err = op.exec(`WITH inserted AS (
		INSERT INTO gateway_rudy_exchanges (conversation_id,work_id,ciphertext,created_at) VALUES ($1,$2,$3,$4)
		ON CONFLICT (conversation_id,work_id) DO NOTHING RETURNING conversation_id
	) UPDATE gateway_rudy_conversations c SET updated_at=$4 FROM inserted i WHERE c.id=i.conversation_id`,
		conversationID, workID, ciphertext, op.now)
	return err == nil, err
}

func (op *operation) readRudyExchange(workspaceID, conversationID, workID string) (question, answer string, err error) {
	if err := op.requireRudyConversation(workspaceID, conversationID); err != nil {
		return "", "", err
	}
	exchange, err := op.scanRudyExchange(conversationID, op.row(`SELECT work_id,ciphertext,created_at FROM gateway_rudy_exchanges
		WHERE conversation_id=$1 AND work_id=$2`, conversationID, workID))
	return exchange.Question, exchange.Answer, err
}

func (op *operation) scanRudyExchange(conversationID string, row scanner) (rudyConversationExchange, error) {
	var exchange rudyConversationExchange
	var ciphertext []byte
	if err := row.Scan(&exchange.WorkID, &ciphertext, &exchange.CreatedAt); err != nil {
		return exchange, missing(err)
	}
	content, err := op.gateway.openCredential(rudyExchangeSeal, conversationID+"\x00"+exchange.WorkID, ciphertext)
	if err != nil {
		return exchange, err
	}
	var pair [2]string
	if err := json.Unmarshal([]byte(content), &pair); err != nil {
		return exchange, err
	}
	exchange.Question, exchange.Answer = pair[0], pair[1]
	asUTC(&exchange.CreatedAt)
	return exchange, nil
}
