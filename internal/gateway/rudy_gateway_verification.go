package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/modelmeter"
)

const (
	rudyValidationPool        = "platform_validation"
	rudyValidationDailyTokens = 1024
	rudyVerificationInput     = 64
	rudyVerificationOutput    = 64
	rudyVerificationLimit     = rudyVerificationInput + rudyVerificationOutput
	rudyVerificationTimeout   = 10 * time.Second
	rudyFinishTimeout         = 5 * time.Second
	rudyVerificationPrompt    = "Reply with a short greeting."
)

var (
	errRudyHardLimit    = &apiError{409, "rudy_hard_limit", "Approve the current verification token ceiling"}
	errRudyQuota        = &apiError{409, "rudy_quota_exhausted", "Platform verification quota cannot cover the token ceiling"}
	errRudyUnknownUsage = &apiError{409, "rudy_usage_unconfirmed", "Acknowledge possible duplicate usage before another verification"}
)

type rudyVerificationPlan struct {
	EstimatedInputTokens int `json:"estimated_input_tokens"`
	InputLimitTokens     int `json:"input_limit_tokens"`
	OutputLimitTokens    int `json:"output_limit_tokens"`
	HardLimitTokens      int `json:"hard_limit_tokens"`
}

func rudyPlan() rudyVerificationPlan {
	return rudyVerificationPlan{EstimatedInputTokens: len(rudyVerificationPrompt) + 32,
		InputLimitTokens: rudyVerificationInput, OutputLimitTokens: rudyVerificationOutput, HardLimitTokens: rudyVerificationLimit}
}

type rudyValidationQuota struct {
	Pool            string    `json:"pool"`
	LimitTokens     int64     `json:"limit_tokens"`
	RemainingTokens int64     `json:"remaining_tokens"`
	ResetsAt        time.Time `json:"resets_at"`
}

func (op *operation) rudyValidationQuota() (rudyValidationQuota, error) {
	day := op.now.UTC().Truncate(24 * time.Hour)
	var used int64
	err := op.row(`SELECT
		(SELECT COALESCE(sum(accounted_tokens),0) FROM gateway_rudy_gateway_verifications WHERE started_at >= $1) +
		(SELECT COALESCE(sum(accounted_tokens),0) FROM gateway_rudy_chat_model_checks WHERE started_at >= $1)`, day).Scan(&used)
	return rudyValidationQuota{Pool: rudyValidationPool, LimitTokens: rudyValidationDailyTokens,
		RemainingTokens: max(0, rudyValidationDailyTokens-used), ResetsAt: day.Add(24 * time.Hour)}, err
}

type rudyVerificationRequest struct {
	ModelID            string `json:"model_id"`
	ConnectionVersion  int64  `json:"connection_version"`
	HardLimitTokens    int64  `json:"hard_limit_tokens"`
	PreviousWorkID     string `json:"previous_work_id,omitempty"`
	AcceptUnknownUsage bool   `json:"accept_unknown_usage,omitempty"`
}

type rudyVerification struct {
	ProviderModelRef
	ID                string     `json:"id"`
	DraftVersion      int64      `json:"draft_version"`
	ConnectionVersion int64      `json:"connection_version"`
	Status            string     `json:"status"`
	ErrorCode         string     `json:"error_code,omitempty"`
	Pool              string     `json:"pool"`
	UsageStatus       string     `json:"usage_status"`
	InputTokens       *int64     `json:"input_tokens"`
	OutputTokens      *int64     `json:"output_tokens"`
	HardLimitTokens   int64      `json:"hard_limit_tokens"`
	AccountedTokens   int64      `json:"accounted_tokens"`
	StartedAt         time.Time  `json:"started_at"`
	FinishedAt        *time.Time `json:"finished_at"`
	previousWorkID    string
	acceptUnknown     bool
}

const rudyVerificationFields = `id,provider_id,model_id,draft_version,connection_version,status,error_code,
	usage_status,input_tokens,output_tokens,hard_limit_tokens,accounted_tokens,started_at,finished_at,previous_work_id,accept_unknown_usage`

func scanRudyVerification(row scanner) (rudyVerification, error) {
	work := rudyVerification{Pool: rudyValidationPool}
	err := row.Scan(&work.ID, &work.ProviderID, &work.ModelID, &work.DraftVersion, &work.ConnectionVersion, &work.Status,
		&work.ErrorCode, &work.UsageStatus, &work.InputTokens, &work.OutputTokens, &work.HardLimitTokens, &work.AccountedTokens,
		&work.StartedAt, &work.FinishedAt, &work.previousWorkID, &work.acceptUnknown)
	asUTC(&work.StartedAt)
	if work.FinishedAt != nil {
		asUTC(work.FinishedAt)
	}
	return work, missing(err)
}

func (op *operation) rudyVerification(id string) (rudyVerification, error) {
	return scanRudyVerification(op.row(`SELECT `+rudyVerificationFields+` FROM gateway_rudy_gateway_verifications WHERE id=$1`, id))
}

