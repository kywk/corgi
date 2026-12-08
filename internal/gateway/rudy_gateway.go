package gateway

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/lib/pq"
)

const rudyGatewayDraftID = "rudy-first-gateway"

var (
	errRudyProviderExists = &apiError{409, "rudy_provider_exists", "Provider ID is already in use"}
	errRudyDiscovery      = &apiError{409, "rudy_discovery_required", "Discover the requested model on the current Gateway draft"}
	errRudyEvidence       = &apiError{409, "rudy_evidence_required", "Confirm a passing verification on the current Gateway connection"}
)

type rudyGatewayDraft struct {
	ID                   string     `json:"id"`
	ProviderID           string     `json:"provider_id"`
	Name                 string     `json:"name"`
	Endpoint             string     `json:"endpoint"`
	Version              int64      `json:"version"`
	ConnectionVersion    int64      `json:"connection_version"`
	CredentialConfigured bool       `json:"credential_configured"`
	DiscoveryStatus      string     `json:"discovery_status"`
	DiscoveryErrorCode   string     `json:"discovery_error_code,omitempty"`
	DiscoveredAt         *time.Time `json:"discovered_at"`
	Models               []string   `json:"models"`
	credential           []byte
	activationWorkID     string
	activatedBy          string
	activatedAt          *time.Time
}

type rudyGatewayActivation struct {
	ProviderModelRef
	WorkID       string    `json:"work_id"`
	DraftVersion int64     `json:"draft_version"`
	ConfirmedBy  string    `json:"confirmed_by"`
	ConfirmedAt  time.Time `json:"confirmed_at"`
}

type rudyGatewayState struct {
	Draft         *rudyGatewayDraft      `json:"draft"`
	Activation    *rudyGatewayActivation `json:"activation"`
	Quota         rudyValidationQuota    `json:"quota"`
	Plan          rudyVerificationPlan   `json:"verification_plan"`
	Verifications []rudyVerification     `json:"verifications"`
}

func (g *Gateway) rudyGatewayRoutes() {
	g.route("GET /v1/admin/workbench/rudy/gateway", adminSession, "", getRudyGateway)
	g.route("PUT /v1/admin/workbench/rudy/gateway", adminSession, "rudy.gateway.draft.save", putRudyGateway)
	g.mux.HandleFunc("POST /v1/admin/workbench/rudy/gateway/discover", routeHandler(g.discoverRudyGateway))
	g.mux.HandleFunc("POST /v1/admin/workbench/rudy/gateway/verifications", routeHandler(g.verifyRudyGateway))
	g.route("GET /v1/admin/workbench/rudy/gateway/verifications/{work_id}", adminSession, "", getRudyVerification)
	g.route("POST /v1/admin/workbench/rudy/gateway/activate", adminSession, "rudy.gateway.activate", activateRudyGateway)
}

func (op *operation) authorizeRudyGateway() error {
	return op.authorizeProviderAction(providerSettingsWrite, "")
}

