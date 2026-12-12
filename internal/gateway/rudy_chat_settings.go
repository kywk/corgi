package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/whippet/corgi/internal/modelmeter"
)

const (
	rudyChatMaxRoutes    = modelmeter.MaxRouteAttempts
	rudyChatPlatformOnly = "platform_only"
	rudyChatWorkspace    = "workspace_grant"
)

var errRudyChatConnection = &apiError{409, "rudy_chat_connection_unavailable", "Select an available inference Provider and model"}

type rudyChatRoute struct {
	ProviderModelRef
	VerificationWorkID string `json:"verification_work_id"`
	DataPolicy         string `json:"data_policy"`
}

type rudyChatRouting struct {
	Version int64           `json:"version"`
	Routes  []rudyChatRoute `json:"routes"`
}

type rudyChatSettings struct {
	rudyChatRouting
	Quota         rudyValidationQuota  `json:"verification_quota"`
	Plan          rudyVerificationPlan `json:"verification_plan"`
	Verifications []rudyChatModelCheck `json:"verifications"`
}

type rudyChatConnection struct {
	availableUntil *time.Time
	dispatch       modelDispatch
	version        int64
	digest         []byte
}

func (op *operation) rudyChatRouting() (rudyChatRouting, error) {
	var settings rudyChatRouting
	var raw []byte
	if err := op.row(`SELECT version,routes FROM gateway_rudy_chat_settings ORDER BY version DESC LIMIT 1`).Scan(&settings.Version, &raw); err != nil {
		return settings, err
	}
	return settings, json.Unmarshal(raw, &settings.Routes)
}

func (op *operation) rudyChatConnection(ref ProviderModelRef) (rudyChatConnection, error) {
	var conn rudyChatConnection
	var secret []byte
	var mode string
	dispatch := &conn.dispatch
	err := op.row(`SELECT p.endpoint,p.credential,p.version,sha256(convert_to(p.endpoint,'UTF8') || sha256(p.credential)),
		p.kind,p.connection_mode,COALESCE(p.manager_revision,0),a.available_until
		FROM gateway_providers p JOIN gateway_provider_models m ON p.id=m.provider_id
		JOIN gateway_provider_availability a ON p.id=a.provider_id
		WHERE p.id=$1 AND m.model_id=$2 AND m.enabled AND m.present
		AND (a.available_until IS NULL OR a.available_until>$3)`, ref.ProviderID, ref.ModelID, op.now).
		Scan(&dispatch.endpoint, &secret, &conn.version, &conn.digest, &dispatch.providerKind, &mode, &dispatch.managerRevision, &conn.availableUntil)
	if err != nil {
		return conn, missing(err)
	}
	dispatch.providerID = ref.ProviderID
	switch {
	case dispatch.providerKind == providerOpenAI && mode == providerInbound:
		dispatch.endpoint += "/chat/completions"
	case dispatch.providerKind == providerManager && dispatch.managerRevision > 0:
		dispatch.providerOutbound = mode == providerOutbound
		// Keep the existing OpenAI digest (including first-Gateway evidence).
		// Manager evidence also identifies the catalog revision and transport.
		conn.digest = jsonHash(struct {
			Mode       string
			Revision   int64
			Connection []byte
		}{mode, dispatch.managerRevision, conn.digest})
	default:
		return conn, errNotFound
	}
	if dispatch.providerOutbound {
		return conn, nil
	}
	dispatch.credential, err = op.gateway.openCredential(providerCredentialScope, ref.ProviderID, secret)
	if err != nil {
		return conn, errRudyChatConnection
	}
	return conn, nil
}

