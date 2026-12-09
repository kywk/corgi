package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"
)

const (
	rudyHistoryPageSize = 30
	rudyExchangeSeal    = "rudy-conversation-exchange"
	rudyQuestionMaxSize = 32 << 10
	rudyAnswerMaxSize   = 128 << 10
)

type rudyConversation struct {
	Scope
	ID          string    `json:"conversation_id"`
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

const rudyConversationFields = `id,workspace_id,COALESCE(project_id,''),evidence IS NOT NULL,created_at,updated_at`

func (g *Gateway) rudyHistoryRoutes() {
	g.route("GET /v1/admin/workspaces/{workspace_id}/rudy/conversations", gateSession, "", listRudyConversations)
	g.route("POST /v1/admin/workspaces/{workspace_id}/rudy/conversations", gateSession, "", createRudyConversation)
	g.route("GET /v1/admin/workspaces/{workspace_id}/rudy/conversations/{conversation_id}", gateSession, "", getRudyConversation)
	g.route("DELETE /v1/admin/workspaces/{workspace_id}/rudy/conversations/{conversation_id}", gateSession, "", deleteRudyConversation)
	g.route("GET /v1/admin/workspaces/{workspace_id}/rudy/conversations/{conversation_id}/evidence", gateSession, "", getRudyConversationEvidence)
	g.route("POST /v1/admin/workspaces/{workspace_id}/rudy/conversations/{conversation_id}/handoff-preview", gateSession, "", previewRudyHandoff)
	g.route("POST /v1/admin/workspaces/{workspace_id}/rudy/conversations/{conversation_id}/handoffs", gateSession, "", confirmRudyHandoff)
	g.route("GET /v1/admin/workspaces/{workspace_id}/rudy/handoffs/{handoff_id}", gateSession, "", getRudyHandoff)
}

func (op *operation) rudyHistoryScope(extraParams ...string) (Scope, url.Values, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, append([]string{"project_id"}, extraParams...)...)
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: q.Get("project_id")}
	if err == nil && q.Has("project_id") && !validID(scope.ProjectID) {
		err = invalid("Invalid project_id")
	}
	return scope, q, err
}

func (op *operation) authorizeRudyHistory(scope Scope) error {
	if !op.namedReleaseActor() {
		return errForbidden
	}
	if !validID(scope.WorkspaceID) {
		return errNotFound
	}
	return op.authorizeScope(rudyDiagnoseModel, scope.WorkspaceID, scope.ProjectID)
}

func (op *operation) rudyConversationOwner(scope Scope, conversationID string) ([]any, error) {
	if err := op.authorizeRudyHistory(scope); err != nil {
		return nil, err
	}
	if !validID(conversationID) {
		return nil, errNotFound
	}
	return []any{scope.WorkspaceID, scope.ProjectID, op.actor.Actor.ID, conversationID}, nil
}

const rudyConversationScopeFilter = `workspace_id=$1 AND project_id IS NOT DISTINCT FROM NULLIF($2,'') AND owner_id=$3`
const rudyConversationOwnerFilter = rudyConversationScopeFilter + ` AND id=$4`

// requireRudyConversation checks ownership before a chat request reserves quota
// or dispatches a model call.
func (op *operation) requireRudyConversation(scope Scope, conversationID string) error {
	return op.checkRudyConversation(scope, conversationID, false)
}

func (op *operation) checkRudyConversation(scope Scope, conversationID string, lock bool) error {
	args, err := op.rudyConversationOwner(scope, conversationID)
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
	err := row.Scan(&c.ID, &c.WorkspaceID, &c.ProjectID, &c.HasEvidence, &c.CreatedAt, &c.UpdatedAt)
	asUTC(&c.CreatedAt)
	asUTC(&c.UpdatedAt)
	return c, missing(err)
}

func listRudyConversations(op *operation) (reply, error) {
	scope, q, err := op.rudyHistoryScope("before")
	if err != nil {
		return reply{}, err
	}
	if err := op.authorizeRudyHistory(scope); err != nil {
		return reply{}, err
	}
	before := q.Get("before")
	if q.Has("before") && !validID(before) {
		return reply{}, invalid("Invalid conversation cursor")
	}
	rows, err := op.rows(`SELECT `+rudyConversationFields+` FROM gateway_rudy_conversations
		WHERE `+rudyConversationScopeFilter+` AND ($4='' OR ordinal<(
			SELECT ordinal FROM gateway_rudy_conversations WHERE `+rudyConversationOwnerFilter+`
		)) ORDER BY ordinal DESC LIMIT $5`,
		scope.WorkspaceID, scope.ProjectID, op.actor.Actor.ID, before, rudyHistoryPageSize+1)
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
	scope, _, err := op.rudyHistoryScope()
	if err != nil {
		return reply{}, err
	}
	if err := op.authorizeRudyHistory(scope); err != nil {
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
		summary, err := op.readRudyEvidence(scope, *body.Evidence)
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
		(id,workspace_id,project_id,owner_id,evidence,created_at,updated_at)
		VALUES ($1,$2,NULLIF($3,''),$4,$5,$6,$6) RETURNING `+rudyConversationFields,
		id, scope.WorkspaceID, scope.ProjectID, op.actor.Actor.ID, nullableReleaseJSON(reference), op.now))
	return respond(http.StatusCreated, c), err
}

func getRudyConversation(op *operation) (reply, error) {
	scope, _, err := op.rudyHistoryScope()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("conversation_id")
	args, err := op.rudyConversationOwner(scope, id)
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
	scope, _, err := op.rudyHistoryScope()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("conversation_id")
	if err := op.checkRudyConversation(scope, id, true); err != nil {
		return reply{}, err
	}
	if err := op.deleteRudyChatContent(scope, id); err != nil {
		return reply{}, err
	}
	_, err = op.exec(`DELETE FROM gateway_rudy_conversations WHERE `+rudyConversationOwnerFilter,
		scope.WorkspaceID, scope.ProjectID, op.actor.Actor.ID, id)
	return respond(http.StatusNoContent, nil), err
}

// appendRudyExchange is called in the chat settlement transaction with the
// current actor. A conversation deleted during a call cannot be recreated by
// its late result. Settlement can still commit the official receipt and audit.
func (op *operation) appendRudyExchange(scope Scope, conversationID, workID, question, answer string) (bool, error) {
	if conversationID == "" {
		return false, nil
	}
	if err := op.checkRudyConversation(scope, conversationID, true); err != nil {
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

func (op *operation) readRudyExchange(scope Scope, conversationID, workID string) (question, answer string, err error) {
	if err := op.requireRudyConversation(scope, conversationID); err != nil {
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
