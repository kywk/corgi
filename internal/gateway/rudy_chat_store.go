package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

const rudyChatContentSeal = "rudy/chat"

type rudyChatTurn struct {
	WorkID          string             `json:"work_id"`
	Scope           workbenchScope     `json:"scope"`
	ConversationID  string             `json:"conversation_id,omitempty"`
	SettingsVersion int64              `json:"settings_version"`
	Status          string             `json:"status"`
	Question        string             `json:"question"`
	Answer          string             `json:"answer,omitempty"`
	References      rudyChatReferences `json:"references"`
	Guidance        *rudyChatGuidance  `json:"guidance,omitempty"`
	Attempts        []rudyChatAttempt  `json:"attempts"`
	Usage           rudyChatUsage      `json:"usage"`
	StartedAt       time.Time          `json:"started_at"`
	FinishedAt      *time.Time         `json:"finished_at"`
}

type rudyChatUsage struct {
	Pool            string `json:"pool"`
	Status          string `json:"status"`
	InputTokens     *int64 `json:"input_tokens"`
	OutputTokens    *int64 `json:"output_tokens"`
	HardLimitTokens int64  `json:"hard_limit_tokens"`
	AccountedTokens int64  `json:"accounted_tokens"`
}

type rudyChatAttempt struct {
	ProviderModelRef
	Position        int    `json:"position"`
	ProviderVersion int64  `json:"provider_version,omitempty"`
	Status          string `json:"status"`
	ReasonCode      string `json:"reason_code,omitempty"`
	UsageStatus     string `json:"usage_status"`
	InputTokens     *int64 `json:"input_tokens"`
	OutputTokens    *int64 `json:"output_tokens"`
	AccountedTokens int64  `json:"accounted_tokens"`
}

type storedRudyChatTurn struct {
	rudyChatTurn
	actor, reason string
	deadline      time.Time
	private       rudyChatPrivate
	auditActor    Actor
}

type rudyChatPrivate struct {
	Request    rudyChatRequest    `json:"request"`
	References rudyChatReferences `json:"references"`
	Answer     string             `json:"answer,omitempty"`
}

func (op *operation) rudyChatQuota() (rudyValidationQuota, error) {
	day := op.now.UTC().Truncate(24 * time.Hour)
	var used int64
	err := op.row(`SELECT COALESCE(sum(accounted_tokens),0) FROM gateway_rudy_chat_turns WHERE started_at >= $1`, day).Scan(&used)
	return rudyValidationQuota{Pool: rudyChatPool, LimitTokens: rudyChatDailyTokens,
		RemainingTokens: max(0, rudyChatDailyTokens-used), ResetsAt: day.Add(24 * time.Hour)}, err
}

func (op *operation) expireRudyChatTurns() error {
	_, err := op.exec(`UPDATE gateway_rudy_chat_turns SET status='guidance',reason_code='chat_interrupted',finished_at=$1
		WHERE status='running' AND deadline<=$1`, op.now)
	return err
}

func (op *operation) insertRudyChatTurn(key string, body rudyChatRequest, refs rudyChatReferences, version, limit int64, reason string) (storedRudyChatTurn, error) {
	work := storedRudyChatTurn{actor: op.actor.Actor.ID, auditActor: op.actor.Actor, deadline: op.now.Add(rudyChatTimeout), reason: reason,
		private: rudyChatPrivate{Request: body, References: refs}}
	var err error
	work.WorkID, err = randomID("rudy-chat-")
	if err != nil {
		return work, err
	}
	work.Scope, work.SettingsVersion, work.StartedAt = body.Scope, version, op.now
	work.Status, work.Attempts = "running", []rudyChatAttempt{}
	work.Usage = rudyChatUsage{Pool: rudyChatPool, Status: "reserved", HardLimitTokens: limit, AccountedTokens: limit}
	if reason != "" {
		work.Status = "guidance"
	}
	if _, err := op.exec(`INSERT INTO gateway_rudy_chat_turns
		(id,actor_id,workspace_id,project_id,idempotency_key,settings_version,status,hard_limit_tokens,accounted_tokens,started_at,deadline)
		VALUES ($1,$2,$3,$4,$5,$6,'running',$7,$7,$8,$9)`, work.WorkID, work.actor, work.Scope.WorkspaceID, work.Scope.ProjectID,
		key, version, limit, op.now, work.deadline); err != nil {
		return work, err
	}
	ciphertext, err := op.sealRudyChatContent(&work)
	if err != nil {
		return work, err
	}
	_, err = op.exec(`INSERT INTO gateway_rudy_chat_content (work_id,conversation_id,ciphertext) VALUES ($1,$2,$3)`,
		work.WorkID, body.ConversationID, ciphertext)
	return work, err
}

func (op *operation) sealRudyChatContent(work *storedRudyChatTurn) ([]byte, error) {
	plain, err := json.Marshal(work.private)
	if err != nil {
		return nil, err
	}
	return op.gateway.sealCredential(rudyChatContentSeal, work.WorkID, string(plain))
}

const rudyChatTurnFields = `t.id,t.workspace_id,t.project_id,t.settings_version,t.status,t.reason_code,t.attempts,
	t.hard_limit_tokens,t.accounted_tokens,t.started_at,t.deadline,t.finished_at,c.conversation_id,c.ciphertext`
const rudyChatPrivateTurns = ` FROM gateway_rudy_chat_turns t JOIN gateway_rudy_chat_content c ON c.work_id=t.id`