func (op *operation) rudyGatewayDraft() (*rudyGatewayDraft, error) {
	d := rudyGatewayDraft{ID: rudyGatewayDraftID}
	err := op.row(`SELECT d.provider_id,d.name,d.endpoint,d.version,d.connection_version,d.credential,
		(d.credential IS NOT NULL OR p.credential IS NOT NULL),d.discovery_status,d.discovery_error_code,
		d.discovered_at,d.models,COALESCE(d.activation_work_id,''),COALESCE(d.activated_by,''),d.activated_at
		FROM gateway_rudy_gateway_draft d LEFT JOIN gateway_workbench_providers p
		ON p.id=d.provider_id AND d.activation_work_id IS NOT NULL WHERE d.singleton`).
		Scan(&d.ProviderID, &d.Name, &d.Endpoint, &d.Version, &d.ConnectionVersion, &d.credential,
			&d.CredentialConfigured, &d.DiscoveryStatus, &d.DiscoveryErrorCode, &d.DiscoveredAt,
			pq.Array(&d.Models), &d.activationWorkID, &d.activatedBy, &d.activatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if d.DiscoveredAt != nil {
		asUTC(d.DiscoveredAt)
	}
	return &d, err
}

func (op *operation) rudyGatewayState() (rudyGatewayState, error) {
	state := rudyGatewayState{Plan: rudyPlan(), Verifications: []rudyVerification{}}
	if err := op.expireRudyVerifications(); err != nil {
		return state, err
	}
	var err error
	state.Quota, err = op.rudyValidationQuota()
	if err != nil {
		return state, err
	}
	draft, err := op.rudyGatewayDraft()
	if err != nil || draft == nil {
		return state, err
	}
	state.Draft = draft
	// Keep recent history and both sides of a connection comparison for current models.
	rows, err := op.rows(`WITH recent AS (SELECT ordinal FROM gateway_rudy_gateway_verifications ORDER BY ordinal DESC LIMIT 20),
		latest AS (SELECT DISTINCT ON (model_id) ordinal FROM gateway_rudy_gateway_verifications
			WHERE connection_version=$1 AND model_id=ANY($2::text[]) ORDER BY model_id,ordinal DESC),
		previous AS (SELECT DISTINCT ON (model_id) ordinal FROM gateway_rudy_gateway_verifications
			WHERE connection_version<$1 AND model_id=ANY($2::text[]) ORDER BY model_id,connection_version DESC,ordinal DESC)
		SELECT `+rudyVerificationFields+` FROM gateway_rudy_gateway_verifications
		WHERE ordinal IN (SELECT ordinal FROM recent UNION SELECT ordinal FROM latest UNION SELECT ordinal FROM previous) ORDER BY ordinal DESC`,
		draft.ConnectionVersion, pq.Array(draft.Models))
	if err != nil {
		return state, err
	}
	state.Verifications, err = collect(rows, scanRudyVerification)
	if err != nil || draft.activationWorkID == "" {
		return state, err
	}
	work, err := op.rudyVerification(draft.activationWorkID)
	if err != nil {
		return state, err
	}
	state.Activation = &rudyGatewayActivation{ProviderModelRef: work.ProviderModelRef, WorkID: work.ID,
		DraftVersion: draft.Version, ConfirmedBy: draft.activatedBy, ConfirmedAt: draft.activatedAt.UTC()}
	return state, nil
}

func getRudyGateway(op *operation) (reply, error) {
	if err := op.authorizeRudyGateway(); err != nil {
		return reply{}, err
	}
	state, err := op.rudyGatewayState()
	return respond(http.StatusOK, state), err
}

func putRudyGateway(op *operation) (reply, error) {
	if err := op.authorizeRudyGateway(); err != nil {
		return reply{}, err
	}
	var body struct {
		ProviderID      string  `json:"provider_id"`
		Name            string  `json:"name"`
		Endpoint        string  `json:"endpoint"`
		Credential      *string `json:"credential"`
		ExpectedVersion *int64  `json:"expected_version"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(body.ProviderID) || !validLabel(body.Name, 256) || !fallbackEndpoint(body.Endpoint) ||
		body.ExpectedVersion == nil || *body.ExpectedVersion < 0 {
		return reply{}, invalid("Invalid Gateway draft configuration or expected_version")
	}
	draft, err := op.rudyGatewayDraft()
	if err != nil {
		return reply{}, err
	}
	var version int64
	if draft != nil {
		version = draft.Version
		if draft.activationWorkID != "" {
			return reply{}, errState
		}
	}
	if *body.ExpectedVersion != version {
		return reply{}, errVersion
	}
	if err := op.requireUnusedRudyProvider(body.ProviderID); err != nil {
		return reply{}, err
	}
	endpoint := strings.TrimRight(body.Endpoint, "/")
	connectionChanged := draft == nil || draft.ProviderID != body.ProviderID || draft.Endpoint != endpoint || body.Credential != nil
	decodedEndpoint, _ := url.PathUnescape(endpoint)
	publicFields := []any{body.ProviderID, body.Name, endpoint, decodedEndpoint}
	var credential []byte
	if draft != nil && len(draft.credential) != 0 {
		previous, err := op.gateway.openCredential(providerCredentialScope, draft.ProviderID, draft.credential)
		if err != nil && !connectionChanged {
			return reply{}, err
		}
		if previous != "" && echoesCredential(publicFields, previous) {
			return reply{}, invalid("Invalid Gateway draft configuration")
		}
		if !connectionChanged {
			credential = draft.credential
		}
	}
	var secret string
	if body.Credential != nil {
		secret = *body.Credential
	}
	if secret != "" {
		if len(secret) > 8192 || strings.IndexFunc(secret, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 ||
			echoesCredential(publicFields, secret) {
			return reply{}, invalid("Invalid Gateway credential")
		}
		credential, err = op.gateway.sealCredential(providerCredentialScope, body.ProviderID, secret)
		if err != nil {
			return reply{}, err
		}
	}
	if draft == nil {
		_, err = op.exec(`INSERT INTO gateway_rudy_gateway_draft (provider_id,name,endpoint,credential) VALUES ($1,$2,$3,$4)`,
			body.ProviderID, body.Name, endpoint, nullableBytes(credential))
	} else {
		_, err = op.exec(`UPDATE gateway_rudy_gateway_draft SET provider_id=$1,name=$2,endpoint=$3,credential=$4,version=version+1,
			connection_version=connection_version+CASE WHEN $5 THEN 1 ELSE 0 END,
			discovery_status=CASE WHEN $5 THEN 'pending' ELSE discovery_status END,
			discovery_error_code=CASE WHEN $5 THEN '' ELSE discovery_error_code END,
			discovered_at=CASE WHEN $5 THEN NULL ELSE discovered_at END,
			models=CASE WHEN $5 THEN ARRAY[]::text[] ELSE models END WHERE singleton`,
			body.ProviderID, body.Name, endpoint, nullableBytes(credential), connectionChanged)
	}
	if err != nil {
		return reply{}, err
	}
	op.event.ResourceID, op.event.DraftID, op.event.DraftVersion = body.ProviderID, rudyGatewayDraftID, version+1
	state, err := op.rudyGatewayState()
	return respond(http.StatusOK, state), err
}

func (op *operation) requireUnusedRudyProvider(id string) error {
	var exists bool
	if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_workbench_providers WHERE id=$1)`, id).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return errRudyProviderExists
	}
	return nil
}

