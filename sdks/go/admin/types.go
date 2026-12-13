package admin

import "time"

// Session represents the authenticated admin actor, role assignments, and visible workspaces.
type Session struct {
	Actor       Actor             `json:"actor"`
	Assignments []RoleAssignment  `json:"assignments"`
	Workspaces  []SessionWorkspace `json:"workspaces,omitempty"`
}

// Actor identifies an authenticated admin actor.
type Actor struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Role string `json:"role,omitempty"`
}

// RoleAssignment describes an effective role binding on an admin session.
type RoleAssignment struct {
	ID          string         `json:"id"`
	Role        string         `json:"role"`
	Scope       map[string]any `json:"scope,omitempty"`
	Permissions []string       `json:"permissions,omitempty"`
	Revision    int            `json:"revision,omitempty"`
	Actions     []string       `json:"actions,omitempty"`
}

// SessionWorkspace lists a workspace and its project IDs visible to the session.
type SessionWorkspace struct {
	ID         string   `json:"id"`
	ProjectIDs []string `json:"project_ids,omitempty"`
}

// Consumer represents a registered OAuth or Project Key consumer binding under a Project.
type Consumer struct {
	ConsumerID  string     `json:"consumer_id"`
	WorkspaceID string     `json:"workspace_id,omitempty"`
	ProjectID   string     `json:"project_id,omitempty"`
	Issuer      string     `json:"issuer,omitempty"`
	ClientID    string     `json:"client_id,omitempty"`
	Enabled     bool       `json:"enabled"`
	Actions     []string   `json:"actions"`
	Targets     []string   `json:"targets"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

// PutConsumerRequest replaces a consumer's authorization binding.
// For OAuth consumers, provide Issuer and ClientID. For Project Key consumers, omit both.
type PutConsumerRequest struct {
	Issuer   string   `json:"issuer,omitempty"`
	ClientID string   `json:"client_id,omitempty"`
	Enabled  bool     `json:"enabled"`
	Actions  []string `json:"actions"`
	Targets  []string `json:"targets"`
}

// Key represents a Project Key and its governance metadata.
type Key struct {
	ID              string     `json:"id"`
	WorkspaceID     string     `json:"workspace_id"`
	ProjectID       string     `json:"project_id"`
	Name            string     `json:"name"`
	LineageID       string     `json:"lineage_id,omitempty"`
	SupersedesKeyID *string    `json:"supersedes_key_id,omitempty"`
	Environment     string     `json:"environment,omitempty"`
	OwnerActorID    string     `json:"owner_actor_id,omitempty"`
	OwningTeam      string     `json:"owning_team,omitempty"`
	Description     *string    `json:"description,omitempty"`
	Status          string     `json:"status,omitempty"`
	SuspendedReason *string    `json:"suspended_reason,omitempty"`
	HandoverState   string     `json:"handover_state,omitempty"`
	RateLimitRPS    int        `json:"rate_limit_rps,omitempty"`
	MaxConcurrency  int        `json:"max_concurrency,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
	RevokeAfter     *time.Time `json:"revoke_after,omitempty"`
	LastUsedAt      *time.Time `json:"last_used_at,omitempty"`
}

// IssuedKey is returned when a Project Key is created, rotated, or issued from an approved request.
// Token is only returned once.
type IssuedKey struct {
	Key   Key    `json:"key"`
	Token string `json:"token"`
}

// CreateKeyRequest is the payload for POST .../keys (typically environment="non_prod").
type CreateKeyRequest struct {
	Name           string     `json:"name"`
	Environment    string     `json:"environment"`
	OwnerActorID   string     `json:"owner_actor_id"`
	OwningTeam     string     `json:"owning_team"`
	Description    string     `json:"description,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	RateLimitRPS   *int       `json:"rate_limit_rps,omitempty"`
	MaxConcurrency *int       `json:"max_concurrency,omitempty"`
}

// UpdateKeyRequest is the partial update payload for PATCH .../keys/{key_id}.
type UpdateKeyRequest struct {
	OwnerActorID   *string `json:"owner_actor_id,omitempty"`
	OwningTeam     *string `json:"owning_team,omitempty"`
	Description    *string `json:"description,omitempty"`
	RateLimitRPS   *int    `json:"rate_limit_rps,omitempty"`
	MaxConcurrency *int    `json:"max_concurrency,omitempty"`
}

// RotateKeyRequest is the optional payload for POST .../keys/{key_id}/rotate.
type RotateKeyRequest struct {
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	OverlapDays *int       `json:"overlap_days,omitempty"`
}

// ClaimKeyRequest is the optional payload for POST .../keys/{key_id}/claim.
type ClaimKeyRequest struct {
	OwningTeam string `json:"owning_team,omitempty"`
}

// KeyRequest represents a production Project Key approval request.
type KeyRequest struct {
	ID                string     `json:"id"`
	WorkspaceID       string     `json:"workspace_id"`
	ProjectID         string     `json:"project_id"`
	Name              string     `json:"name"`
	Environment       string     `json:"environment"`
	OwnerActorID      string     `json:"owner_actor_id"`
	OwningTeam        string     `json:"owning_team"`
	Description       *string    `json:"description,omitempty"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	ReplacesLineageID *string    `json:"replaces_lineage_id,omitempty"`
	Status            string     `json:"status"`
	RequestedBy       string     `json:"requested_by,omitempty"`
	DecidedBy         *string    `json:"decided_by,omitempty"`
	DecidedAt         *time.Time `json:"decided_at,omitempty"`
	Reason            *string    `json:"reason,omitempty"`
	RequestExpiresAt  *time.Time `json:"request_expires_at,omitempty"`
	KeyID             *string    `json:"key_id,omitempty"`
}

// CreateKeyRequestInput is the payload for POST .../key-requests.
type CreateKeyRequestInput struct {
	Name              string     `json:"name"`
	Environment       string     `json:"environment"`
	OwnerActorID      string     `json:"owner_actor_id"`
	OwningTeam        string     `json:"owning_team"`
	Description       string     `json:"description,omitempty"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	ReplacesLineageID string     `json:"replaces_lineage_id,omitempty"`
}

// ListKeyRequestsQuery filters GET /v1/admin/key-requests.
type ListKeyRequestsQuery struct {
	WorkspaceID string
	ProjectID   string
	Status      string
}