func (op *operation) checkedRudyChatConnection(route rudyChatRoute, scope Scope) (rudyChatConnection, string, error) {
	if scope.WorkspaceID != "" && route.DataPolicy != rudyChatWorkspace {
		return rudyChatConnection{}, "data_policy_denied", nil
	}
	conn, err := op.rudyChatConnection(route.ProviderModelRef)
	if errors.Is(err, errNotFound) {
		return conn, "provider_unavailable", nil
	}
	if errors.Is(err, errRudyChatConnection) {
		return conn, "provider_credential_invalid", nil
	}
	if err != nil {
		return conn, "", err
	}
	workspace := scope.WorkspaceID
	if scope.ProjectID != "" {
		if err := op.requireProviderModel(scope, route.ProviderModelRef); err != nil {
			if errors.Is(err, errPolicy) {
				return conn, "data_policy_denied", nil
			}
			return conn, "", err
		}
		workspace = "" // The full scope was checked by requireProviderModel.
	}
	var verified, allowed bool
	err = op.row(`SELECT EXISTS (SELECT 1 FROM gateway_rudy_chat_model_checks
		WHERE id=$1 AND provider_id=$2 AND model_id=$3 AND connection_digest=$4 AND status='succeeded'),
		($5='' OR EXISTS (SELECT 1 FROM gateway_provider_eligible_models WHERE provider_id=$2 AND model_id=$3
		  AND workspace_id=$5 AND (available_until IS NULL OR available_until>$6)))`,
		route.VerificationWorkID, route.ProviderID, route.ModelID, conn.digest, workspace, op.now).Scan(&verified, &allowed)
	if err != nil {
		return conn, "", err
	}
	if !allowed {
		return conn, "data_policy_denied", nil
	}
	if !verified {
		return conn, "verification_required", nil
	}
	return conn, "", nil
}

func saveRudyChatSettings(op *operation) (reply, error) {
	if err := op.authorizeRudyGateway(); err != nil {
		return reply{}, err
	}
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var body struct {
		ExpectedVersion *int64          `json:"expected_version"`
		Routes          []rudyChatRoute `json:"routes"`
		Confirmed       bool            `json:"confirmed"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.ExpectedVersion == nil || *body.ExpectedVersion < 0 || body.Routes == nil || len(body.Routes) > rudyChatMaxRoutes || !body.Confirmed {
		return reply{}, invalid("Provide the routing version and confirm up to three ordered routes")
	}
	settings, err := op.validateRudyRoutes(*body.ExpectedVersion, body.Routes, nil)
	if err != nil {
		return reply{}, err
	}
	settings.Routes, settings.Version = body.Routes, settings.Version+1
	return op.commitRudyRoutes(settings)
}

func (op *operation) validateRudyRoutes(expected int64, routes []rudyChatRoute, expiresAt *time.Time) (rudyChatRouting, error) {
	settings, err := op.rudyChatRouting()
	if err != nil {
		return settings, err
	}
	if settings.Version != expected {
		return settings, errVersion
	}
	seen := map[ProviderModelRef]bool{}
	for _, route := range routes {
		if !route.valid() || !validID(route.VerificationWorkID) || seen[route.ProviderModelRef] ||
			(route.DataPolicy != rudyChatWorkspace && route.DataPolicy != rudyChatPlatformOnly) {
			return settings, invalid("Each route needs a distinct Provider/model, evidence, and data policy")
		}
		seen[route.ProviderModelRef] = true
		conn, reason, err := op.checkedRudyChatConnection(route, Scope{})
		if err != nil {
			return settings, err
		}
		if reason != "" {
			return settings, errRudyEvidence
		}
		if expiresAt != nil && conn.availableUntil != nil && conn.availableUntil.Before(*expiresAt) {
			*expiresAt = conn.availableUntil.UTC()
		}
	}
	return settings, nil
}

func (op *operation) commitRudyRoutes(settings rudyChatRouting) (reply, error) {
	if err := op.writeRudyChatRouting(settings); err != nil {
		return reply{}, err
	}
	op.event.ResourceID, op.event.Revision = "rudy-chat", settings.Version
	return respond(http.StatusOK, settings), nil
}

func (op *operation) writeRudyChatRouting(settings rudyChatRouting) error {
	raw, err := json.Marshal(settings.Routes)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_rudy_chat_settings (version,routes,confirmed_by,confirmed_at) VALUES ($1,$2,$3,$4)`,
		settings.Version, string(raw), op.actor.Actor.ID, op.now)
	return err
}