func (g *Gateway) discoverRudyGateway(r *http.Request) (reply, error) {
	var job providerSyncJob
	_, err := g.execute(r, adminSession, "rudy.gateway.discover", func(op *operation) (reply, error) {
		if err := op.authorizeRudyGateway(); err != nil {
			return reply{}, err
		}
		var body struct {
			ExpectedVersion int64 `json:"expected_version"`
		}
		if err := decode(r, &body, false); err != nil {
			return reply{}, err
		}
		draft, err := op.rudyGatewayDraft()
		if err != nil {
			return reply{}, err
		}
		if draft == nil || draft.activationWorkID != "" || len(draft.credential) == 0 {
			return reply{}, errState
		}
		if body.ExpectedVersion != draft.Version {
			return reply{}, errVersion
		}
		job = providerSyncJob{id: draft.ProviderID, kind: providerOpenAI, endpoint: draft.Endpoint,
			credential: draft.credential, version: draft.ConnectionVersion}
		op.event.ResourceID, op.event.DraftID, op.event.DraftVersion = draft.ProviderID, draft.ID, draft.Version
		err = op.row(`UPDATE gateway_rudy_gateway_draft SET discovery_sequence=discovery_sequence+1,
			discovery_status='pending',discovery_error_code='',discovered_at=NULL,models=ARRAY[]::text[]
			WHERE singleton RETURNING discovery_sequence`).Scan(&job.sequence)
		return reply{}, err
	})
	if err != nil {
		return reply{}, err
	}
	result := g.discoverProvider(context.WithoutCancel(r.Context()), job)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), rudyFinishTimeout)
	defer cancel()
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return reply{}, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	status := "succeeded"
	if result.errorCode != "" {
		status = "failed"
	}
	if result.models == nil {
		result.models = []string{}
	}
	updated, err := op.exec(`UPDATE gateway_rudy_gateway_draft SET discovery_status=$3,discovery_error_code=$4,discovered_at=$5,models=$6
		WHERE singleton AND connection_version=$1 AND discovery_sequence=$2 AND activation_work_id IS NULL`,
		job.version, job.sequence, status, result.errorCode, now, pq.Array(result.models))
	if err != nil {
		return reply{}, err
	}
	if count, err := updated.RowsAffected(); err != nil || count == 0 {
		if err != nil {
			return reply{}, err
		}
		return reply{}, errVersion
	}
	if err := op.commit(); err != nil {
		return reply{}, err
	}
	return g.execute(r, adminSession, "", getRudyGateway)
}

