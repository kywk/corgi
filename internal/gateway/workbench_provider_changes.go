package gateway

import (
	"bytes"
	"database/sql"
	"errors"
	"net/http"
	"time"
)

type modelChange struct {
	ModelID string `json:"model_id"`
	Enabled *bool  `json:"enabled"`
}

type modelApplyItem struct {
	modelChange
	ObservedVersion int64  `json:"observed_version"`
	Key             string `json:"idempotency_key"`
}

type modelDependency struct {
	Kind string `json:"kind"`
	Scope
	AgentID string `json:"agent_id,omitempty"`
	UserID  string `json:"user_id,omitempty"`
}

type modelImpact struct {
	ModelID         string            `json:"model_id"`
	Enabled         bool              `json:"enabled"`
	CurrentEnabled  bool              `json:"current_enabled"`
	Present         bool              `json:"present"`
	ObservedVersion int64             `json:"observed_version"`
	Complete        bool              `json:"impact_complete"`
	CanApply        bool              `json:"can_apply"`
	Dependencies    []modelDependency `json:"dependencies"`
}

type modelPreview struct {
	ID        string        `json:"preview_id"`
	ExpiresAt time.Time     `json:"expires_at"`
	Items     []modelImpact `json:"items"`
}

type modelApplyRequest struct {
	ID    string           `json:"preview_id"`
	Items []modelApplyItem `json:"items"`
}

type modelChangeResult struct {
	ModelID  string `json:"model_id"`
	Status   string `json:"status"`
	Reason   string `json:"reason_code,omitempty"`
	Version  int64  `json:"version,omitempty"`
	Replayed bool   `json:"replayed"`
}

func validateModelChanges(items []modelChange) error {
	if len(items) == 0 || len(items) > 100 {
		return invalid("Expected 1 to 100 model changes")
	}
	seen := map[string]bool{}
	for _, item := range items {
		if !validProviderModelID(item.ModelID) || item.Enabled == nil || seen[item.ModelID] {
			return invalid("Invalid or duplicate model change")
		}
		seen[item.ModelID] = true
	}
	return nil
}

func (body modelApplyRequest) validate() error {
	if !validID(body.ID) {
		return invalid("Invalid preview_id")
	}
	keys := map[string]bool{}
	changes := make([]modelChange, len(body.Items))
	for i, item := range body.Items {
		if !validID(item.Key) || keys[item.Key] || item.ObservedVersion < 1 {
			return invalid("Invalid observed_version or duplicate or invalid idempotency_key")
		}
		keys[item.Key] = true
		changes[i] = item.modelChange
	}
	return validateModelChanges(changes)
}

// Completeness depends on the actor's coverage, never on whether hidden rows exist.
func (op *operation) fullModelImpactAccess() bool {
	for _, action := range []string{workbenchPlatformPolicyWrite, workbenchAgentWrite, workbenchSettingsRead, workbenchProviderGrantWrite, workbenchProviderSettingsWrite, workbenchProviderRead} {
		if !op.can(Gate(action), Scope{}) {
			return false
		}
		for _, r := range op.actor.actionRevocations {
			if r.Action == action {
				return false
			}
		}
	}
	return true
}

func (op *operation) modelDependencies(provider, model string) ([]modelDependency, error) {
	args := []any{provider, model, op.can(workbenchPlatformPolicyWrite, Scope{}), op.can(workbenchProviderSettingsWrite, Scope{})}
	agents := op.scopeFilter(workbenchAgentWrite, &args, "a.workspace_id", "a.project_id")
	users := op.scopeFilter(workbenchSettingsRead, &args, "t.workspace_id", "t.project_id")
	grants := op.scopeFilterSQL(workbenchProviderGrantWrite, "g.workspace_id", &args)
	rows, err := op.rows(`SELECT 'agent', '', '', id, '' FROM gateway_company_agents
		WHERE provider_id=$1 AND model_id=$2 AND deleted_at IS NULL AND $3::boolean
		UNION ALL SELECT 'assignment',a.workspace_id,a.project_id,a.agent_id,'' FROM gateway_project_agents a
        JOIN `+managedProjectRows+` p ON (p.workspace_id,p.id)=(a.workspace_id,a.project_id)
		WHERE a.provider_id=$1 AND a.model_id=$2 AND `+agents+`
		UNION ALL SELECT DISTINCT 'user',t.workspace_id,t.project_id,'',t.user_id
		FROM gateway_task_model_bindings b JOIN gateway_tasks t ON t.id=b.task_id
		WHERE b.provider_id=$1 AND b.model_id=$2 AND t.status IN ('queued','running','waiting_input','waiting_auth','cancelling')
		AND t.user_id<>'' AND `+users+`
		UNION ALL SELECT 'grant',g.workspace_id,'','','' FROM gateway_provider_grants g
		WHERE g.provider_id=$1 AND g.enabled AND `+grants+`
		UNION ALL SELECT 'rudy','','','','' FROM (SELECT routes FROM gateway_rudy_chat_settings ORDER BY version DESC LIMIT 1) s
		WHERE $4 AND routes @> jsonb_build_array(jsonb_build_object('provider_id',$1::text,'model_id',$2::text))
		ORDER BY 1,2,3,4,5`, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (modelDependency, error) {
		var d modelDependency
		err := row.Scan(&d.Kind, &d.WorkspaceID, &d.ProjectID, &d.AgentID, &d.UserID)
		return d, err
	})
}

