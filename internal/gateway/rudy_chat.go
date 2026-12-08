package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	rudyChatPool          = "platform_support"
	rudyChatDailyTokens   = 65536
	rudyChatQuestionLimit = 1536 // UTF-8 bytes
	rudyChatInputEstimate = 1024
	rudyChatInputLimit    = 4096
	rudyChatOutputLimit   = 256
	rudyChatCallLimit     = rudyChatInputLimit + rudyChatOutputLimit
	rudyChatTimeout       = rudyChatMaxRoutes*(rudyVerificationTimeout+2*time.Second) + rudyFinishTimeout
)

var (
	errRudyChatHardLimit = &apiError{409, "rudy_chat_hard_limit", "Approve the current support token ceiling"}
	errRudyChatQuota     = &apiError{409, "rudy_chat_quota_exhausted", "Platform support quota cannot cover the token ceiling"}
	errRudyChatRunning   = &apiError{409, "rudy_chat_in_progress", "Open the current support work before submitting another question"}
	errRudyChatUnknown   = &apiError{409, "rudy_chat_usage_unconfirmed", "Acknowledge possible duplicate usage before repeating this question"}
)

func (g *Gateway) rudyChatRoutes() {
	g.route("GET /v1/admin/workbench/rudy/chat", adminSession, "", getRudyChatState)
	g.mux.HandleFunc("POST /v1/admin/workbench/rudy/chat/turns", routeHandler(g.postRudyChatTurn))
	g.route("GET /v1/admin/workbench/rudy/chat/turns/{work_id}", adminSession, "", getRudyChatTurn)
	g.route("GET /v1/admin/workbench/rudy/chat/settings", adminSession, "", getRudyChatSettings)
	g.route("PUT /v1/admin/workbench/rudy/chat/settings", adminSession, "rudy.chat.settings.save", saveRudyChatSettings)
	g.mux.HandleFunc("POST /v1/admin/workbench/rudy/chat/settings/verifications", routeHandler(g.verifyRudyChatModel))
}

type rudyChatRequest struct {
	Scope              workbenchScope  `json:"scope"`
	Context            rudyChatContext `json:"context"`
	Question           string          `json:"question"`
	ConversationID     string          `json:"conversation_id,omitempty"`
	HardLimitTokens    *int64          `json:"hard_limit_tokens"`
	AcceptUnknownUsage bool            `json:"accept_unknown_usage,omitempty"`
}

type rudyChatState struct {
	Scope            workbenchScope       `json:"scope"`
	CanAsk           bool                 `json:"can_ask"`
	Quota            rudyValidationQuota  `json:"quota"`
	Plan             rudyVerificationPlan `json:"plan"`
	MaxQuestionBytes int                  `json:"max_question_bytes"`
	Guidance         *rudyChatGuidance    `json:"guidance,omitempty"`
	LatestTurn       *rudyChatTurn        `json:"latest_turn,omitempty"`
}

type rudyChatGuidance struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Action  string `json:"action,omitempty"`
}

func (op *operation) chatGuidance(code string) *rudyChatGuidance {
	if code == "" {
		return nil
	}
	guide := rudyChatGuidance{Code: code}
	switch code {
	case "no_support_model":
		guide.Message = "目前尚未啟用客服模型。平台管理者可從首個 Gateway 接入設定端點與憑證，探索、實測並確認啟用模型。"
	case "chat_interrupted":
		guide.Message = "客服工作已中斷，請依工作編號核對配額與引用。若用量仍待確認，另開工作可能產生額外用量。"
	case "access_changed":
		guide.Message = "目前授權或對話已變更。請重新開啟 Rudy，核對目前可用的範圍。"
	case "routing_changed":
		guide.Message = "客服選路已更新。請重新讀取客服配額與設定後再提問。"
	case "provider_usage_limit_exceeded":
		guide.Message = "模型回報的用量超過核定上限，本次客服已停止。請依工作編號核對用量。"
	default:
		guide.Message = "目前無可用且符合資料政策的客服模型。請查看 Gateway 的引用與模型排錯，或請平台管理者檢查客服模型與 Workspace 授權。"
	}
	if op.authorizeRudyGateway() == nil {
		guide.Action = "support_settings"
	}
	return &guide
}

