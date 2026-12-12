package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lib/pq"
)

const (
	providerOpenAI          = "openai_compatible"
	providerManager         = "mcp_manager"
	providerCredentialScope = "provider"

	providerRead          = "provider.read"
	providerSettingsWrite = "provider.settings.write"
	providerGrantWrite    = "provider.grant.write"
	providerBindingRead   = "agent.write"
)

type workbenchProvider struct {
	MaxWorkers           *int64     `json:"max_workers,omitempty"`
	BusyWorkers          *int64     `json:"busy_workers,omitempty"`
	ID                   string     `json:"id"`
	Kind                 string     `json:"kind"`
	Name                 string     `json:"name"`
	Endpoint             string     `json:"endpoint"`
	Enabled              bool       `json:"enabled"`
	CredentialConfigured bool       `json:"credential_configured"`
	Available            bool       `json:"available"`
	Version              int64      `json:"version"`
	SyncStatus           string     `json:"sync_status"`
	SyncErrorCode        string     `json:"sync_error_code,omitempty"`
	LastSyncAttemptAt    *time.Time `json:"last_sync_attempt_at"`
	LastSyncSuccessAt    *time.Time `json:"last_sync_success_at"`
	ManagerRevision      *int64     `json:"manager_revision,omitempty"`
	AvailableUntil       *time.Time `json:"available_until,omitempty"`
	ConnectionMode       string     `json:"connection_mode"`
	ConnectionState      string     `json:"connection_state"`
	Transport            *string    `json:"transport"`
	LastSeenAt           *time.Time `json:"last_seen_at"`
	SessionEpoch         *int64     `json:"session_epoch"`
}

// ProviderModelRef identifies an upstream without interpreting a model name as a Provider.
type ProviderModelRef struct {
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
}

func (m ProviderModelRef) valid() bool {
	return validID(m.ProviderID) && validProviderModelID(m.ModelID)
}

func validProviderModelID(id string) bool {
	return validLabel(id, 256) && utf8.ValidString(id) &&
		strings.IndexFunc(id, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) == -1
}

type workbenchProviderModel struct {
	ProviderModelRef
	Enabled  bool               `json:"enabled"`
	Present  bool               `json:"present"`
	Version  int64              `json:"version"`
	Routes   []string           `json:"routes"`
	Fallback *modelFallbackInfo `json:"fallback,omitempty"`
}

type workbenchProviderGrant struct {
	WorkspaceID string `json:"workspace_id"`
	ProviderID  string `json:"provider_id"`
	Enabled     bool   `json:"enabled"`
}

func (g *Gateway) workbenchProviderRoutes() {
	g.route("GET /v1/admin/providers", workbenchProviderRead, "", listWorkbenchProviders)
	g.route("PUT /v1/admin/providers/{provider_id}", workbenchProviderSettingsWrite, "provider.settings.write", putWorkbenchProvider)
	g.route("GET /v1/admin/providers/{provider_id}/models", workbenchProviderRead, "", listWorkbenchProviderModels)
	g.route("PUT /v1/admin/providers/{provider_id}/models/{model_id}", workbenchProviderSettingsWrite, "provider.model.write", putWorkbenchProviderModel)
	g.route("PUT /v1/admin/providers/{provider_id}/models/{model_id}/prices", workbenchModelPriceWrite, "model.price", createModelPrice)
	g.route("POST /v1/admin/providers/{provider_id}/model-changes/preview", workbenchProviderRead, "", previewProviderModelChanges)
	g.mux.HandleFunc("POST /v1/admin/providers/{provider_id}/model-changes/apply", routeHandler(g.applyProviderModelChanges))
	g.mux.HandleFunc("POST /v1/admin/providers/{provider_id}/sync", routeHandler(g.syncWorkbenchProvider))
	g.route("GET /v1/admin/workspaces/{workspace_id}/provider-grants", workbenchProviderGrantWrite, "", listWorkbenchProviderGrants)
	g.route("PUT /v1/admin/workspaces/{workspace_id}/provider-grants/{provider_id}", workbenchProviderGrantWrite, "provider.grant.write", putWorkbenchProviderGrant)
	g.route("GET /v1/admin/workspaces/{workspace_id}/models", workbenchAgentWrite, "", listWorkbenchEligibleModels)
}

