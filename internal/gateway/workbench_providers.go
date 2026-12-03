package gateway

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	providerOpenAI          = "openai_compatible"
	providerManager         = "mcp_manager"
	providerCredentialScope = "workbench/provider"

	providerRead          = "provider.read"
	providerSettingsWrite = "provider.settings.write"
	providerGrantWrite    = "provider.grant.write"
	providerBindingRead   = "agent.write"
)

type workbenchProvider struct {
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
	Enabled bool `json:"enabled"`
	Present bool `json:"present"`
}

type workbenchProviderGrant struct {
	WorkspaceID string `json:"workspace_id"`
	ProviderID  string `json:"provider_id"`
	Enabled     bool   `json:"enabled"`
}

func (g *Gateway) workbenchProviderRoutes() {
	g.route("GET /v1/admin/workbench/providers", adminSession, "", listWorkbenchProviders)
	g.route("PUT /v1/admin/workbench/providers/{provider_id}", adminSession, "provider.settings.write", putWorkbenchProvider)
	g.route("GET /v1/admin/workbench/providers/{provider_id}/models", adminSession, "", listWorkbenchProviderModels)
	g.route("PUT /v1/admin/workbench/providers/{provider_id}/models/{model_id}", adminSession, "provider.model.write", putWorkbenchProviderModel)
	g.mux.HandleFunc("POST /v1/admin/workbench/providers/{provider_id}/sync", routeHandler(g.syncWorkbenchProvider))
	g.route("GET /v1/admin/workbench/workspaces/{workspace_id}/provider-grants", adminSession, "", listWorkbenchProviderGrants)
	g.route("PUT /v1/admin/workbench/workspaces/{workspace_id}/provider-grants/{provider_id}", adminSession, "provider.grant.write", putWorkbenchProviderGrant)
	g.route("GET /v1/admin/workbench/workspaces/{workspace_id}/models", adminSession, "", listWorkbenchEligibleModels)
}

// Authorize these actions through the existing, global v1 platform grant until
// the PW03 Workbench action gate is installed. Scoped legacy grants are not
// interpreted as canonical Workspace grants.
func (op *operation) authorizeProviderAction(action, workspaceID string) error {
	if err := op.authorize(Scope{}, RolePlatformAdmin); err != nil {
		return err
	}
	switch action {
	case providerRead, providerSettingsWrite:
		if workspaceID == "" {
			return nil
		}
	case providerGrantWrite, providerBindingRead:
		if !validID(workspaceID) {
			return errNotFound
		}
		var id string
		return missing(op.row(`SELECT id FROM gateway_workbench_workspaces WHERE id=$1`, workspaceID).Scan(&id))
	}
	return errForbidden
}

const workbenchProviderFields = `p.id,p.kind,p.name,p.endpoint,p.enabled,p.credential IS NOT NULL,p.version,
	p.sync_status,p.sync_error_code,p.last_sync_attempt_at,p.last_sync_success_at,p.manager_revision,p.available_until,
	EXISTS (SELECT 1 FROM gateway_workbench_provider_availability a
		WHERE a.provider_id=p.id AND (a.available_until IS NULL OR a.available_until>$1))`

func scanWorkbenchProvider(row scanner) (workbenchProvider, error) {
	var p workbenchProvider
	err := row.Scan(&p.ID, &p.Kind, &p.Name, &p.Endpoint, &p.Enabled, &p.CredentialConfigured, &p.Version,
		&p.SyncStatus, &p.SyncErrorCode, &p.LastSyncAttemptAt, &p.LastSyncSuccessAt, &p.ManagerRevision, &p.AvailableUntil, &p.Available)
	for _, timestamp := range []*time.Time{p.LastSyncAttemptAt, p.LastSyncSuccessAt, p.AvailableUntil} {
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
	return scanWorkbenchProvider(op.row(`SELECT `+workbenchProviderFields+` FROM gateway_workbench_providers p WHERE id=$2`, op.now, id))
}

func listWorkbenchProviders(op *operation) (reply, error) {
	if err := op.authorizeProviderAction(providerRead, ""); err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT `+workbenchProviderFields+` FROM gateway_workbench_providers p ORDER BY id`, op.now)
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
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(id) || !validLabel(body.Name, 256) || !fallbackEndpoint(body.Endpoint) ||
		body.Kind != providerOpenAI && body.Kind != providerManager || body.Enabled == nil ||
		body.ExpectedVersion == nil || *body.ExpectedVersion < 0 {
		return reply{}, invalid("Invalid Provider configuration or expected_version")
	}

	var priorKind, priorEndpoint string
	var encrypted []byte
	var version int64
	err := op.row(`SELECT kind,endpoint,credential,version FROM gateway_workbench_providers WHERE id=$1`, id).
		Scan(&priorKind, &priorEndpoint, &encrypted, &version)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	if version != *body.ExpectedVersion || version != 0 && priorKind != body.Kind {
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
		_, err = op.exec(`INSERT INTO gateway_workbench_providers (id,kind,name,endpoint,enabled,credential)
			VALUES ($1,$2,$3,$4,$5,$6)`, id, body.Kind, body.Name, endpoint, *body.Enabled, storedCredential)
	} else {
		_, err = op.exec(`UPDATE gateway_workbench_providers SET name=$2,endpoint=$3,enabled=$4,credential=$5,version=version+1,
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
		// Price versions and prepared calls are anchored to the v1 model's version.
		if _, err := op.exec(`UPDATE gateway_models SET version=version+1 WHERE provider_id=$1`, id); err != nil {
			return reply{}, err
		}
	}
	op.event.ResourceID, op.event.Revision = id, version+1
	p, err := op.workbenchProvider(id)
	if err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, p), op.expire()
}