// The first-Gateway activation has already verified this exact connection and charged its probe.
func (op *operation) seedRudyChatRoute(work rudyVerification) error {
	settings, err := op.rudyChatRouting()
	if err != nil || settings.Version != 0 {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_rudy_chat_model_checks
		(id,actor_id,provider_id,model_id,provider_version,connection_digest,status,usage_status,input_tokens,output_tokens,
		accounted_tokens,started_at,deadline,finished_at)
		SELECT $1,$2,id,$3,version,sha256(convert_to(endpoint,'UTF8') || sha256(credential)),
		'succeeded','measured',$4,$5,0,$6,$7,$7 FROM gateway_providers WHERE id=$8`,
		work.ID, op.actor.Actor.ID, work.ModelID, work.InputTokens, work.OutputTokens, work.StartedAt, work.FinishedAt, work.ProviderID)
	if err != nil {
		return err
	}
	return op.writeRudyChatRouting(rudyChatRouting{Version: 1, Routes: []rudyChatRoute{{
		ProviderModelRef: work.ProviderModelRef, VerificationWorkID: work.ID, DataPolicy: rudyChatWorkspace,
	}}})
}

type rudyChatModelCheck struct {
	ProviderModelRef
	ID              string     `json:"id"`
	ProviderVersion int64      `json:"provider_version"`
	Status          string     `json:"status"`
	ReasonCode      string     `json:"reason_code,omitempty"`
	UsageStatus     string     `json:"usage_status"`
	InputTokens     *int64     `json:"input_tokens"`
	OutputTokens    *int64     `json:"output_tokens"`
	AccountedTokens int64      `json:"accounted_tokens"`
	StartedAt       time.Time  `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
}

const rudyChatCheckFields = `id,provider_id,model_id,provider_version,status,reason_code,usage_status,input_tokens,output_tokens,
	accounted_tokens,started_at,finished_at`

func scanRudyChatCheck(row scanner) (rudyChatModelCheck, error) {
	var check rudyChatModelCheck
	err := row.Scan(&check.ID, &check.ProviderID, &check.ModelID, &check.ProviderVersion, &check.Status,
		&check.ReasonCode, &check.UsageStatus, &check.InputTokens, &check.OutputTokens, &check.AccountedTokens,
		&check.StartedAt, &check.FinishedAt)
	asUTC(&check.StartedAt)
	if check.FinishedAt != nil {
		asUTC(check.FinishedAt)
	}
	return check, missing(err)
}

func (op *operation) expireRudyChatChecks() error {
	_, err := op.exec(`UPDATE gateway_rudy_chat_model_checks SET status='failed',reason_code='verification_interrupted',
		usage_status='unknown',finished_at=$1 WHERE status='running' AND deadline<=$1`, op.now)
	return err
}

func getRudyChatSettings(op *operation) (reply, error) {
	if err := op.authorizeRudyGateway(); err != nil {
		return reply{}, err
	}
	if err := op.expireRudyChatChecks(); err != nil {
		return reply{}, err
	}
	settings, err := op.rudyChatRouting()
	if err != nil {
		return reply{}, err
	}
	quota, err := op.rudyValidationQuota()
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT ` + rudyChatCheckFields + ` FROM gateway_rudy_chat_model_checks ORDER BY started_at DESC,id DESC LIMIT 20`)
	if err != nil {
		return reply{}, err
	}
	checks, err := collect(rows, scanRudyChatCheck)
	return respond(http.StatusOK, rudyChatSettings{settings, quota, rudyPlan(), checks}), err
}

func (g *Gateway) verifyRudyChatModel(r *http.Request) (reply, error) {
	var dispatch rudyVerificationDispatch
	initial, err := g.execute(r, gateSession, "rudy.chat.model.verify", func(op *operation) (reply, error) {
		return op.prepareRudyChatCheck(&dispatch)
	})
	if err != nil || dispatch.id == "" {
		return initial, err
	}
	ctx := context.WithoutCancel(r.Context())
	result := g.invokeRudyVerification(ctx, dispatch)
	ctx, cancel := context.WithTimeout(ctx, rudyFinishTimeout)
	defer cancel()
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return reply{}, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	if _, err := op.exec(`UPDATE gateway_rudy_chat_model_checks SET status=$2,reason_code=$3,usage_status=$4,
		input_tokens=$5,output_tokens=$6,accounted_tokens=$7,finished_at=$8 WHERE id=$1 AND status='running'`,
		dispatch.id, result.status, result.reason, result.usageStatus, result.usage.InputTokens, result.usage.OutputTokens, result.accounted, now); err != nil {
		return reply{}, err
	}
	if err := op.commit(); err != nil {
		return reply{}, err
	}
	return g.execute(r, gateSession, "", func(op *operation) (reply, error) {
		if err := op.authorizeRudyGateway(); err != nil {
			return reply{}, err
		}
		check, err := scanRudyChatCheck(op.row(`SELECT `+rudyChatCheckFields+` FROM gateway_rudy_chat_model_checks WHERE id=$1`, dispatch.id))
		return respond(http.StatusCreated, check), err
	})
}

func (op *operation) prepareRudyChatCheck(dispatch *rudyVerificationDispatch) (reply, error) {
	if err := op.authorizeRudyGateway(); err != nil {
		return reply{}, err
	}
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var body struct {
		ProviderModelRef
		HardLimitTokens    int64 `json:"hard_limit_tokens"`
		AcceptUnknownUsage bool  `json:"accept_unknown_usage,omitempty"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	key := op.request.Header.Get("Idempotency-Key")
	if !validID(key) || !body.valid() {
		return reply{}, invalid("Provide a valid idempotency key and Provider/model")
	}
	if body.HardLimitTokens != rudyVerificationLimit {
		return reply{}, errRudyHardLimit
	}
	if err := op.expireRudyChatChecks(); err != nil {
		return reply{}, err
	}
	actor := op.actor.Actor.ID
	check, err := scanRudyChatCheck(op.row(`SELECT `+rudyChatCheckFields+` FROM gateway_rudy_chat_model_checks
		WHERE actor_id=$1 AND idempotency_key=$2`, actor, key))
	if err == nil {
		if check.ProviderModelRef != body.ProviderModelRef {
			return reply{}, errConflict
		}
		op.event.Action = ""
		status := http.StatusOK
		if check.Status == "running" {
			status = http.StatusAccepted
		}
		return respond(status, check), nil
	}
	if !errors.Is(err, errNotFound) {
		return reply{}, err
	}
	conn, err := op.rudyChatConnection(body.ProviderModelRef)
	if errors.Is(err, errNotFound) {
		return reply{}, errRudyChatConnection
	}
	if err != nil {
		return reply{}, err
	}
	var recentUsage string
	if err := op.row(`SELECT COALESCE((SELECT usage_status FROM gateway_rudy_chat_model_checks
		WHERE provider_id=$1 AND model_id=$2 AND connection_digest=$3 ORDER BY started_at DESC,id DESC LIMIT 1),'')`,
		body.ProviderID, body.ModelID, conn.digest).Scan(&recentUsage); err != nil {
		return reply{}, err
	}
	if recentUsage == "reserved" {
		return reply{}, errVersion
	}
	if recentUsage == "unknown" && !body.AcceptUnknownUsage {
		return reply{}, errRudyUnknownUsage
	}
	quota, err := op.rudyValidationQuota()
	if err != nil {
		return reply{}, err
	}
	if quota.RemainingTokens < rudyVerificationLimit {
		return reply{}, errRudyQuota
	}
	id, err := randomID("rudy-check-")
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`INSERT INTO gateway_rudy_chat_model_checks
		(id,actor_id,idempotency_key,provider_id,model_id,provider_version,connection_digest,status,usage_status,accounted_tokens,started_at,deadline)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'running','reserved',$8,$9,$10)`, id, actor, key, body.ProviderID, body.ModelID,
		conn.version, conn.digest, rudyVerificationLimit, op.now, op.now.Add(rudyVerificationTimeout+rudyFinishTimeout))
	if err != nil {
		return reply{}, err
	}
	op.event.RequestID, op.event.ResourceID, op.event.Revision = id, body.ProviderID+"/"+body.ModelID, conn.version
	conn.dispatch.attemptID, conn.dispatch.key.RequestID = id, "verify"
	*dispatch = rudyVerificationDispatch{id: id, model: body.ModelID, modelDispatch: conn.dispatch}
	return reply{}, nil
}
