// Package gateway provides the Corgi HTTP API for embedding in a host.
package gateway

import (
	"context"

	core "github.com/whippet/corgi/internal/gateway"
)

type (
	Gateway          = core.Gateway
	Config           = core.Config
	A2AConfig        = core.A2AConfig
	MetricsConfig    = core.MetricsConfig
	Role             = core.Role
	Identity         = core.Identity
	IdentityProvider = core.IdentityProvider

	Project    = core.Project
	ProjectKey = core.ProjectKey
	Workspace  = core.Workspace
	Policy     = core.Policy
	AuditEvent = core.AuditEvent

	Agent                    = core.Agent
	AgentPricing             = core.AgentPricing
	CompanyAgent             = core.CompanyAgent
	CompanyAgentSummary      = core.CompanyAgentSummary
	CompanyAgentSnapshot     = core.CompanyAgentSnapshot
	AgentCustomization       = core.AgentCustomization
	WorkspaceAgentAssignment = core.WorkspaceAgentAssignment

	Node           = core.Node
	AssignmentWork = core.AssignmentWork
	Task           = core.Task
	AttemptLease   = core.AttemptLease
	ResourceLease  = core.ResourceLease
	Model          = core.Model
	ToolGrant      = core.ToolGrant
)

const (
	RolePlatformAdmin = core.RolePlatformAdmin
	RoleProjectAdmin  = core.RoleProjectAdmin
	RoleProject       = core.RoleProject
	A2APath           = core.A2APath
	A2AAgentCardPath  = core.A2AAgentCardPath
)

// Open migrates the configured database and starts lease expiration.
func Open(ctx context.Context, cfg Config) (*Gateway, error) {
	return core.Open(ctx, cfg)
}