func scanWorkbenchProviderModel(row scanner) (workbenchProviderModel, error) {
	var m workbenchProviderModel
	err := row.Scan(&m.ProviderID, &m.ModelID, &m.Enabled, &m.Present)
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
	rows, err := op.rows(`SELECT provider_id,model_id,enabled,present FROM gateway_workbench_provider_models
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
	enabled, err := decodeProviderEnabled(op.request)
	if err != nil {
		return reply{}, err
	}
	m, err := scanWorkbenchProviderModel(op.row(`UPDATE gateway_workbench_provider_models SET enabled=$3
		WHERE provider_id=$1 AND model_id=$2 RETURNING provider_id,model_id,enabled,present`, id, modelID, enabled))
	if err != nil {
		return reply{}, err
	}
	op.event.ResourceID = id + "/" + modelID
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
	rows, err := op.rows(`SELECT workspace_id,provider_id,enabled FROM gateway_workbench_provider_grants WHERE workspace_id=$1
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
	err = op.row(`INSERT INTO gateway_workbench_provider_grants (workspace_id,provider_id,enabled)
		SELECT $1,id,$3 FROM gateway_workbench_providers WHERE id=$2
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
	rows, err := op.rows(`SELECT provider_id,model_id FROM gateway_workbench_eligible_models
		WHERE workspace_id=$1 AND (available_until IS NULL OR available_until>$2) ORDER BY provider_id,model_id`, workspaceID, op.now)
	if err != nil {
		return reply{}, err
	}
	models, err := collect(rows, func(row scanner) (ProviderModelRef, error) {
		var ref ProviderModelRef
		err := row.Scan(&ref.ProviderID, &ref.ModelID)
		return ref, err
	})
	return respond(http.StatusOK, map[string][]ProviderModelRef{"models": models}), err
}

// requireProviderModel is for PW06 binding and dispatch transactions. The
// caller authenticates the action and supplies the canonical Project scope.
func (op *operation) requireProviderModel(scope Scope, ref ProviderModelRef) error {
	if !validWorkbenchScope(scope) {
		return errNotFound
	}
	if !ref.valid() {
		return invalid("Invalid Provider or model identifier")
	}
	var permitted bool
	err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_workbench_eligible_models m WHERE m.workspace_id=p.workspace_id
		AND m.provider_id=$3 AND m.model_id=$4 AND (m.available_until IS NULL OR m.available_until>$5))
		FROM gateway_workbench_projects p WHERE p.workspace_id=$1 AND p.id=$2`,
		scope.WorkspaceID, scope.ProjectID, ref.ProviderID, ref.ModelID, op.now).Scan(&permitted)
	if err != nil {
		return missing(err)
	}
	if !permitted {
		return errPolicy
	}
	return nil
}

// legacyProviderModelAllowed leaves existing v1 model IDs on their original
// path. An explicitly linked model needs a confirmed pair and a live grant.
func (op *operation) legacyProviderModelAllowed(projectID, workspaceID, modelID string) (bool, error) {
	if modelID == "" {
		return true, nil
	}
	var allowed bool
	err := op.row(`SELECT NOT EXISTS (SELECT 1 FROM gateway_models m WHERE m.project_id=$1 AND m.id=$3 AND m.provider_id IS NOT NULL
		AND NOT gateway_workbench_provider_allows_legacy($1,$2,m.provider_id,m.provider_model_id,$4))`,
		projectID, workspaceID, modelID, op.now).Scan(&allowed)
	return allowed, err
}

func (op *operation) requireLegacyProviderModel(projectID, workspaceID, modelID string) error {
	allowed, err := op.legacyProviderModelAllowed(projectID, workspaceID, modelID)
	if err != nil {
		return err
	}
	if !allowed {
		return errPolicy
	}
	return nil
}

func (op *operation) putProviderBackedModel(projectID, id, name string, enabled bool, ref ProviderModelRef) (reply, error) {
	if !ref.valid() {
		return reply{}, invalid("Invalid provider_model")
	}
	var modelID string
	if err := op.row(`SELECT model_id FROM gateway_workbench_provider_models WHERE provider_id=$1 AND model_id=$2`,
		ref.ProviderID, ref.ModelID).Scan(&modelID); err != nil {
		return reply{}, missing(err)
	}
	createOnly := op.request.Header.Get("If-None-Match") == "*"
	m, err := scanModel(op.row(`INSERT INTO gateway_models
		(project_id,id,name,endpoint,model,enabled,version,routes,provider_id,provider_model_id)
		VALUES ($1,$2,$3,'',$4,$5,1,ARRAY['gateway'],$6,$4)
		ON CONFLICT (project_id,id) DO UPDATE SET name=excluded.name,enabled=excluded.enabled,version=gateway_models.version+1
		WHERE NOT $7 AND gateway_models.provider_id=excluded.provider_id AND gateway_models.provider_model_id=excluded.provider_model_id
		RETURNING `+modelFields, projectID, id, name, ref.ModelID, enabled, ref.ProviderID, createOnly))
	if err == errNotFound {
		if createOnly {
			return reply{}, errAlreadyExists
		}
		return reply{}, errVersion
	}
	if err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, m), op.expire()
}
