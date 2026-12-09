package gateway

import (
	"encoding/json"
	"time"
)

const (
	keyEnvironmentProd    = "prod"
	keyEnvironmentNonProd = "non_prod"
)

const keyMetadataFields = `,environment,owner_actor_id,owning_team,description`

type keyMetadata struct {
	Environment  string  `json:"environment"`
	OwnerActorID string  `json:"owner_actor_id"`
	OwningTeam   string  `json:"owning_team"`
	Description  *string `json:"description"`
}

type keyGovernanceProjection struct {
	Status          string  `json:"status"`
	SuspendedReason *string `json:"suspended_reason"`
	HandoverState   string  `json:"handover_state"`
	RateLimitRPS    int64   `json:"rate_limit_rps"`
	MaxConcurrency  int64   `json:"max_concurrency"`
}

func (op *operation) scanKey(row scanner) (ProjectKey, error) {
	key, err := scanKey(row)
	if err == nil {
		key.projectGovernance(op.now)
	}
	return key, err
}

func (key *ProjectKey) projectGovernance(now time.Time) {
	switch {
	case key.RevokedAt != nil:
		key.Status = "revoked"
	case key.ExpiresAt != nil && !key.ExpiresAt.After(now):
		key.Status = "expired"
	case key.suspendedAt != nil:
		key.Status = "suspended"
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
		value *string
		valid func(string) bool
	}{
		{"environment", input.Environment, &metadata.Environment, func(s string) bool {
			return s == keyEnvironmentProd || s == keyEnvironmentNonProd
		}},
		{"owner_actor_id", input.OwnerActorID, &metadata.OwnerActorID, validID},
		{"owning_team", input.OwningTeam, &metadata.OwningTeam, validID},
	} {
		if field.raw == nil {
			continue
		}
		var value string
		if json.Unmarshal(field.raw, &value) != nil || !field.valid(value) {
			return keyMetadata{}, invalid("Invalid " + field.name)
		}
		*field.value = value
	}
	if input.Description != nil {
		var value *string
		if json.Unmarshal(input.Description, &value) != nil || value != nil && !validLabel(*value, 256) {
			return keyMetadata{}, invalid("Invalid description")
		}
		metadata.Description = value
	}
	return metadata, nil
}

func (op *operation) issueKeyWithMetadata(p Project, key ProjectKey, metadata keyMetadataInput, expiry *time.Time) (reply, error) {
	var err error
	key.keyMetadata, err = metadata.metadata()
	if err != nil {
		return reply{}, err
	}
	if key.Environment == "" || key.OwnerActorID == "" || key.OwningTeam == "" {
		return reply{}, invalid("environment, owner_actor_id and owning_team are required")
	}
	if key.Environment == keyEnvironmentProd {
		return reply{}, &apiError{403, "approval_required", "Approval is required"}
	}
	settings, err := op.loadGovernanceSettings()
	if err != nil {
		return reply{}, err
	}
	latest, err := governanceDeadline(op.now, settings.NonProdMaxDays)
	if err != nil {
		return reply{}, err
	}
	if expiry == nil {
		expiry = &latest
	} else if expiry.Truncate(time.Microsecond).After(latest) {
		return reply{}, invalid("expires_at exceeds the non-production key lifetime")
	}
	return op.saveKey(p, key, expiry)
}

func updateKeyMetadata(op *operation) (reply, error) {
	project, key, err := op.manageKey(workbenchKeyIssue)
	if err != nil {
		return reply{}, err
	}
	var body struct {
		OwnerActorID json.RawMessage `json:"owner_actor_id"`
		OwningTeam   json.RawMessage `json:"owning_team"`
		Description  json.RawMessage `json:"description"`
		keyTrafficLimitInput
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	metadata, err := keyMetadataInput{
		OwnerActorID: body.OwnerActorID,
		OwningTeam:   body.OwningTeam,
		Description:  body.Description,
	}.metadata()
	if err != nil {
		return reply{}, err
	}
	rps, concurrency, err := body.keyTrafficLimitInput.validate(project.Limits)
	if err != nil {
		return reply{}, err
	}
	updated, err := op.scanKey(op.row(`UPDATE gateway_keys SET
		owner_actor_id=COALESCE(NULLIF($4,''),owner_actor_id),
		owning_team=COALESCE(NULLIF($5,''),owning_team),
		description=COALESCE($6,description),
		rate_limit_rps=COALESCE($7,rate_limit_rps), max_concurrency=COALESCE($8,max_concurrency)
		WHERE workspace_id=$1 AND project_id=$2 AND id=$3
		RETURNING `+keyFields, key.WorkspaceID, key.ProjectID, key.ID, metadata.OwnerActorID, metadata.OwningTeam, metadata.Description,
		rps, concurrency))
	if err != nil {
		return reply{}, err
	}
	return respond(200, updated), nil
}
