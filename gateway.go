// Package gateway provides the Corgi HTTP API for embedding in a host.
package gateway

import (
	"context"

	core "github.com/whippet/corgi/internal/gateway"
)

type (
	Gateway                         = core.Gateway
	Config                          = core.Config
	SessionConfig                   = core.SessionConfig
	A2AConfig                       = core.A2AConfig
	Role                            = core.Role
	Identity                        = core.Identity
	IdentityProvider                = core.IdentityProvider
	AdminConfig                     = core.AdminConfig
	AgentResourcePolicyHostApproval = core.AgentResourcePolicyHostApproval
	RudySandboxTestSite             = core.RudySandboxTestSite
	AdminIdentity                   = core.AdminIdentity
	AdminIdentityProvider           = core.AdminIdentityProvider
	OIDCConfig                      = core.OIDCConfig
	BootstrapToken                  = core.BootstrapToken
	Actor                           = core.Actor
	Scope                           = core.Scope
	Grant                           = core.Grant
	WorkbenchScopeMapping           = core.WorkbenchScopeMapping
	WorkbenchConsumerIdentity       = core.WorkbenchConsumerIdentity
	ProviderModelRef                = core.ProviderModelRef
	WorkbenchPublishedCatalog       = core.WorkbenchPublishedCatalog
	WorkbenchGroupRoute             = core.WorkbenchGroupRoute
	WorkbenchTaskTarget             = core.WorkbenchTaskTarget
	WorkbenchTaskSubmission         = core.WorkbenchTaskSubmission

	Project    = core.Project
	ProjectKey = core.ProjectKey
	Workspace  = core.Workspace
	Policy     = core.Policy
	AuditEvent = core.AuditEvent

	Agent                    = core.Agent
	AgentPricing             = core.AgentPricing
	AgentLifecycle           = core.AgentLifecycle
	AgentLifecycleChange     = core.AgentLifecycleChange
	CompanyAgent             = core.CompanyAgent
	CompanyAgentSummary      = core.CompanyAgentSummary
	CompanyAgentSnapshot     = core.CompanyAgentSnapshot
	AgentCustomization       = core.AgentCustomization
	WorkspaceAgentAssignment = core.WorkspaceAgentAssignment

	Node           = core.Node
	NodeCredential = core.NodeCredential
	AssignmentWork = core.AssignmentWork
	Task           = core.Task
	AttemptLease   = core.AttemptLease
	ResourceLease  = core.ResourceLease
	Model          = core.Model
	ToolGrant      = core.ToolGrant
)

const (
	RolePlatformAdmin            = core.RolePlatformAdmin
	RoleProjectAdmin             = core.RoleProjectAdmin
	RoleProject                  = core.RoleProject
	RoleOperator                 = core.RoleOperator
	RoleAuditor                  = core.RoleAuditor
	PermissionAuditExport        = core.PermissionAuditExport
	PermissionWorkflowApprove    = core.PermissionWorkflowApprove
	PermissionAgentLifecycleRead = core.PermissionAgentLifecycleRead
	PermissionAgentLifecycleEdit = core.PermissionAgentLifecycleEdit
	A2APath                      = core.A2APath
	A2AAgentCardPath             = core.A2AAgentCardPath
	PermissionEvaluationRead     = core.PermissionEvaluationRead
	PermissionEvaluationRun      = core.PermissionEvaluationRun
)

// Open migrates the configured database and starts lease expiration.
func Open(ctx context.Context, cfg Config) (*Gateway, error) {
	return core.Open(ctx, cfg)
}

// OpenWithAdmin enables enterprise admin authentication with a v1 Config.
func OpenWithAdmin(ctx context.Context, cfg Config, admin AdminConfig) (*Gateway, error) {
	return core.OpenWithAdmin(ctx, cfg, admin)
}

// OpenWithMetrics enables metrics alongside enterprise admin authentication.
func OpenWithMetrics(ctx context.Context, cfg Config, admin AdminConfig) (*Gateway, error) {
	return core.OpenWithMetrics(ctx, cfg, admin)
}