func (op *operation) authorizeRudyChat(scope workbenchScope) (workbenchScope, error) {
	if !scope.valid() || scope.ProjectID != "" && scope.WorkspaceID == "" {
		return scope, invalid("Provide a Workspace and optional Project")
	}
	decision, err := op.authorizeWorkbench(rudyDiagnoseModel, scope)
	return decision.Scope, err
}

func (op *operation) rudyChatPlan(settings rudyChatRouting, scope workbenchScope) (rudyVerificationPlan, string, error) {
	if len(settings.Routes) == 0 {
		return rudyVerificationPlan{}, "no_support_model", nil
	}
	for _, route := range settings.Routes {
		_, reason, err := op.checkedRudyChatConnection(route, scope.WorkspaceID)
		if err != nil {
			return rudyVerificationPlan{}, "", err
		}
		if reason == "" {
			return rudyVerificationPlan{EstimatedInputTokens: rudyChatInputEstimate, InputLimitTokens: rudyChatInputLimit,
				OutputLimitTokens: rudyChatOutputLimit, HardLimitTokens: len(settings.Routes) * rudyChatCallLimit}, "", nil
		}
	}
	return rudyVerificationPlan{}, "support_unavailable", nil
}

func getRudyChatState(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "workspace_id", "project_id", "conversation_id")
	if err != nil {
		return reply{}, err
	}
	for _, key := range []string{"workspace_id", "project_id", "conversation_id"} {
		if q.Has(key) && q.Get(key) == "" {
			return reply{}, invalid("Scope and conversation parameters must contain identifiers")
		}
	}
	scope, err := op.authorizeRudyChat(workbenchScope{WorkspaceID: q.Get("workspace_id"), ProjectID: q.Get("project_id")})
	if err != nil {
		return reply{}, err
	}
	conversation := q.Get("conversation_id")
	if err := op.requireRudyChatConversation(scope, conversation); err != nil {
		return reply{}, err
	}
	settings, err := op.rudyChatRouting()
	if err != nil {
		return reply{}, err
	}
	plan, reason, err := op.rudyChatPlan(settings, scope)
	if err != nil {
		return reply{}, err
	}
	state := rudyChatState{Scope: scope, CanAsk: op.namedReleaseActor(), Plan: plan,
		MaxQuestionBytes: rudyChatQuestionLimit, Guidance: op.chatGuidance(reason)}
	if state.CanAsk {
		if err := op.expireRudyChatTurns(); err != nil {
			return reply{}, err
		}
		work, err := op.latestRudyChatTurn(scope, conversation)
		if err != nil && !errors.Is(err, errNotFound) && !errors.Is(err, errForbidden) {
			return reply{}, err
		}
		if err == nil {
			state.LatestTurn = &work.rudyChatTurn
		}
	}
	state.Quota, err = op.rudyChatQuota()
	return respond(http.StatusOK, state), err
}

func getRudyChatTurn(op *operation) (reply, error) {
	return op.replyRudyChatTurn(op.request.PathValue("work_id"), http.StatusOK)
}

func (op *operation) replyRudyChatTurn(id string, status int) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	if !validID(id) {
		return reply{}, errNotFound
	}
	if err := op.expireRudyChatTurns(); err != nil {
		return reply{}, err
	}
	work, err := op.readRudyChatTurn(id, op.actor.Actor.ID)
	if err != nil {
		return reply{}, err
	}
	if err := op.authorizeRudyChatTurn(&work); err != nil {
		return reply{}, err
	}
	if work.Status == "running" {
		status = http.StatusAccepted
	}
	return respond(status, work.rudyChatTurn), nil
}