func (m modelImpact) ready(p workbenchProvider, gatewayRoute bool) bool {
	// A stale or absent catalog must never prevent an emergency disable.
	if !m.Enabled || !gatewayRoute {
		return true
	}
	return m.Present && p.Available && p.SyncStatus == "succeeded" &&
		(p.ConnectionMode != providerOutbound || p.ConnectionState == "connected")
}

func (op *operation) inspectModel(p workbenchProvider, item modelChange) (modelImpact, []byte, bool, error) {
	m := modelImpact{ModelID: item.ModelID, Enabled: *item.Enabled, Complete: op.fullModelImpactAccess()}
	var gatewayRoute bool
	err := op.row(`SELECT enabled,present,change_version,'gateway'=ANY(routes) FROM gateway_provider_models
		WHERE provider_id=$1 AND model_id=$2`, p.ID, item.ModelID).Scan(&m.CurrentEnabled, &m.Present, &m.ObservedVersion, &gatewayRoute)
	if err != nil {
		return m, nil, false, missing(err)
	}
	m.Dependencies, err = op.modelDependencies(p.ID, item.ModelID)
	if err != nil {
		return m, nil, false, err
	}
	ready := m.ready(p, gatewayRoute)

	// Availability is rechecked on every try. A transient disconnect can recover
	// without invalidating the approved dependencies.
	digest := jsonHash(struct {
		ProviderVersion int64
		Dependencies    []modelDependency
	}{p.Version, m.Dependencies})
	m.CanApply = m.Complete && ready
	return m, digest, ready, nil
}

func previewProviderModelChanges(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	if err := op.authorizeProviderAction(providerRead, ""); err != nil {
		return reply{}, err
	}
	var body struct {
		Items []modelChange `json:"items"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if err := validateModelChanges(body.Items); err != nil {
		return reply{}, err
	}
	p, err := op.workbenchProvider(op.request.PathValue("provider_id"))
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("preview-")
	if err != nil {
		return reply{}, err
	}
	out := modelPreview{ID: id, ExpiresAt: op.now.Add(10 * time.Minute)}
	if _, err := op.exec(`DELETE FROM gateway_model_changes WHERE applied_version IS NULL AND expires_at<$1`, op.now.Add(-24*time.Hour)); err != nil {
		return reply{}, err
	}
	for _, item := range body.Items {
		m, hash, _, err := op.inspectModel(p, item)
		if err != nil {
			return reply{}, err
		}
		if m.Complete {
			_, err = op.exec(`INSERT INTO gateway_model_changes
				(preview_id,actor_id,provider_id,model_id,enabled,observed_version,impact_hash,expires_at)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, op.actor.Actor.ID, p.ID, m.ModelID, m.Enabled, m.ObservedVersion, hash, out.ExpiresAt)
			if err != nil {
				return reply{}, err
			}
		}
		out.Items = append(out.Items, m)
	}
	return respond(http.StatusOK, out), nil
}

// execute authenticates again and commits the receipt, model and audit together.
// Validate the whole envelope before the first write, even for subset retries.
func (g *Gateway) applyProviderModelChanges(r *http.Request) (reply, error) {
	var body modelApplyRequest
	var actor string
	var results []modelChangeResult
	for i := 0; i == 0 || i < len(body.Items); i++ {
		_, err := g.execute(r, workbenchProviderSettingsWrite, "provider.model.apply", func(op *operation) (reply, error) {
			if !op.namedReleaseActor() || (i > 0 && actor != op.actor.Actor.ID) {
				return reply{}, errForbidden
			}
			for _, action := range []string{providerRead, providerSettingsWrite} {
				if err := op.authorizeProviderAction(action, ""); err != nil {
					return reply{}, err
				}
			}
			if i == 0 {
				actor = op.actor.Actor.ID
				if err := decode(r, &body, false); err != nil {
					return reply{}, err
				}
				if err := body.validate(); err != nil {
					return reply{}, err
				}
			}
			item := body.Items[i]
			provider := r.PathValue("provider_id")
			op.event.ResourceID = provider + "/" + item.ModelID
			op.event.RequestID = item.Key
			result, err := op.applyModelChange(provider, body.ID, item)
			if err != nil {
				return reply{}, err
			}
			if result.Replayed {
				op.event.Action = ""
			} else if result.Reason != "" {
				op.event.Outcome = result.Status
				op.event.ReasonCode = result.Reason
			} else {
				op.event.PreviousRevision = item.ObservedVersion
				op.event.Revision = result.Version
				if *item.Enabled {
					op.event.ReasonCode = "enabled"
				} else {
					op.event.ReasonCode = "disabled"
				}
			}
			results = append(results, result)
			return reply{}, nil
		})
		if err != nil {
			return reply{}, err
		}
	}
	return respond(http.StatusOK, map[string]any{"items": results}), nil
}

