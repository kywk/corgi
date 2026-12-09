package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"time"
)

const (
	keyEnvironmentProd    = "prod"
	keyEnvironmentNonProd = "non_prod"
)

const keyMetadataFields = `,environment,owner_actor_id,owning_team,description`

type keyMetadata struct {
	Environment  *string `json:"environment"`
	OwnerActorID *string `json:"owner_actor_id"`
	OwningTeam   *string `json:"owning_team"`
	Description  *string `json:"description"`
}

func (m keyMetadata) complete() bool {
	return m.Environment != nil && m.OwnerActorID != nil && m.OwningTeam != nil
}

type keyGovernanceProjection struct {
	MetadataComplete bool    `json:"metadata_complete"`
	Status           string  `json:"status"`
	SuspendedReason  *string `json:"suspended_reason"`
	HandoverState    string  `json:"handover_state"`
	RateLimitRPS     int64   `json:"rate_limit_rps"`
	MaxConcurrency   int64   `json:"max_concurrency"`
}

func (op *operation) scanKey(row scanner) (ProjectKey, error) {
	key, err := scanKey(row)
	if err == nil {
		key.projectGovernance(op.now)
	}
	return key, err
}

func (key *ProjectKey) projectGovernance(now time.Time) {
	key.MetadataComplete = key.keyMetadata.complete()
	// The governed wire shape includes defaults until the lifecycle and limit
	// features start storing their state.
	key.HandoverState = "none"
	switch {
	case key.RevokedAt != nil:
		key.Status = "revoked"
	case key.ExpiresAt != nil && !key.ExpiresAt.After(now):
		key.Status = "expired"
	default:
		key.Status = "active"
	}
}

type keyMetadataInput struct {
	Environment  json.RawMessage `json:"environment"`
	OwnerActorID json.RawMessage `json:"owner_actor_id"`
	OwningTeam   json.RawMessage `json:"owning_team"`
	Description  json.RawMessage `json:"description"`
}

func (input keyMetadataInput) metadata() (keyMetadata, error) {
	var metadata keyMetadata
	for _, field := range [...]struct {
		name  string
		raw   json.RawMessage
		value **string
		valid func(string) bool
	}{
		{"environment", input.Environment, &metadata.Environment, func(s string) bool {
			return s == keyEnvironmentProd || s == keyEnvironmentNonProd
		}},
		{"owner_actor_id", input.OwnerActorID, &metadata.OwnerActorID, validID},
		{"owning_team", input.OwningTeam, &metadata.OwningTeam, validID},
		{"description", input.Description, &metadata.Description, func(s string) bool { return validLabel(s, 256) }},
	} {
		if field.raw == nil {
			continue
		}
		var value string
		if json.Unmarshal(field.raw, &value) != nil || !field.valid(value) {
			return keyMetadata{}, invalid("Invalid " + field.name)
		}
		*field.value = &value
	}
	return metadata, nil
}

func (op *operation) issueKeyWithMetadata(p Project, key ProjectKey, metadata keyMetadataInput, expiry *time.Time) (reply, error) {
	var err error
	key.keyMetadata, err = metadata.metadata()
	if err != nil {
		return reply{}, err
	}
	if key.Environment != nil && *key.Environment == keyEnvironmentProd {
		return reply{}, &apiError{403, "approval_required", "Approval is required"}
	}
	settings, err := op.loadGovernanceSettings()
	if err != nil {
		return reply{}, err
	}
	incomplete := !key.keyMetadata.complete() || key.Description == nil
	if incomplete && settings.MetadataRequiredFrom != nil && !op.now.Before(*settings.MetadataRequiredFrom) {
		return reply{}, invalid("Invalid request")
	}
	if key.Environment != nil && *key.Environment == keyEnvironmentNonProd {
		latest, err := governanceDeadline(op.now, settings.NonProdMaxDays)
		if err != nil {
			return reply{}, err
		}
		if expiry == nil {
			expiry = &latest
		} else if expiry.Truncate(time.Microsecond).After(latest) {
			return reply{}, invalid("expires_at exceeds the non-production key lifetime")
		}
	}
	out, err := op.saveKey(p, key, expiry)
	if err == nil && incomplete {
		out.headers = map[string]string{
			"Deprecation": "true",
			"Warning":     `299 - "metadata_required"`,
		}
	}
	return out, err
}