func (g *Gateway) postRudyChatTurn(r *http.Request) (reply, error) {
	var work storedRudyChatTurn
	var routing rudyChatRouting
	initial, err := g.execute(r, adminSession, "rudy.chat.submit", func(op *operation) (reply, error) {
		return op.prepareRudyChatTurn(&work, &routing)
	})
	if err != nil || work.WorkID == "" {
		return initial, err
	}
	// An admitted turn settles even if the browser closes or switches Workspace.
	ctx, cancel := context.WithDeadline(context.WithoutCancel(r.Context()), work.deadline)
	defer cancel()
	if work.Status == "running" {
		g.runRudyChatTurn(r.WithContext(ctx), &work, routing)
	}
	finish, done := context.WithTimeout(context.WithoutCancel(r.Context()), rudyFinishTimeout)
	defer done()
	if err := g.finishRudyChatTurn(r.WithContext(finish), &work); err != nil {
		return reply{}, err
	}
	return g.execute(r, adminSession, "", func(op *operation) (reply, error) {
		return op.replyRudyChatTurn(work.WorkID, http.StatusCreated)
	})
}

func (op *operation) prepareRudyChatTurn(work *storedRudyChatTurn, routing *rudyChatRouting) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var body rudyChatRequest
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	key := op.request.Header.Get("Idempotency-Key")
	body.Question = strings.TrimSpace(body.Question)
	if !validID(key) || !validLabel(body.Question, rudyChatQuestionLimit) || body.HardLimitTokens == nil || *body.HardLimitTokens < 0 {
		return reply{}, invalid("Provide a question, idempotency key, and approved token ceiling")
	}
	if err := body.Context.validate(); err != nil {
		return reply{}, err
	}
	scope, err := op.authorizeRudyChat(body.Scope)
	if err != nil {
		return reply{}, err
	}
	body.Scope = scope
	if err := op.requireRudyChatConversation(scope, body.ConversationID); err != nil {
		return reply{}, err
	}
	if err := op.expireRudyChatTurns(); err != nil {
		return reply{}, err
	}
	prior, err := op.rudyChatIdempotencyTurn(scope.WorkspaceID, key)
	if err == nil {
		if !prior.private.Request.sameIntent(body) || *prior.private.Request.HardLimitTokens != *body.HardLimitTokens ||
			prior.private.Request.AcceptUnknownUsage != body.AcceptUnknownUsage {
			return reply{}, errConflict
		}
		op.event.Action = ""
		return op.replyRudyChatTurn(prior.WorkID, http.StatusOK)
	}
	if prior.WorkID != "" || !errors.Is(err, errNotFound) {
		return reply{}, err
	}
	latest, err := op.latestRudyChatTurn(scope, body.ConversationID)
	if err == nil {
		if latest.Status == "running" {
			if latest.private.Request.sameIntent(body) {
				op.event.Action = ""
				return respond(http.StatusAccepted, latest.rudyChatTurn), nil
			}
			return reply{}, errRudyChatRunning
		}
		if latest.Usage.Status == "unknown" && latest.private.Request.sameIntent(body) && !body.AcceptUnknownUsage {
			return reply{}, errRudyChatUnknown
		}
	} else if !errors.Is(err, errNotFound) && !errors.Is(err, errForbidden) {
		return reply{}, err
	}
	refs, err := op.rudyChatReferences(scope, body.Context)
	if err != nil {
		return reply{}, err
	}
	settings, err := op.rudyChatRouting()
	if err != nil {
		return reply{}, err
	}
	if err := op.checkRudyChatCredentials(settings, body.Question); err != nil {
		return reply{}, err
	}
	plan, reason, err := op.rudyChatPlan(settings, scope)
	if err != nil {
		return reply{}, err
	}
	limit := int64(plan.HardLimitTokens)
	if limit > 0 && limit != *body.HardLimitTokens {
		return reply{}, errRudyChatHardLimit
	}
	quota, err := op.rudyChatQuota()
	if err != nil {
		return reply{}, err
	}
	if quota.RemainingTokens < limit {
		return reply{}, errRudyChatQuota
	}
	*work, err = op.insertRudyChatTurn(key, body, refs, settings.Version, limit, reason)
	if err != nil {
		return reply{}, err
	}
	*routing = settings
	op.event.RequestID, op.event.Revision = work.WorkID, settings.Version
	if err := op.setRudyChatAuditScope(&op.event, scope); err != nil {
		return reply{}, err
	}
	return reply{}, nil
}

func (r rudyChatRequest) sameIntent(other rudyChatRequest) bool {
	return r.Scope == other.Scope && r.Context == other.Context && r.Question == other.Question && r.ConversationID == other.ConversationID
}