func (op *operation) authorizeProviderAction(action, workspaceID string) error {
	return op.authorizeScope(action, workspaceID, "")
}

const workbenchProviderFields = `p.id,p.kind,p.name,p.endpoint,p.enabled,
	(p.credential IS NOT NULL OR EXISTS (SELECT 1 FROM gateway_provider_credentials c WHERE c.provider_id=p.id
		AND c.revoked_at IS NULL AND (c.expires_at IS NULL OR c.expires_at>$1))),p.version,
	p.sync_status,p.sync_error_code,p.last_sync_attempt_at,p.last_sync_success_at,p.manager_revision,p.available_until,p.max_workers,p.busy_workers,
	EXISTS (SELECT 1 FROM gateway_provider_availability a
		WHERE a.provider_id=p.id AND (a.available_until IS NULL OR a.available_until>$1)),
	p.connection_mode,
	CASE WHEN p.connection_mode='outbound' AND p.available_until>$1 AND EXISTS (SELECT 1 FROM gateway_model_provider_sessions s
		JOIN gateway_provider_credentials c ON c.credential_id=s.credential_id
		WHERE s.provider_id=p.id AND s.closed_at IS NULL AND s.last_seen_at>=$2
		AND c.revoked_at IS NULL AND (c.expires_at IS NULL OR c.expires_at>$1)) THEN 'connected' ELSE 'disconnected' END,
	p.session_transport,p.last_seen_at,p.session_epoch`

func scanWorkbenchProvider(row scanner) (workbenchProvider, error) {
	var p workbenchProvider
	err := row.Scan(&p.ID, &p.Kind, &p.Name, &p.Endpoint, &p.Enabled, &p.CredentialConfigured, &p.Version,
		&p.SyncStatus, &p.SyncErrorCode, &p.LastSyncAttemptAt, &p.LastSyncSuccessAt, &p.ManagerRevision, &p.AvailableUntil, &p.MaxWorkers, &p.BusyWorkers, &p.Available,
		&p.ConnectionMode, &p.ConnectionState, &p.Transport, &p.LastSeenAt, &p.SessionEpoch)
	for _, timestamp := range []*time.Time{p.LastSyncAttemptAt, p.LastSyncSuccessAt, p.AvailableUntil, p.LastSeenAt} {
		if timestamp != nil {
			asUTC(timestamp)
		}
	}
	return p, missing(err)
}

func (op *operation) workbenchProvider(id string) (workbenchProvider, error) {
	if !validID(id) {
		return workbenchProvider{}, errNotFound
	}
	return scanWorkbenchProvider(op.row(`SELECT `+workbenchProviderFields+` FROM gateway_providers p WHERE id=$3`, op.now, op.now.Add(-op.gateway.leaseTTL), id))
}

