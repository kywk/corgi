// Package gateway provides the Corgi HTTP API for embedding in a host.
package gateway

import (
	"context"
	"github.com/whippet/corgi/internal/connector/session"

	core "github.com/whippet/corgi/internal/gateway"
)

type (
	Connectors                      = core.Connectors
	ConnectorConfig                 = core.ConnectorConfig
	ConnectorTarget                 = session.Endpoint
	ConnectorTargets                = session.Targets
	ArtifactConfig                  = core.ArtifactConfig
	Gateway                         = core.Gateway
	Config                          = core.Config
	SessionConfig                   = core.SessionConfig
	OAuthConfig                     = core.OAuthConfig
	RemoteConfig                    = core.RemoteConfig
	RemoteTarget                    = core.RemoteTarget
	AdminConfig                     = core.AdminConfig
	AgentResourcePolicyHostApproval = core.AgentResourcePolicyHostApproval
	RudySandboxTestSite             = core.RudySandboxTestSite
	AdminIdentity                   = core.AdminIdentity
	AdminIdentityProvider           = core.AdminIdentityProvider
	LDAPConfig                      = core.LDAPConfig
	BootstrapToken                  = core.BootstrapToken
	Actor                           = core.Actor
	RoleAssignment                  = core.RoleAssignment
	Scope                           = core.Scope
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
	ToolGrant      = core.ToolGrant
)

const (
	PermissionAuditExport   = core.PermissionAuditExport
	PermissionKeyLeakReport = core.PermissionKeyLeakReport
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

func NewConnectors(cfg map[string]ConnectorConfig) (*Connectors, error) {
	return core.NewConnectors(cfg)
}