func updateKeyMetadata(op *operation) (reply, error) {
	project, key, err := op.manageKey()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		keyMetadataInput
		keyTrafficLimitInput
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	metadata, err := body.metadata()
	if err != nil {
		return reply{}, err
	}
	if metadata.Environment != nil {
		if key.Environment != nil {
			return reply{}, errState
		}
		if *metadata.Environment == keyEnvironmentNonProd {
			if err := op.authorizeKeyBackfill(key); err != nil {
				return reply{}, err
			}
		}
	}
	rps, concurrency, err := body.keyTrafficLimitInput.validate(project.Limits)
	if err != nil {
		return reply{}, err
	}
	updated, err := op.scanKey(op.row(`UPDATE gateway_keys SET
		environment=COALESCE($3,environment), owner_actor_id=COALESCE($4,owner_actor_id),
		owning_team=COALESCE($5,owning_team), description=COALESCE($6,description),
		rate_limit_rps=COALESCE($7,rate_limit_rps), max_concurrency=COALESCE($8,max_concurrency)
		WHERE project_id=$1 AND id=$2 AND ($3::text IS NULL OR environment IS NULL)
		RETURNING `+keyFields, key.ProjectID, key.ID, metadata.Environment, metadata.OwnerActorID, metadata.OwningTeam, metadata.Description,
		rps, concurrency))
	if err == errNotFound && metadata.Environment != nil {
		return reply{}, errState
	}
	if err != nil {
		return reply{}, err
	}
	op.event.CredentialID = key.ID
	if metadata.Environment != nil {
		op.event.ReasonCode = "environment_backfilled"
	}
	return respond(200, updated), nil
}

func (op *operation) authorizeKeyBackfill(key ProjectKey) error {
	if op.authorize(Scope{ProjectID: key.ProjectID}, RolePlatformAdmin) == nil {
		return nil
	}
	grants, err := op.workbenchLegacyGrants(workbenchWorkspaceRoute(workbenchKeyApprove, RoleProjectAdmin), key.ProjectID)
	if err != nil {
		return err
	}
	for _, workspaceID := range key.WorkspaceIDs {
		if !slices.ContainsFunc(grants, func(grant Grant) bool {
			return grant.Scope.covers(Scope{ProjectID: key.ProjectID, WorkspaceID: workspaceID})
		}) {
			return errForbidden
		}
	}
	return nil
}

func rotateGovernedKey(op *operation) (reply, error) {
	settings, err := op.loadGovernanceSettings()
	if err != nil {
		return reply{}, err
	}
	if settings.RotationOverlapDefaultDays == rotationOverlapDefaultDays && settings.RotationOverlapMaxDays == rotationOverlapMaxDays {
		return rotateKey(op)
	}
	var body struct {
		credentialLifetime
		OverlapDays json.RawMessage `json:"overlap_days"`
	}
	if err := decode(op.request, &body, true); err != nil {
		return reply{}, err
	}
	days := settings.RotationOverlapDefaultDays
	if body.OverlapDays != nil {
		days = 0
		if json.Unmarshal(body.OverlapDays, &days) != nil || days < 1 || days > settings.RotationOverlapMaxDays {
			return reply{}, invalid("Invalid request")
		}
	}
	until, err := governanceDeadline(op.now, days)
	if err != nil {
		return reply{}, err
	}
	// Reuse the existing rotation transaction and its state checks. Its input
	// accepts up to the initial limit; a larger configured value is persisted
	// below, in the same transaction as the successful rotation.
	raw, err := json.Marshal(struct {
		credentialLifetime
		OverlapDays int `json:"overlap_days"`
	}{body.credentialLifetime, min(days, rotationOverlapMaxDays)})
	if err != nil {
		return reply{}, err
	}
	request := op.request.Clone(op.ctx)
	request.Header.Set("Content-Type", "application/json")
	request.Body = io.NopCloser(bytes.NewReader(raw))
	op.request = request
	out, err := rotateKey(op)
	if err != nil || days <= rotationOverlapMaxDays {
		return out, err
	}
	_, err = op.exec(`UPDATE gateway_keys SET revoke_after=$1 WHERE project_id=$2 AND id=$3`,
		until, request.PathValue("project_id"), request.PathValue("key_id"))
	return out, err
}