func listWorkbenchProviders(op *operation) (reply, error) {
	if err := op.authorizeProviderAction(providerRead, ""); err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT `+workbenchProviderFields+` FROM gateway_providers p ORDER BY id`, op.now, op.now.Add(-op.gateway.leaseTTL))
	if err != nil {
		return reply{}, err
	}
	providers, err := collect(rows, scanWorkbenchProvider)
	return respond(http.StatusOK, map[string][]workbenchProvider{"providers": providers}), err
}

func putWorkbenchProvider(op *operation) (reply, error) {
	if err := op.authorizeProviderAction(providerSettingsWrite, ""); err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("provider_id")
	var body struct {
		Kind            string  `json:"kind"`
		Name            string  `json:"name"`
		Endpoint        string  `json:"endpoint"`
		Enabled         *bool   `json:"enabled"`
		Credential      *string `json:"credential"`
		ExpectedVersion *int64  `json:"expected_version"`
		ConnectionMode  *string `json:"connection_mode"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	// Omitting connection_mode means inbound. The mode is fixed at creation.
	mode := providerInbound
	if body.ConnectionMode != nil {
		mode = *body.ConnectionMode
	}
	outbound := mode == providerOutbound
	endpointOK := fallbackEndpoint(body.Endpoint)
	if outbound {
		// An outbound Provider is never dialed, and its credentials come from the credentials endpoints.
		endpointOK = body.Endpoint == "" && body.Credential == nil && body.Kind == providerManager
	}
	if !validID(id) || !validLabel(body.Name, 256) || !endpointOK || mode != providerInbound && !outbound ||
		body.Kind != providerOpenAI && body.Kind != providerManager || body.Enabled == nil ||
		body.ExpectedVersion == nil || *body.ExpectedVersion < 0 {
		return reply{}, invalid("Invalid Provider configuration or expected_version")
	}

	var priorKind, priorEndpoint, priorMode string
	var encrypted []byte
	var version int64
	err := op.row(`SELECT kind,endpoint,credential,version,connection_mode FROM gateway_providers WHERE id=$1`, id).
		Scan(&priorKind, &priorEndpoint, &encrypted, &version, &priorMode)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	if version != *body.ExpectedVersion || version != 0 && (priorKind != body.Kind || priorMode != mode) {
		return reply{}, errVersion
	}
	endpoint := body.Endpoint
	if body.Kind == providerOpenAI {
		endpoint = strings.TrimRight(endpoint, "/")
	}
	// A credential is scoped to its original endpoint. Changing that endpoint
	// requires submitting the replacement, or leaving the new endpoint unconfigured.
	resetCatalog := endpoint != priorEndpoint || body.Credential != nil
	if resetCatalog {
		encrypted = nil
	}
	if body.Credential != nil && *body.Credential != "" {
		secret := *body.Credential
		if len(secret) > 8192 || strings.ContainsAny(secret, " \t\r\n\x00") ||
			echoesCredential([]any{id, body.Name, endpoint}, secret) {
			return reply{}, invalid("Invalid Provider credential")
		}
		encrypted, err = op.gateway.sealCredential(providerCredentialScope, id, secret)
		if err != nil {
			return reply{}, err
		}
	}
	var storedCredential any
	if encrypted != nil {
		storedCredential = encrypted
	}
	if version == 0 {
		_, err = op.exec(`INSERT INTO gateway_providers (id,kind,name,endpoint,enabled,credential,connection_mode)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, body.Kind, body.Name, endpoint, *body.Enabled, storedCredential, mode)
	} else {
		_, err = op.exec(`UPDATE gateway_providers SET name=$2,endpoint=$3,enabled=$4,credential=$5,version=version+1,
			manager_revision=CASE WHEN endpoint<>$3 THEN NULL ELSE manager_revision END,
			max_workers=CASE WHEN $6 THEN NULL ELSE max_workers END,busy_workers=CASE WHEN $6 THEN NULL ELSE busy_workers END,
			catalog_verified=catalog_verified AND NOT $6,
			sync_status=CASE WHEN $6 THEN 'pending' ELSE sync_status END,
			sync_error_code=CASE WHEN $6 THEN '' ELSE sync_error_code END,
			last_sync_attempt_at=CASE WHEN $6 THEN NULL ELSE last_sync_attempt_at END,
			available_until=CASE WHEN $6 THEN NULL ELSE available_until END
			WHERE id=$1`, id, body.Name, endpoint, *body.Enabled, storedCredential, resetCatalog)
	}
	if err != nil {
		return reply{}, err
	}
	if resetCatalog && version != 0 {
		// Price versions, fallback approvals and prepared calls follow the model's version.
		if _, err := op.exec(`UPDATE gateway_provider_models SET version=version+1 WHERE provider_id=$1`, id); err != nil {
			return reply{}, err
		}
		if _, err := op.exec(`DELETE FROM gateway_model_circuits WHERE provider_id=$1`, id); err != nil {
			return reply{}, err
		}
	}
	op.event.ResourceID, op.event.Revision = id, version+1
	if outbound && version != 0 {
		// A disabled Provider stops taking offers; connected sessions look again.
		if err := op.notifyProvider(id, WakePolicy); err != nil {
			return reply{}, err
		}
	}
	p, err := op.workbenchProvider(id)
	if err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, p), op.expire()
}

const workbenchProviderModelFields = `provider_id,model_id,enabled,present,version,routes,` + currentModelFallback

func scanWorkbenchProviderModel(row scanner) (workbenchProviderModel, error) {
	var m workbenchProviderModel
	var raw []byte
	err := row.Scan(&m.ProviderID, &m.ModelID, &m.Enabled, &m.Present, &m.Version, pq.Array(&m.Routes), &raw)
	if err == nil && raw != nil {
		err = json.Unmarshal(raw, &m.Fallback)
	}
	return m, missing(err)
}

func listWorkbenchProviderModels(op *operation) (reply, error) {
	if err := op.authorizeProviderAction(providerRead, ""); err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("provider_id")
	if _, err := op.workbenchProvider(id); err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT `+workbenchProviderModelFields+` FROM gateway_provider_models
		WHERE provider_id=$1 ORDER BY model_id`, id)
	if err != nil {
		return reply{}, err
	}
	models, err := collect(rows, scanWorkbenchProviderModel)
	return respond(http.StatusOK, map[string][]workbenchProviderModel{"models": models}), err
}

func putWorkbenchProviderModel(op *operation) (reply, error) {
	if err := op.authorizeProviderAction(providerSettingsWrite, ""); err != nil {
		return reply{}, err
	}
	id, modelID := op.request.PathValue("provider_id"), op.request.PathValue("model_id")
	if !(ProviderModelRef{ProviderID: id, ModelID: modelID}).valid() {
		return reply{}, errNotFound
	}
	var body struct {
		Enabled  *bool           `json:"enabled"`
		Routes   json.RawMessage `json:"routes"`
		Fallback json.RawMessage `json:"fallback"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Enabled == nil {
		return reply{}, invalid("enabled is required")
	}
	var providerKind, providerEndpoint, providerMode string
	err := op.row(`SELECT kind,endpoint,connection_mode FROM gateway_providers WHERE id=$1`, id).
		Scan(&providerKind, &providerEndpoint, &providerMode)
	if err != nil {
		return reply{}, missing(err)
	}
	var priorRoutes []string
	var priorFallback []byte
	var priorVersion, priorFallbackVersion int64
	err = op.row(`SELECT version,routes,fallback,fallback_version FROM gateway_provider_models
		WHERE provider_id=$1 AND model_id=$2`, id, modelID).
		Scan(&priorVersion, pq.Array(&priorRoutes), &priorFallback, &priorFallbackVersion)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	routes, err := parseModelRoutes(body.Routes, priorRoutes)
	if err != nil {
		return reply{}, err
	}
	if !exists && slices.Contains(routes, routeGateway) {
		return reply{}, errNotFound
	}
	if providerKind == providerOpenAI {
		providerEndpoint += "/chat/completions"
	}
	fallback, err := op.providerFallbackForPut(id, modelID, providerEndpoint, providerMode == providerOutbound,
		routes, priorRoutes, priorVersion, priorFallbackVersion, priorFallback, body.Fallback)
	if err != nil {
		return reply{}, err
	}
	var m workbenchProviderModel
	version := max(priorVersion, 1)
	if exists {
		if body.Routes != nil && !slices.Equal(routes, priorRoutes) || body.Fallback != nil && (fallback != nil || priorFallback != nil) {
			version++
		}
		m, err = scanWorkbenchProviderModel(op.row(`UPDATE gateway_provider_models
			SET enabled=$3,version=$6::bigint,routes=$4,fallback=$5,
				fallback_version=CASE WHEN $5::jsonb IS NULL THEN 0::bigint ELSE $6::bigint END
			WHERE provider_id=$1 AND model_id=$2 RETURNING `+workbenchProviderModelFields,
			id, modelID, *body.Enabled, pq.Array(routes), fallback, version))
	} else {
		// Pure node_direct models do not require Gateway catalog discovery.
		m, err = scanWorkbenchProviderModel(op.row(`INSERT INTO gateway_provider_models
			(provider_id,model_id,enabled,present,version,routes,fallback,fallback_version)
			VALUES ($1,$2,$3,false,1,$4,$5,CASE WHEN $5::jsonb IS NULL THEN 0 ELSE 1 END)
			RETURNING `+workbenchProviderModelFields,
			id, modelID, *body.Enabled, pq.Array(routes), fallback))
	}
	if err != nil {
		return reply{}, err
	}
	if version != priorVersion && exists {
		if _, err := op.exec(`DELETE FROM gateway_model_circuits WHERE provider_id=$1 AND model_id=$2`, id, modelID); err != nil {
			return reply{}, err
		}
	}
	op.event.ResourceID = id + "/" + modelID
	if err := op.notifyProvider(id, WakePolicy); err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, m), op.expire()
}

func decodeProviderEnabled(r *http.Request) (bool, error) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decode(r, &body, false); err != nil {
		return false, err
	}
	if body.Enabled == nil {
		return false, invalid("enabled is required")
	}
	return *body.Enabled, nil
}

func listWorkbenchProviderGrants(op *operation) (reply, error) {
	workspaceID := op.request.PathValue("workspace_id")
	if err := op.authorizeProviderAction(providerGrantWrite, workspaceID); err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT workspace_id,provider_id,enabled FROM gateway_provider_grants WHERE workspace_id=$1
		ORDER BY provider_id`, workspaceID)
	if err != nil {
		return reply{}, err
	}
	grants, err := collect(rows, func(row scanner) (workbenchProviderGrant, error) {
		var grant workbenchProviderGrant
		err := row.Scan(&grant.WorkspaceID, &grant.ProviderID, &grant.Enabled)
		return grant, err
	})
	return respond(http.StatusOK, map[string][]workbenchProviderGrant{"grants": grants}), err
}

func putWorkbenchProviderGrant(op *operation) (reply, error) {
	workspaceID := op.request.PathValue("workspace_id")
	if err := op.authorizeProviderAction(providerGrantWrite, workspaceID); err != nil {
		return reply{}, err
	}
	providerID := op.request.PathValue("provider_id")
	if !validID(providerID) {
		return reply{}, errNotFound
	}
	enabled, err := decodeProviderEnabled(op.request)
	if err != nil {
		return reply{}, err
	}
	var grant workbenchProviderGrant
	err = op.row(`INSERT INTO gateway_provider_grants (workspace_id,provider_id,enabled)
		SELECT $1,id,$3 FROM gateway_providers WHERE id=$2
		ON CONFLICT (workspace_id,provider_id) DO UPDATE SET enabled=excluded.enabled
		RETURNING workspace_id,provider_id,enabled`, workspaceID, providerID, enabled).
		Scan(&grant.WorkspaceID, &grant.ProviderID, &grant.Enabled)
	if err != nil {
		return reply{}, missing(err)
	}
	op.event.WorkspaceID, op.event.ResourceID = workspaceID, providerID
	op.event.ReasonCode = "revoked"
	if enabled {
		op.event.ReasonCode = "granted"
	}
	return respond(http.StatusOK, grant), op.expire()
}

func listWorkbenchEligibleModels(op *operation) (reply, error) {
	workspaceID := op.request.PathValue("workspace_id")
	if err := op.authorizeProviderAction(providerBindingRead, workspaceID); err != nil {
		return reply{}, err
	}
	available, err := op.selectableProviderModels(workspaceID, nil)
	if err != nil {
		return reply{}, err
	}
	models := make([]ProviderModelRef, 0, len(available))
	for _, model := range available {
		if model.readyOn(routeGateway) || model.readyOn(routeNodeDirect) {
			models = append(models, model.ref())
		}
	}
	return respond(http.StatusOK, map[string][]ProviderModelRef{"models": models}), nil
}

// requireProviderModel checks whether a Project's Workspace holds an active
// eligible Provider grant for ref.
func (op *operation) requireProviderModel(scope Scope, ref ProviderModelRef) error {
	if !validWorkbenchScope(scope) {
		return errNotFound
	}
	if !ref.valid() {
		return invalid("Invalid Provider or model identifier")
	}
	var permitted bool
	err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_provider_eligible_models m WHERE m.workspace_id=p.workspace_id
		AND m.provider_id=$3 AND m.model_id=$4 AND (m.available_until IS NULL OR m.available_until>$5))
		FROM gateway_projects p WHERE p.workspace_id=$1 AND p.id=$2`,
		scope.WorkspaceID, scope.ProjectID, ref.ProviderID, ref.ModelID, op.now).Scan(&permitted)
	if err != nil {
		return missing(err)
	}
	if !permitted {
		return errPolicy
	}
	return nil
}