func (op *operation) latestRudyVerification(connectionVersion int64, modelID string) (rudyVerification, error) {
	work, err := scanRudyVerification(op.row(`SELECT `+rudyVerificationFields+` FROM gateway_rudy_gateway_verifications
		WHERE connection_version=$1 AND model_id=$2 ORDER BY ordinal DESC LIMIT 1`, connectionVersion, modelID))
	if errors.Is(err, errNotFound) {
		return rudyVerification{}, nil
	}
	return work, err
}

func (op *operation) expireRudyVerifications() error {
	_, err := op.exec(`UPDATE gateway_rudy_gateway_verifications SET status='failed',error_code='verification_interrupted',
		usage_status='unknown',finished_at=$1 WHERE status='running' AND deadline<=$1`, op.now)
	return err
}

func getRudyVerification(op *operation) (reply, error) {
	if err := op.authorizeRudyGateway(); err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("work_id")
	if !validID(id) {
		return reply{}, errNotFound
	}
	if err := op.expireRudyVerifications(); err != nil {
		return reply{}, err
	}
	work, err := op.rudyVerification(id)
	return respond(http.StatusOK, work), err
}

type rudyVerificationDispatch struct {
	id         string
	endpoint   string
	credential string
	model      string
}

func (g *Gateway) verifyRudyGateway(r *http.Request) (reply, error) {
	var dispatch rudyVerificationDispatch
	initial, err := g.execute(r, adminSession, "rudy.gateway.verify", func(op *operation) (reply, error) {
		return prepareRudyVerification(op, &dispatch)
	})
	if err != nil || dispatch.id == "" {
		return initial, err
	}
	// An admitted job keeps its reservation and result when the browser disconnects.
	ctx := context.WithoutCancel(r.Context())
	result := g.invokeRudyVerification(ctx, dispatch)
	finish, cancel := context.WithTimeout(ctx, rudyFinishTimeout)
	defer cancel()
	work, err := g.finishRudyVerification(finish, dispatch.id, result)
	if err != nil {
		return reply{}, err
	}
	return g.execute(r, adminSession, "", func(op *operation) (reply, error) {
		if err := op.authorizeRudyGateway(); err != nil {
			return reply{}, err
		}
		return respond(http.StatusCreated, work), nil
	})
}