func activateRudyGateway(op *operation) (reply, error) {
	if err := op.authorizeRudyGateway(); err != nil {
		return reply{}, err
	}
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var body struct {
		ExpectedVersion int64  `json:"expected_version"`
		WorkID          string `json:"work_id"`
		Confirmed       bool   `json:"confirmed"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !body.Confirmed || !validID(body.WorkID) || body.ExpectedVersion < 1 {
		return reply{}, invalid("A draft version, verification work ID, and confirmation are required")
	}
	draft, err := op.rudyGatewayDraft()
	if err != nil {
		return reply{}, err
	}
	if draft == nil {
		return reply{}, errState
	}
	if draft.Version != body.ExpectedVersion {
		return reply{}, errVersion
	}
	if draft.activationWorkID != "" {
		if draft.activationWorkID != body.WorkID || draft.activatedBy != op.actor.Actor.ID {
			return reply{}, errState
		}
		op.event.Action = ""
		return getRudyGateway(op)
	}
	op.event.DraftID, op.event.DraftVersion = draft.ID, draft.Version
	work, err := op.rudyVerification(body.WorkID)
	if err != nil && !errors.Is(err, errNotFound) {
		return reply{}, err
	}
	if work.Status != "succeeded" || work.ConnectionVersion != draft.ConnectionVersion || work.ProviderID != draft.ProviderID ||
		len(draft.credential) == 0 || draft.DiscoveryStatus != "succeeded" || !slices.Contains(draft.Models, work.ModelID) {
		return reply{}, errRudyEvidence
	}
	op.event.RequestID = work.ID
	latest, err := op.latestRudyVerification(draft.ConnectionVersion, work.ModelID)
	if err != nil {
		return reply{}, err
	}
	if latest.ID != work.ID {
		return reply{}, errRudyEvidence
	}
	if err := op.requireUnusedRudyProvider(draft.ProviderID); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_workbench_providers (id,kind,name,endpoint,enabled,credential,last_sync_attempt_at)
		VALUES ($1,$2,$3,$4,true,$5,$6)`, draft.ProviderID, providerOpenAI, draft.Name, draft.Endpoint, draft.credential, draft.DiscoveredAt); err != nil {
		return reply{}, err
	}
	if err := op.saveProviderCatalog(providerSyncJob{id: draft.ProviderID, kind: providerOpenAI}, providerCatalog{models: draft.Models}); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_workbench_provider_models SET enabled=false WHERE provider_id=$1 AND model_id<>$2`,
		draft.ProviderID, work.ModelID); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_rudy_gateway_draft SET credential=NULL,activation_work_id=$1,activated_by=$2,activated_at=$3
		WHERE singleton`, work.ID, op.actor.Actor.ID, op.now); err != nil {
		return reply{}, err
	}
	if err := op.seedRudyChatRoute(work); err != nil {
		return reply{}, err
	}
	op.event.ResourceID, op.event.ReasonCode = draft.ProviderID+"/"+work.ModelID, "verified_first_gateway"
	state, err := op.rudyGatewayState()
	return respond(http.StatusOK, state), err
}