func (op *operation) scanRudyChatTurn(row scanner) (storedRudyChatTurn, error) {
	var work storedRudyChatTurn
	var attempts, ciphertext []byte
	if err := row.Scan(&work.WorkID, &work.Scope.WorkspaceID, &work.Scope.ProjectID, &work.SettingsVersion, &work.Status,
		&work.reason, &attempts, &work.Usage.HardLimitTokens, &work.Usage.AccountedTokens, &work.StartedAt, &work.deadline,
		&work.FinishedAt, &work.ConversationID, &ciphertext); err != nil {
		return work, missing(err)
	}
	if err := json.Unmarshal(attempts, &work.Attempts); err != nil {
		return work, err
	}
	plain, err := op.gateway.openCredential(rudyChatContentSeal, work.WorkID, ciphertext)
	if err != nil {
		return work, err
	}
	if err := json.Unmarshal([]byte(plain), &work.private); err != nil {
		return work, err
	}
	asUTC(&work.StartedAt)
	if work.FinishedAt != nil {
		asUTC(work.FinishedAt)
	}
	work.Question, work.Answer, work.References = work.private.Request.Question, work.private.Answer, work.private.References
	work.Guidance = op.chatGuidance(work.reason)
	work.summarizeUsage()
	return work, nil
}

func (work *storedRudyChatTurn) summarizeUsage() {
	var input, output int64
	measured, unknown := false, false
	for _, attempt := range work.Attempts {
		if attempt.UsageStatus == "measured" {
			measured = true
			input += *attempt.InputTokens
			output += *attempt.OutputTokens
		}
		unknown = unknown || attempt.UsageStatus == "unknown" || attempt.UsageStatus == "reserved"
	}
	work.Usage.Pool = rudyChatPool
	work.Usage.Status = "not_sent"
	if measured {
		work.Usage.InputTokens, work.Usage.OutputTokens = &input, &output
		work.Usage.Status = "measured"
	}
	if unknown || work.reason == "chat_interrupted" && work.Usage.AccountedTokens > 0 {
		work.Usage.Status = "unknown"
	}
	if work.Status == "running" {
		work.Usage.Status = "reserved"
	}
}

func (op *operation) readRudyChatTurn(id, actor string) (storedRudyChatTurn, error) {
	return op.scanRudyChatTurn(op.row(`SELECT `+rudyChatTurnFields+rudyChatPrivateTurns+` WHERE t.id=$1 AND t.actor_id=$2`, id, actor))
}

func (op *operation) rudyChatIdempotencyTurn(workspace, key string) (storedRudyChatTurn, error) {
	var id string
	actor := op.actor.Actor.ID
	if err := op.row(`SELECT id FROM gateway_rudy_chat_turns WHERE actor_id=$1 AND workspace_id=$2 AND idempotency_key=$3`,
		actor, workspace, key).Scan(&id); err != nil {
		return storedRudyChatTurn{}, missing(err)
	}
	work, err := op.readRudyChatTurn(id, actor)
	work.WorkID = id // A receipt with erased content still owns its idempotency key.
	return work, err
}

func (op *operation) latestRudyChatTurn(scope workbenchScope, conversation string) (storedRudyChatTurn, error) {
	work, err := op.scanRudyChatTurn(op.row(`SELECT `+rudyChatTurnFields+rudyChatPrivateTurns+`
		WHERE t.actor_id=$1 AND t.workspace_id=$2 AND t.project_id=$3 AND c.conversation_id=$4
		ORDER BY t.started_at DESC,t.id DESC LIMIT 1`, op.actor.Actor.ID, scope.WorkspaceID, scope.ProjectID, conversation))
	if err != nil {
		return work, err
	}
	return work, op.authorizeRudyChatTurn(&work)
}

func (op *operation) authorizeRudyChatTurn(work *storedRudyChatTurn) error {
	if _, err := op.authorizeRudyChat(work.Scope); err != nil {
		return err
	}
	if err := op.requireRudyChatConversation(work.Scope, work.ConversationID); err != nil {
		return err
	}
	_, err := op.rudyChatReferences(work.Scope, work.private.Request.Context)
	return err
}

func (op *operation) setRudyChatAuditScope(event *AuditEvent, scope workbenchScope) error {
	event.WorkspaceID = scope.WorkspaceID
	if scope.ProjectID == "" {
		return nil
	}
	err := op.row(`SELECT legacy_project_id,legacy_workspace_id FROM gateway_workbench_scope_mappings
		WHERE workspace_id=$1 AND project_id=$2`, scope.WorkspaceID, scope.ProjectID).Scan(&event.ProjectID, &event.WorkspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// The history slice implements these methods on operation. With the chat slice
// alone only standalone turns are admitted. A supplied conversation always fails closed.
type rudyChatHistory interface {
	requireRudyConversation(workspaceID, conversationID string) error
	appendRudyExchange(workspaceID, conversationID, workID, question, answer string) (bool, error)
}

func (op *operation) requireRudyChatConversation(scope workbenchScope, id string) error {
	if id == "" {
		return nil
	}
	if !validID(id) || scope.WorkspaceID == "" {
		return invalid("Provide a Workspace conversation ID")
	}
	history, ok := any(op).(rudyChatHistory)
	if !ok {
		return &apiError{http.StatusConflict, "rudy_conversation_unavailable", "Private conversation history is unavailable"}
	}
	return history.requireRudyConversation(scope.WorkspaceID, id)
}

// Called in the history DELETE transaction to erase replay text while preserving receipts.
func (op *operation) deleteRudyChatContent(workspaceID, conversationID string) error {
	_, err := op.exec(`DELETE FROM gateway_rudy_chat_content c USING gateway_rudy_chat_turns t
		WHERE t.id=c.work_id AND t.workspace_id=$1 AND t.actor_id=$2 AND c.conversation_id=$3 AND c.conversation_id<>''`,
		workspaceID, op.actor.Actor.ID, conversationID)
	return err
}