func prepareRudyVerification(op *operation, dispatch *rudyVerificationDispatch) (reply, error) {
	if err := op.authorizeRudyGateway(); err != nil {
		return reply{}, err
	}
	var body rudyVerificationRequest
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	key := op.request.Header.Get("Idempotency-Key")
	if !validID(key) || !validProviderModelID(body.ModelID) || body.ConnectionVersion < 1 ||
		body.PreviousWorkID != "" && !validID(body.PreviousWorkID) {
		return reply{}, invalid("A valid idempotency key, model ID, and connection version are required")
	}
	if err := op.expireRudyVerifications(); err != nil {
		return reply{}, err
	}
	prior, err := scanRudyVerification(op.row(`SELECT `+rudyVerificationFields+` FROM gateway_rudy_gateway_verifications WHERE idempotency_key=$1`, key))
	if err == nil {
		if body != (rudyVerificationRequest{ModelID: prior.ModelID, ConnectionVersion: prior.ConnectionVersion,
			HardLimitTokens: prior.HardLimitTokens, PreviousWorkID: prior.previousWorkID, AcceptUnknownUsage: prior.acceptUnknown}) {
			return reply{}, errConflict
		}
		op.event.Action = ""
		status := http.StatusOK
		if prior.Status == "running" {
			status = http.StatusAccepted
		}
		return respond(status, prior), nil
	}
	if !errors.Is(err, errNotFound) {
		return reply{}, err
	}
	if body.HardLimitTokens != rudyVerificationLimit {
		return reply{}, errRudyHardLimit
	}
	draft, err := op.rudyGatewayDraft()
	if err != nil {
		return reply{}, err
	}
	if draft == nil || draft.activationWorkID != "" {
		return reply{}, errState
	}
	if draft.ConnectionVersion != body.ConnectionVersion {
		return reply{}, errVersion
	}
	if len(draft.credential) == 0 || draft.DiscoveryStatus != "succeeded" || !slices.Contains(draft.Models, body.ModelID) {
		return reply{}, errRudyDiscovery
	}
	latest, err := op.latestRudyVerification(draft.ConnectionVersion, body.ModelID)
	if err != nil {
		return reply{}, err
	}
	if latest.ID != body.PreviousWorkID || latest.Status == "running" {
		return reply{}, errVersion
	}
	if latest.UsageStatus == "unknown" && !body.AcceptUnknownUsage {
		return reply{}, errRudyUnknownUsage
	}
	quota, err := op.rudyValidationQuota()
	if err != nil {
		return reply{}, err
	}
	if quota.RemainingTokens < body.HardLimitTokens {
		return reply{}, errRudyQuota
	}
	credential, err := op.gateway.openCredential(providerCredentialScope, draft.ProviderID, draft.credential)
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("rudy-work-")
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_rudy_gateway_verifications
		(id,idempotency_key,provider_id,model_id,draft_version,connection_version,previous_work_id,accept_unknown_usage,
		status,usage_status,hard_limit_tokens,accounted_tokens,started_at,deadline)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'running','reserved',$9,$9,$10,$11)`, id, key, draft.ProviderID, body.ModelID,
		draft.Version, draft.ConnectionVersion, body.PreviousWorkID, body.AcceptUnknownUsage, body.HardLimitTokens,
		op.now, op.now.Add(rudyVerificationTimeout+rudyFinishTimeout)); err != nil {
		return reply{}, err
	}
	*dispatch = rudyVerificationDispatch{id: id, endpoint: draft.Endpoint, credential: credential, model: body.ModelID}
	op.event.ResourceID, op.event.RequestID, op.event.DraftID, op.event.DraftVersion = draft.ProviderID, id, draft.ID, draft.Version
	return reply{}, nil
}

type rudyVerificationResult struct {
	status, reason, usageStatus string
	usage                       modelmeter.Usage
	accounted                   int64
}

func (g *Gateway) invokeRudyVerification(ctx context.Context, dispatch rudyVerificationDispatch) rudyVerificationResult {
	ctx, cancel := context.WithTimeout(ctx, min(g.callTimeout(), rudyVerificationTimeout))
	defer cancel()
	wire, _ := json.Marshal(map[string]any{
		"model": dispatch.model, "max_tokens": rudyVerificationOutput, "n": 1, "stream": false,
		"messages": []map[string]string{{"role": "user", "content": rudyVerificationPrompt}},
	})
	result := rudyVerificationResult{status: "failed", usageStatus: "unknown", accounted: rudyVerificationLimit}
	resp, fault := modelmeter.PostProvider(ctx, g.modelHTTP, dispatch.endpoint+"/chat/completions", dispatch.credential, wire)
	if fault != "" {
		result.reason = fault
		if ctx.Err() == context.DeadlineExceeded {
			result.reason = "provider_timeout"
		}
		if modelmeter.BeforeSend(fault) {
			result.usageStatus, result.accounted = "not_sent", 0
		}
		return result
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, requestLimit+1))
	if ctx.Err() == context.DeadlineExceeded {
		result.reason = "provider_timeout"
		return result
	}
	if err != nil || len(raw) > requestLimit {
		result.reason = "provider_response_invalid"
		return result
	}
	return observeRudyVerification(raw, dispatch, resp.StatusCode, result)
}

func observeRudyVerification(raw []byte, dispatch rudyVerificationDispatch, status int, result rudyVerificationResult) rudyVerificationResult {
	body, observed := observeModelResponse(raw, dispatch.credential, status)
	result.usage = observed.Usage
	usage := result.usage
	if !usage.Invalid && usage.Valid() && usage.Complete() {
		if *usage.InputTokens > rudyVerificationInput || *usage.OutputTokens > rudyVerificationOutput {
			result.reason = "provider_usage_limit_exceeded"
			return result
		}
		if total := *usage.InputTokens + *usage.OutputTokens; total > 0 {
			result.usageStatus, result.accounted = "measured", total
		}
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		result.reason = "provider_authentication_failed"
		return result
	case http.StatusGatewayTimeout, http.StatusRequestTimeout:
		result.reason = "provider_timeout"
		return result
	case http.StatusOK:
	default:
		result.reason = "provider_request_failed"
		return result
	}
	var response struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	switch {
	case json.Unmarshal(body, &response) != nil || len(response.Choices) != 1 ||
		response.Choices[0].Message.Role != "assistant" || strings.TrimSpace(response.Choices[0].Message.Content) == "":
		result.reason = "provider_response_invalid"
	case response.Model != dispatch.model:
		result.reason = "provider_model_mismatch"
	case result.usageStatus != "measured" || *usage.OutputTokens == 0:
		result.reason = "provider_usage_unavailable"
	default:
		result.status = "succeeded"
	}
	return result
}

func (g *Gateway) finishRudyVerification(ctx context.Context, id string, result rudyVerificationResult) (rudyVerification, error) {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return rudyVerification{}, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	if _, err := op.exec(`UPDATE gateway_rudy_gateway_verifications SET status=$2,error_code=$3,usage_status=$4,
		input_tokens=$5,output_tokens=$6,accounted_tokens=$7,finished_at=$8 WHERE id=$1 AND status='running'`,
		id, result.status, result.reason, result.usageStatus, result.usage.InputTokens, result.usage.OutputTokens, result.accounted, now); err != nil {
		return rudyVerification{}, err
	}
	work, err := op.rudyVerification(id)
	if err != nil {
		return rudyVerification{}, err
	}
	return work, op.commit()
}
