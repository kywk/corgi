package gateway

import (
	"encoding/json"
	"reflect"
	"time"
)

const (
	keyEnvironmentProd    = "prod"
	keyEnvironmentNonProd = "non_prod"
)

type keyMetadata struct {
	Environment  string  `json:"environment"`
	OwnerActorID string  `json:"owner"`
	OwningTeam   string  `json:"owningTeam"`
	Description  *string `json:"description"`
}

type keyGovernanceProjection struct {
	Status          string  `json:"status"`
	SuspendedReason *string `json:"suspendedReason"`
	HandoverState   string  `json:"handoverState"`
	RateLimitRPS    int64   `json:"rateLimitRps"`
	MaxConcurrency  int64   `json:"maxConcurrency"`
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
	OwnerActorID json.RawMessage `json:"owner"`
	OwningTeam   json.RawMessage `json:"owningTeam"`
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
		{"owner", input.OwnerActorID, &metadata.OwnerActorID, validID},
		{"owningTeam", input.OwningTeam, &metadata.OwningTeam, validID},
	} {
		if field.raw == nil {
			continue
		}
		var value string
		if json.Unmarshal(field.raw, &value) != nil || !field.valid(value) || keyLeakSourceCredential.MatchString(value) {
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

var errKeyApproval = &apiError{403, "approval_required", "Approval is required"}

type keyWrite struct {
	AccessClient clientReference `json:"accessClient"`
	Revision     *int64          `json:"revision"`
	Name         *string         `json:"name"`
	Grants       json.RawMessage `json:"grants"`
	keyMetadataInput
	keyTrafficLimitInput
}

func (b keyWrite) apply(k *ProjectKey) error {
	if b.AccessClient != "" {
		if k.AccessClient != "" && k.AccessClient != string(b.AccessClient) {
			return errConflict
		}
		k.AccessClient = string(b.AccessClient)
	}
	m, err := b.metadata()
	if err != nil {
		return err
	}
	if b.Name != nil {
		k.Name = *b.Name
	}
	if m.Environment != "" {
		if k.Environment != "" && k.Environment != m.Environment {
			return errKeyApproval
		}
		k.Environment = m.Environment
	}
	if m.OwnerActorID != "" {
		if k.HandoverState != "" && k.HandoverState != "none" && m.OwnerActorID != k.OwnerActorID {
			return errState
		}
		k.OwnerActorID = m.OwnerActorID
	}
	if m.OwningTeam != "" {
		k.OwningTeam = m.OwningTeam
	}
	if b.Description != nil {
		k.Description = m.Description
	}
	if !validLabel(k.Name, 256) || keyLeakSourceCredential.MatchString(k.Name) || k.Description != nil && keyLeakSourceCredential.MatchString(*k.Description) || k.Environment == "" || k.OwnerActorID == "" || k.OwningTeam == "" {
		return invalid("name, environment, owner and owningTeam are required")
	}
	if b.Grants != nil {
		if string(b.Grants) == "null" {
			return invalid("grants must be an array")
		}
		var grants []keyGrant
		if err := decodeKeyGrants(b.Grants, &grants); err != nil {
			return err
		}
		k.Grants = grants
	}
	for _, x := range []struct {
		raw  json.RawMessage
		dest *int64
		name string
	}{{b.RateLimitRPS, &k.RateLimitRPS, "rateLimitRps"}, {b.MaxConcurrency, &k.MaxConcurrency, "maxConcurrency"}} {
		n, err := readKeyLimit(x.raw, x.name)
		if err != nil {
			return err
		}
		if n != nil {
			*x.dest = *n
		}
	}
	return nil
}

func issueKey(op *operation) (reply, error) {
	var b struct {
		keyWrite
		ExpiresAt *time.Time `json:"expiresAt"`
	}
	if err := decode(op.request, &b, false); err != nil {
		return reply{}, err
	}
	w, err := op.keyWorkspace(workbenchKeyIssue, b.Revision)
	if err != nil {
		return reply{}, err
	}
	k := ProjectKey{WorkspaceID: w}
	if err := b.apply(&k); err != nil {
		return reply{}, err
	}
	if k.Environment == keyEnvironmentProd {
		return reply{}, errKeyApproval
	}
	return op.saveKey(k, b.ExpiresAt)
}

func updateKeyMetadata(op *operation) (reply, error) {
	var b keyWrite
	if err := decode(op.request, &b, false); err != nil {
		return reply{}, err
	}
	k, err := op.manageKey(workbenchKeyIssue, b.Revision)
	if err != nil {
		return reply{}, err
	}
	if k.RevokedAt != nil {
		return reply{}, errState
	}
	old := k
	if err := b.apply(&k); err != nil {
		return reply{}, err
	}
	if b.Grants != nil || b.RateLimitRPS != nil || b.MaxConcurrency != nil {
		if err := op.validateGrants(&k, false); err != nil {
			return reply{}, err
		}
	}
	if k.Environment == keyEnvironmentProd && expandsGrants(old.Grants, k.Grants) {
		return reply{}, errKeyApproval
	}
	if reflect.DeepEqual(old, k) {
		op.event.Action = ""
		return respond(200, k), nil
	}
	if !reflect.DeepEqual(old.Grants, k.Grants) {
		if err := op.replaceGrants(k); err != nil {
			return reply{}, err
		}
	}
	audit, err := json.Marshal(map[string]any{"before": old.Grants, "after": k.Grants, "maskedKey": k.TokenMask})
	if err != nil {
		return reply{}, err
	}
	op.event.Reason = string(audit)
	_, err = op.exec(`UPDATE gateway_key_lineages SET name=$3,owner_actor_id=$4,owning_team=$5,description=$6,rate_limit_rps=$7,max_concurrency=$8 WHERE workspace_id=$1 AND lineage_id=$2`, k.WorkspaceID, k.LineageID, k.Name, k.OwnerActorID, k.OwningTeam, k.Description, k.RateLimitRPS, k.MaxConcurrency)
	if err != nil {
		return reply{}, err
	}
	return op.keyResult(k)
}
