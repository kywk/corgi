package gateway

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf16"
)

type AgentLifecycle struct {
	OwnerActorID *string `json:"owner_actor_id"`
	Purpose      *string `json:"purpose"`
}

const agentPurposeLimit = 1000

func decodeAgentLifecycle(raw json.RawMessage, inherited AgentLifecycle) (AgentLifecycle, error) {
	if raw == nil {
		return inherited, nil
	}
	var fields *struct {
		OwnerActorID json.RawMessage `json:"owner_actor_id"`
		Purpose      json.RawMessage `json:"purpose"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&fields); err != nil || fields == nil {
		return inherited, invalid("lifecycle must be an object with owner_actor_id and/or purpose")
	}
	if fields.OwnerActorID != nil {
		var owner *string
		if err := json.Unmarshal(fields.OwnerActorID, &owner); err != nil || owner != nil && !validID(*owner) {
			return inherited, invalid("Invalid owner_actor_id")
		}
		inherited.OwnerActorID = owner
	}
	if fields.Purpose != nil {
		var purpose *string
		if err := json.Unmarshal(fields.Purpose, &purpose); err != nil || purpose != nil &&
			(strings.TrimSpace(*purpose) == "" || strings.ContainsRune(*purpose, 0) || len(utf16.Encode([]rune(*purpose))) > agentPurposeLimit) {
			return inherited, invalid("purpose must be null or non-blank text of at most 1000 UTF-16 code units")
		}
		inherited.Purpose = purpose
	}
	return inherited, nil
}

func (l AgentLifecycle) empty() bool { return l.OwnerActorID == nil && l.Purpose == nil }

func lifecycleField(field string) bool {
	return field == "lifecycle.owner_actor_id" || field == "lifecycle.purpose"
}

func equalLifecycleField(a, b *string) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func lifecycleChanges(before, after AgentLifecycle) []ReleaseChange {
	var changes []ReleaseChange
	for _, field := range []struct {
		name          string
		before, after *string
	}{
		{"lifecycle.owner_actor_id", before.OwnerActorID, after.OwnerActorID},
		{"lifecycle.purpose", before.Purpose, after.Purpose},
	} {
		if !equalLifecycleField(field.before, field.after) {
			a, _ := json.Marshal(field.before)
			b, _ := json.Marshal(field.after)
			changes = append(changes, ReleaseChange{Field: field.name, Before: a, After: b})
		}
	}
	return changes
}

func (op *operation) canReadAgentLifecycle() bool {
	return op.authorizePermission(PermissionAgentLifecycleRead, Scope{}, RolePlatformAdmin, RoleAuditor) == nil
}

func (op *operation) requireAgentLifecycleEdit(target ReleaseTarget) error {
	if target.ProjectID != "" || !op.namedReleaseActor() {
		return errForbidden
	}
	return op.authorizePermission(PermissionAgentLifecycleEdit, target.Scope, RolePlatformAdmin)
}

func (op *operation) validateAgentLifecycleOwner(owner *string) error {
	if owner == nil {
		return nil
	}
	var known bool
	if err := op.row("SELECT EXISTS (SELECT 1 FROM gateway_admin_actors WHERE id=$1)", *owner).Scan(&known); err != nil {
		return err
	}
	if !known {
		return invalid("owner_actor_id must identify a known enterprise actor")
	}
	return nil
}

// Old revisions and drafts omit lifecycle on disk. Readers with field access
// see explicit nulls; readers without it receive neither field.
func projectLifecycleSettings(raw json.RawMessage, allowed bool) (json.RawMessage, *AgentLifecycle) {
	if len(raw) == 0 {
		return raw, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, nil
	}
	if !allowed {
		if _, exists := fields["lifecycle"]; !exists {
			return raw, nil
		}
		delete(fields, "lifecycle")
		projected, _ := json.Marshal(fields)
		return projected, nil
	}
	var lifecycle AgentLifecycle
	if value := fields["lifecycle"]; value != nil && json.Unmarshal(value, &lifecycle) != nil {
		return nil, nil
	}
	fields["lifecycle"], _ = json.Marshal(lifecycle)
	projected, _ := json.Marshal(fields)
	return projected, &lifecycle
}

func projectLifecyclePreflight(p *ReleasePreflight, allowed bool) *ReleasePreflight {
	if p == nil || allowed {
		return p
	}
	out := *p
	out.Changes = slices.DeleteFunc(slices.Clone(p.Changes), func(change ReleaseChange) bool { return lifecycleField(change.Field) })
	return &out
}

type AgentLifecycleChange struct {
	Scope        Scope           `json:"scope"`
	BaseRevision int64           `json:"base_revision"`
	Changes      []ReleaseChange `json:"changes"`
}

func (op *operation) auditAgentLifecycle(grant Grant, baseRevision int64, changes []ReleaseChange) {
	if len(changes) != 0 {
		op.event.LifecycleChange = &AgentLifecycleChange{Scope: grant.Scope, BaseRevision: baseRevision, Changes: changes}
	}
}
