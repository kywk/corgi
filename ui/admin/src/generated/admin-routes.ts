// Generated from contracts/openapi-v1.json by npm run generate:api.
export const routes = {
  "adminRenameSubproject": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject",
    "method": "PATCH",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "adminArchiveSubproject": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject/archive",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listSubprojectAccess": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject-access",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "createSubprojectAccess": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject-access",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "updateSubprojectAccess": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject-access/{grantId}",
    "method": "PATCH",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "grantId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listAdminSubprojects": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subprojects",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "updateSubprojectPolicy": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject-policy",
    "method": "PATCH",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listAuditEvents": {
    "path": "/v1/admin/audit",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": false,
        "location": "query"
      },
      {
        "name": "projectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "location": "query"
      }
    ]
  },
  "listCosts": {
    "path": "/v1/admin/costs",
    "method": "GET",
    "parameters": [
      {
        "name": "projectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "workspaceId",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentId",
        "required": false,
        "location": "query"
      },
      {
        "name": "taskId",
        "required": false,
        "location": "query"
      },
      {
        "name": "currency",
        "required": false,
        "location": "query"
      },
      {
        "name": "from",
        "required": false,
        "location": "query"
      },
      {
        "name": "before",
        "required": false,
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "location": "query"
      },
      {
        "name": "offset",
        "required": false,
        "location": "query"
      }
    ]
  },
  "redeliverConsumerEvent": {
    "path": "/v1/admin/event-deliveries/{id}/redeliver",
    "method": "POST",
    "parameters": [
      {
        "name": "id",
        "required": true,
        "location": "path"
      }
    ]
  },
  "putConsumerEventSubscription": {
    "path": "/v1/admin/event-subscriptions/{id}",
    "method": "PUT",
    "parameters": [
      {
        "name": "id",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listConsumerEventDeliveries": {
    "path": "/v1/admin/event-subscriptions/{id}/deliveries",
    "method": "GET",
    "parameters": [
      {
        "name": "id",
        "required": true,
        "location": "path"
      }
    ]
  },
  "rotateConsumerEventSecret": {
    "path": "/v1/admin/event-subscriptions/{id}/rotate-secret",
    "method": "POST",
    "parameters": [
      {
        "name": "id",
        "required": true,
        "location": "path"
      }
    ]
  },
  "loginAdminSession": {
    "path": "/v1/admin/session",
    "method": "POST",
    "parameters": []
  },
  "getAdminSession": {
    "path": "/v1/admin/session",
    "method": "GET",
    "parameters": []
  },
  "logoutAdminSession": {
    "path": "/v1/admin/session",
    "method": "DELETE",
    "parameters": []
  },
  "loginAdminLDAP": {
    "path": "/v1/admin/session/ldap",
    "method": "POST",
    "parameters": []
  },
  "listWorkspaces": {
    "path": "/v1/admin/workspaces",
    "method": "GET",
    "parameters": [
      {
        "name": "view",
        "required": false,
        "location": "query"
      }
    ]
  },
  "createWorkspace": {
    "path": "/v1/admin/workspaces",
    "method": "POST",
    "parameters": []
  },
  "updateWorkspace": {
    "path": "/v1/admin/workspaces/{workspaceId}",
    "method": "PATCH",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listProjects": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "view",
        "required": false,
        "location": "query"
      }
    ]
  },
  "createProject": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "updateProject": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}",
    "method": "PATCH",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listProjectAgentResources": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "kind",
        "required": false,
        "location": "query"
      },
      {
        "name": "status",
        "required": false,
        "location": "query"
      },
      {
        "name": "q",
        "required": false,
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "location": "query"
      },
      {
        "name": "cursor",
        "required": false,
        "location": "query"
      }
    ]
  },
  "createProjectAgentResource": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "archiveProjectAgentResource": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/archive",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "getProjectAgentResourceDraft": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "putProjectAgentResourceDraft": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "publishProjectAgentResource": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/publish",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "getProjectAgentResourceUsage": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/usage",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "revision",
        "required": false,
        "location": "query"
      }
    ]
  },
  "listProjectAgentResourceVersions": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/versions",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "limit",
        "required": false,
        "location": "query"
      },
      {
        "name": "beforeRevision",
        "required": false,
        "location": "query"
      }
    ]
  },
  "getProjectAgentResourceVersion": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/versions/{revision}",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "revision",
        "required": true,
        "location": "path"
      }
    ]
  },
  "revokeProjectAgentResourceVersion": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/versions/{revision}/revoke",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "revision",
        "required": true,
        "location": "path"
      }
    ]
  },
  "getTaskBudget": {
    "path": "/v1/admin/workspaces/{workspaceId}/task-budgets",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "scope",
        "required": true,
        "location": "query"
      },
      {
        "name": "subjectId",
        "required": true,
        "location": "query"
      },
      {
        "name": "period",
        "required": true,
        "location": "query"
      },
      {
        "name": "currency",
        "required": true,
        "location": "query"
      },
      {
        "name": "at",
        "required": false,
        "location": "query"
      }
    ]
  },
  "putTaskBudget": {
    "path": "/v1/admin/workspaces/{workspaceId}/task-budgets",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "putCostBudget": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/cost-budgets/{currency}",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "currency",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listAccessClients": {
    "path": "/v1/admin/workspaces/{workspaceId}/access-clients",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "putAccessClient": {
    "path": "/v1/admin/workspaces/{workspaceId}/access-clients/{accessClient}",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "accessClient",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listWorkspaceKeys": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "issueWorkspaceKey": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "updateGovernedWorkspaceKey": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}",
    "method": "PATCH",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "location": "path"
      }
    ]
  },
  "claimWorkspaceKeyOwnership": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/claim",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "location": "path"
      }
    ]
  },
  "resumeWorkspaceKey": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/resume",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "location": "path"
      }
    ]
  },
  "rotateWorkspaceKey": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/rotate",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "location": "path"
      }
    ]
  },
  "suspendWorkspaceKey": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/suspend",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "location": "path"
      }
    ]
  },
  "putConsumerProjectStatus": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/status",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "putWorkspaceStatus": {
    "path": "/v1/admin/workspaces/{workspaceId}/status",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "revokeWorkspaceKey": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/revoke",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "location": "path"
      }
    ]
  },
  "revokeAllClientKeys": {
    "path": "/v1/admin/workspaces/{workspaceId}/access-clients/{accessClient}/revoke-all",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "accessClient",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listEventSubscriptions": {
    "path": "/v1/admin/event-subscriptions",
    "method": "GET",
    "parameters": []
  },
  "listAgentGroups": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/groups",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "createAgentGroup": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/groups",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "updateAgentGroup": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/groups/{groupId}",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "groupId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "requestReleaseReview": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/reviews",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listReleaseReviews": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/reviews",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "approveReleaseReview": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/reviews/{reviewId}/approve",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "reviewId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "rejectReleaseReview": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/reviews/{reviewId}/reject",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "reviewId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listUpstreamAgents": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "createUpstreamAgent": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "probeUpstreamAgentCard": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/probe",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "getUpstreamAgent": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "updateUpstreamAgent": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "deleteUpstreamAgent": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}",
    "method": "DELETE",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listUpstreamAgentCredentials": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}/credentials",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "issueUpstreamAgentCredential": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}/credentials",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "rotateUpstreamAgentCredential": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}/credentials/{credentialId}/rotate",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "location": "path"
      },
      {
        "name": "credentialId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "revokeUpstreamAgentCredential": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}/credentials/{credentialId}",
    "method": "DELETE",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "location": "path"
      },
      {
        "name": "credentialId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listWorkspaceMembers": {
    "path": "/v1/admin/workspaces/{workspaceId}/members",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "putWorkspaceMember": {
    "path": "/v1/admin/workspaces/{workspaceId}/members/{userId}",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "userId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "deleteWorkspaceMember": {
    "path": "/v1/admin/workspaces/{workspaceId}/members/{userId}",
    "method": "DELETE",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "location": "path"
      },
      {
        "name": "userId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "listAdminUsers": {
    "path": "/v1/admin/users",
    "method": "GET",
    "parameters": []
  },
  "createAdminUser": {
    "path": "/v1/admin/users",
    "method": "POST",
    "parameters": []
  },
  "updateAdminUser": {
    "path": "/v1/admin/users/{userId}",
    "method": "PATCH",
    "parameters": [
      {
        "name": "userId",
        "required": true,
        "location": "path"
      }
    ]
  },
  "getMonitoringLive": {
    "path": "/v1/admin/monitoring/live",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": false,
        "location": "query"
      },
      {
        "name": "projectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "sourceProjectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "groupId",
        "required": false,
        "location": "query"
      },
      {
        "name": "target",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentId",
        "required": false,
        "location": "query"
      },
      {
        "name": "type",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "skillVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "harnessVersion",
        "required": false,
        "location": "query"
      }
    ]
  },
  "getMonitoringSummary": {
    "path": "/v1/admin/monitoring/summary",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": false,
        "location": "query"
      },
      {
        "name": "projectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "sourceProjectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "groupId",
        "required": false,
        "location": "query"
      },
      {
        "name": "target",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentId",
        "required": false,
        "location": "query"
      },
      {
        "name": "type",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "skillVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "harnessVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "from",
        "required": false,
        "location": "query"
      },
      {
        "name": "before",
        "required": false,
        "location": "query"
      },
      {
        "name": "previousFrom",
        "required": false,
        "location": "query"
      },
      {
        "name": "previousBefore",
        "required": false,
        "location": "query"
      },
      {
        "name": "groupBy",
        "required": false,
        "location": "query"
      },
      {
        "name": "sort",
        "required": false,
        "location": "query"
      }
    ]
  },
  "getMonitoringSeries": {
    "path": "/v1/admin/monitoring/series",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": false,
        "location": "query"
      },
      {
        "name": "projectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "sourceProjectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "groupId",
        "required": false,
        "location": "query"
      },
      {
        "name": "target",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentId",
        "required": false,
        "location": "query"
      },
      {
        "name": "type",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "skillVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "harnessVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "from",
        "required": false,
        "location": "query"
      },
      {
        "name": "before",
        "required": false,
        "location": "query"
      },
      {
        "name": "previousFrom",
        "required": false,
        "location": "query"
      },
      {
        "name": "previousBefore",
        "required": false,
        "location": "query"
      },
      {
        "name": "groupBy",
        "required": false,
        "location": "query"
      },
      {
        "name": "sort",
        "required": false,
        "location": "query"
      },
      {
        "name": "granularity",
        "required": false,
        "location": "query"
      }
    ]
  },
  "listMonitoringTasks": {
    "path": "/v1/admin/monitoring/tasks",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": false,
        "location": "query"
      },
      {
        "name": "projectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "sourceProjectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "groupId",
        "required": false,
        "location": "query"
      },
      {
        "name": "target",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentId",
        "required": false,
        "location": "query"
      },
      {
        "name": "type",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "skillVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "harnessVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "from",
        "required": false,
        "location": "query"
      },
      {
        "name": "before",
        "required": false,
        "location": "query"
      },
      {
        "name": "taskId",
        "required": false,
        "location": "query"
      },
      {
        "name": "attemptId",
        "required": false,
        "location": "query"
      },
      {
        "name": "outcome",
        "required": false,
        "location": "query"
      },
      {
        "name": "reason",
        "required": false,
        "location": "query"
      },
      {
        "name": "unit",
        "required": false,
        "location": "query"
      },
      {
        "name": "timeBasis",
        "required": false,
        "location": "query"
      },
      {
        "name": "sort",
        "required": false,
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "location": "query"
      },
      {
        "name": "cursor",
        "required": false,
        "location": "query"
      }
    ]
  },
  "getMonitoringTask": {
    "path": "/v1/admin/monitoring/tasks/{taskId}",
    "method": "GET",
    "parameters": [
      {
        "name": "taskId",
        "required": true,
        "location": "path"
      },
      {
        "name": "workspaceId",
        "required": true,
        "location": "query"
      },
      {
        "name": "projectId",
        "required": true,
        "location": "query"
      }
    ]
  },
  "listMonitoringInsights": {
    "path": "/v1/admin/monitoring/insights",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": false,
        "location": "query"
      },
      {
        "name": "projectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "sourceProjectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "groupId",
        "required": false,
        "location": "query"
      },
      {
        "name": "target",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentId",
        "required": false,
        "location": "query"
      },
      {
        "name": "type",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "skillVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "harnessVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "from",
        "required": false,
        "location": "query"
      },
      {
        "name": "before",
        "required": false,
        "location": "query"
      }
    ]
  },
  "exportMonitoring": {
    "path": "/v1/admin/monitoring/exports",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": false,
        "location": "query"
      },
      {
        "name": "projectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "sourceProjectId",
        "required": false,
        "location": "query"
      },
      {
        "name": "groupId",
        "required": false,
        "location": "query"
      },
      {
        "name": "target",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentId",
        "required": false,
        "location": "query"
      },
      {
        "name": "type",
        "required": false,
        "location": "query"
      },
      {
        "name": "agentVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "skillVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "harnessVersion",
        "required": false,
        "location": "query"
      },
      {
        "name": "from",
        "required": false,
        "location": "query"
      },
      {
        "name": "before",
        "required": false,
        "location": "query"
      },
      {
        "name": "previousFrom",
        "required": false,
        "location": "query"
      },
      {
        "name": "previousBefore",
        "required": false,
        "location": "query"
      },
      {
        "name": "groupBy",
        "required": false,
        "location": "query"
      },
      {
        "name": "sort",
        "required": false,
        "location": "query"
      },
      {
        "name": "granularity",
        "required": false,
        "location": "query"
      },
      {
        "name": "taskId",
        "required": false,
        "location": "query"
      },
      {
        "name": "attemptId",
        "required": false,
        "location": "query"
      },
      {
        "name": "outcome",
        "required": false,
        "location": "query"
      },
      {
        "name": "reason",
        "required": false,
        "location": "query"
      },
      {
        "name": "unit",
        "required": false,
        "location": "query"
      },
      {
        "name": "timeBasis",
        "required": false,
        "location": "query"
      }
    ]
  }
} as const;