func (op *operation) applyModelChange(provider, preview string, item modelApplyItem) (modelChangeResult, error) {
	result := modelChangeResult{ModelID: item.ModelID}
	reject := func(status, reason string) (modelChangeResult, error) {
		result.Status, result.Reason = status, reason
		return result, nil
	}
	if !op.fullModelImpactAccess() {
		return reject("not_executed", "forbidden")
	}
	actor := op.actor.Actor.ID
	var keyUsed bool
	err := op.row(`SELECT EXISTS(SELECT 1 FROM gateway_model_changes WHERE actor_id=$1 AND idempotency_key=$2
		AND (preview_id,provider_id,model_id,enabled,observed_version) IS DISTINCT FROM ($3::text,$4::text,$5::text,$6::boolean,$7::bigint))`,
		actor, item.Key, preview, provider, item.ModelID, *item.Enabled, item.ObservedVersion).Scan(&keyUsed)
	if err != nil {
		return result, err
	}
	if keyUsed {
		return reject("conflict", "idempotency_conflict")
	}
	var enabled, invalidated bool
	var observed int64
	var hash []byte
	var expires time.Time
	var key sql.NullString
	var applied sql.NullInt64
	err = op.row(`SELECT enabled,observed_version,impact_hash,expires_at,idempotency_key,applied_version,invalidated
		FROM gateway_model_changes WHERE preview_id=$1 AND actor_id=$2 AND provider_id=$3 AND model_id=$4 FOR UPDATE`,
		preview, actor, provider, item.ModelID).Scan(&enabled, &observed, &hash, &expires, &key, &applied, &invalidated)
	if errors.Is(err, sql.ErrNoRows) {
		return reject("not_executed", "not_found")
	}
	if err != nil {
		return result, err
	}
	if key.Valid && key.String != item.Key {
		return reject("conflict", "idempotency_conflict")
	}
	if enabled != *item.Enabled || observed != item.ObservedVersion {
		return reject("conflict", "version_conflict")
	}
	if applied.Valid {
		result.Status, result.Version, result.Replayed = "succeeded", applied.Int64, true
		return result, nil
	}
	if invalidated {
		return reject("conflict", "impact_changed")
	}
	if !op.now.Before(expires) {
		return reject("conflict", "preview_expired")
	}
	p, err := op.workbenchProvider(provider)
	if errors.Is(err, errNotFound) {
		return reject("not_executed", "not_found")
	}
	if err != nil {
		return result, err
	}
	m, current, ready, err := op.inspectModel(p, item.modelChange)
	if errors.Is(err, errNotFound) {
		return reject("not_executed", "not_found")
	}
	if err != nil {
		return result, err
	}
	if m.ObservedVersion != observed {
		return reject("conflict", "version_conflict")
	}
	if !bytes.Equal(hash, current) {
		// Restoring a revoked grant cannot make a rejected preview valid again.
		if _, err := op.exec(`UPDATE gateway_model_changes SET invalidated=true,idempotency_key=$3
			WHERE preview_id=$1 AND model_id=$2`, preview, item.ModelID, item.Key); err != nil {
			return result, err
		}
		return reject("conflict", "impact_changed")
	}
	if !ready {
		if _, err := op.exec(`UPDATE gateway_model_changes SET idempotency_key=$3 WHERE preview_id=$1 AND model_id=$2`, preview, item.ModelID, item.Key); err != nil {
			return result, err
		}
		return reject("failed", "model_unavailable")
	}
	err = op.row(`UPDATE gateway_provider_models SET enabled=$3
		WHERE provider_id=$1 AND model_id=$2 AND change_version=$4 RETURNING change_version`,
		provider, item.ModelID, enabled, observed).Scan(&result.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return reject("conflict", "version_conflict")
	}
	if err != nil {
		return result, err
	}
	if _, err := op.exec(`UPDATE gateway_model_changes SET idempotency_key=$3,applied_version=$4
		WHERE preview_id=$1 AND model_id=$2`, preview, item.ModelID, item.Key, result.Version); err != nil {
		return result, err
	}
	if m.CurrentEnabled != enabled {
		if err := op.notifyProvider(provider, WakePolicy); err != nil {
			return result, err
		}
		if err := op.expire(); err != nil {
			return result, err
		}
	}
	result.Status = "succeeded"
	return result, nil
}
