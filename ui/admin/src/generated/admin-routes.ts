// Generated from contracts/openapi-v1.json by npm run generate:api.
export const routes = {
  "listSubprojectTransfer": {
    "path": "/v1/admin/workspaces/{workspaceId}/transfers",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ]
  },
  "previewSubprojectTransfer": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/transfers",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantProjectId"
        },
        "location": "path"
      }
    ]
  },
  "requestSubprojectTransfer": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/transfers",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantProjectId"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/SubprojectTransferRequest"
    }
  },
  "acceptSubprojectTransfer": {
    "path": "/v1/admin/workspaces/{workspaceId}/transfers/{transferId}/accept",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "transferId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/SubprojectTransferDecision"
    }
  },
  "rejectSubprojectTransfer": {
    "path": "/v1/admin/workspaces/{workspaceId}/transfers/{transferId}/reject",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "transferId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/SubprojectTransferDecision"
    }
  },
  "cancelSubprojectTransfer": {
    "path": "/v1/admin/workspaces/{workspaceId}/transfers/{transferId}/cancel",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "transferId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/SubprojectTransferDecision"
    }
  },
  "adminRenameSubproject": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject",
    "method": "PATCH",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantProjectId"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/SubprojectRenameRequest"
    }
  },
  "adminArchiveSubproject": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject/archive",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantProjectId"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/SubprojectArchiveRequest"
    }
  },
  "listSubprojectAccess": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject-access",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantProjectId"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantProjectId"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/SubprojectGrantCreate"
    }
  },
  "updateSubprojectAccess": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject-access/{grantId}",
    "method": "PATCH",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantProjectId"
        },
        "location": "path"
      },
      {
        "name": "grantId",
        "required": true,
        "schema": {
          "type": "string",
          "format": "uuid"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/SubprojectGrantUpdate"
    }
  },
  "getSubprojectAccessImpact": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject-access/impact",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantProjectId"
        },
        "location": "path"
      },
      {
        "name": "accessClient",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantClientId"
        },
        "location": "query"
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantProjectId"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantProjectId"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/SubprojectPolicyRequest"
    }
  },
  "updateSubprojectRateLimit": {
    "path": "/v1/admin/workspaces/{workspaceId}/access-clients/{id}/subproject-policy",
    "method": "PATCH",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "id",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/TenantClientId"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/SubprojectRateRequest"
    }
  },
  "listPlatformAgentResources": {
    "path": "/v1/admin/agent-resources",
    "method": "GET",
    "parameters": [
      {
        "name": "kind",
        "required": false,
        "schema": {
          "type": "string",
          "enum": [
            "harness",
            "skill"
          ]
        },
        "location": "query"
      },
      {
        "name": "status",
        "required": false,
        "schema": {
          "type": "string",
          "enum": [
            "active",
            "archived"
          ]
        },
        "location": "query"
      },
      {
        "name": "q",
        "required": false,
        "schema": {
          "type": "string",
          "maxLength": 128,
          "minLength": 1
        },
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "cursor",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/TaskCursor"
        },
        "location": "query"
      }
    ]
  },
  "createPlatformAgentResource": {
    "path": "/v1/admin/agent-resources",
    "method": "POST",
    "parameters": [],
    "body": {
      "$ref": "#/components/schemas/CreateAgentResourceRequest"
    }
  },
  "getPlatformAgentResource": {
    "path": "/v1/admin/agent-resources/{resourceId}",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ]
  },
  "archivePlatformAgentResource": {
    "path": "/v1/admin/agent-resources/{resourceId}/archive",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourceLifecycleRequest"
    }
  },
  "getPlatformAgentResourceDraft": {
    "path": "/v1/admin/agent-resources/{resourceId}/draft",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ]
  },
  "putPlatformAgentResourceDraft": {
    "path": "/v1/admin/agent-resources/{resourceId}/draft",
    "method": "PUT",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/PutAgentResourceDraftRequest"
    }
  },
  "approvePlatformAgentResourceDraft": {
    "path": "/v1/admin/agent-resources/{resourceId}/draft/approve",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/ReviewAgentResourceDraftRequest"
    }
  },
  "putPlatformAgentResourceAttachment": {
    "path": "/v1/admin/agent-resources/{resourceId}/draft/attachments/{sha256}",
    "method": "PUT",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "sha256",
        "required": true,
        "schema": {
          "type": "string",
          "pattern": "^[0-9a-f]{64}$"
        },
        "location": "path"
      },
      {
        "name": "expectedDraftVersion",
        "required": true,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "query"
      }
    ]
  },
  "preflightPlatformAgentResourceDraft": {
    "path": "/v1/admin/agent-resources/{resourceId}/draft/preflight",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourceDraftVersionRequest"
    }
  },
  "rejectPlatformAgentResourceDraft": {
    "path": "/v1/admin/agent-resources/{resourceId}/draft/reject",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/ReviewAgentResourceDraftRequest"
    }
  },
  "getAgentResourcePolicy": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ]
  },
  "getAgentResourcePolicyDraft": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy/draft",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ]
  },
  "putAgentResourcePolicyDraft": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy/draft",
    "method": "PUT",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourcePolicyDraftRequest"
    }
  },
  "approveAgentResourcePolicyDraft": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy/draft/approve",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourcePolicyReviewRequest"
    }
  },
  "preflightAgentResourcePolicyDraft": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy/draft/preflight",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourcePolicyDraftVersionRequest"
    }
  },
  "listAgentResourcePolicyPreflightImpacts": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy/draft/preflight/{preflightId}/impacts",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "preflightId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "cursor",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/TaskCursor"
        },
        "location": "query"
      }
    ]
  },
  "rejectAgentResourcePolicyDraft": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy/draft/reject",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourcePolicyReviewRequest"
    }
  },
  "emergencyDisableAgentResourcePolicy": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy/emergency-disable",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourcePolicyDisableRequest"
    }
  },
  "getAgentResourcePolicyDisableProgress": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy/emergency-disables/{disableId}",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "disableId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "cursor",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/TaskCursor"
        },
        "location": "query"
      }
    ]
  },
  "publishAgentResourcePolicy": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy/publish",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourcePolicyPublishRequest"
    }
  },
  "listAgentResourcePolicyRevisions": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy/revisions",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "beforeRevision",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "query"
      }
    ]
  },
  "getAgentResourcePolicyRevision": {
    "path": "/v1/admin/agent-resources/{resourceId}/policy/revisions/{revision}",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "revision",
        "required": true,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "path"
      }
    ]
  },
  "publishPlatformAgentResource": {
    "path": "/v1/admin/agent-resources/{resourceId}/publish",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/PublishAgentResourceRequest"
    }
  },
  "applyPlatformAgentResourceUpgrade": {
    "path": "/v1/admin/agent-resources/{resourceId}/upgrades/apply",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourceUpgradeApplyRequest"
    }
  },
  "previewPlatformAgentResourceUpgrade": {
    "path": "/v1/admin/agent-resources/{resourceId}/upgrades/preview",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourceUpgradePreviewRequest"
    }
  },
  "getPlatformAgentResourceUsage": {
    "path": "/v1/admin/agent-resources/{resourceId}/usage",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "revision",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "cursor",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/TaskCursor"
        },
        "location": "query"
      }
    ]
  },
  "listPlatformAgentResourceVersions": {
    "path": "/v1/admin/agent-resources/{resourceId}/versions",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "beforeRevision",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "query"
      }
    ]
  },
  "getPlatformAgentResourceVersion": {
    "path": "/v1/admin/agent-resources/{resourceId}/versions/{revision}",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "revision",
        "required": true,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "path"
      }
    ]
  },
  "getPlatformAgentResourceAttachment": {
    "path": "/v1/admin/agent-resources/{resourceId}/versions/{revision}/attachments/{sha256}",
    "method": "GET",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "revision",
        "required": true,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "path"
      },
      {
        "name": "sha256",
        "required": true,
        "schema": {
          "type": "string",
          "pattern": "^[0-9a-f]{64}$"
        },
        "location": "path"
      }
    ]
  },
  "revokePlatformAgentResourceVersion": {
    "path": "/v1/admin/agent-resources/{resourceId}/versions/{revision}/revoke",
    "method": "POST",
    "parameters": [
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "revision",
        "required": true,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourceLifecycleRequest"
    }
  },
  "listAuditEvents": {
    "path": "/v1/admin/audit",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "projectId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "afterId",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 0,
          "default": 0
        },
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int32",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      }
    ]
  },
  "listEnterpriseAuditEvents": {
    "path": "/v1/admin/audit/events",
    "method": "GET",
    "parameters": [
      {
        "name": "projectId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "workspaceId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "action",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "outcome",
        "required": false,
        "schema": {
          "type": "string",
          "enum": [
            "ok",
            "blocked",
            "denied",
            "failed",
            "unknown"
          ]
        },
        "location": "query"
      },
      {
        "name": "reasonCode",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "taskId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "attemptId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "from",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Timestamp"
        },
        "location": "query"
      },
      {
        "name": "before",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Timestamp"
        },
        "location": "query"
      },
      {
        "name": "q",
        "required": false,
        "schema": {
          "type": "string",
          "maxLength": 256
        },
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int32",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "cursor",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/TaskCursor"
        },
        "location": "query"
      }
    ]
  },
  "createAuditCheckpoint": {
    "path": "/v1/admin/audit/exports",
    "method": "POST",
    "parameters": [],
    "body": {
      "$ref": "#/components/schemas/CreateAuditCheckpoint"
    }
  },
  "getAuditDelivery": {
    "path": "/v1/admin/audit/exports/{checkpointId}",
    "method": "GET",
    "parameters": [
      {
        "name": "checkpointId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "cursor",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/TaskCursor"
        },
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int32",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      }
    ]
  },
  "acknowledgeAuditDelivery": {
    "path": "/v1/admin/audit/exports/{checkpointId}/ack",
    "method": "POST",
    "parameters": [
      {
        "name": "checkpointId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AcknowledgeAuditDelivery"
    }
  },
  "listCosts": {
    "path": "/v1/admin/costs",
    "method": "GET",
    "parameters": [
      {
        "name": "targetType",
        "required": false,
        "schema": {
          "enum": [
            "agent",
            "group"
          ]
        },
        "location": "query"
      },
      {
        "name": "targetId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "effectiveAgentId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "executionKind",
        "required": false,
        "schema": {
          "enum": [
            "production",
            "rehearsal",
            "evaluation"
          ]
        },
        "location": "query"
      },
      {
        "name": "attemptId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "requestId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "routeKey",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "routeAttempt",
        "required": false,
        "schema": {
          "type": "integer",
          "minimum": 1,
          "maximum": 2147483647
        },
        "location": "query"
      },
      {
        "name": "priceVersion",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/PositiveInteger"
        },
        "location": "query"
      },
      {
        "name": "projectId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "workspaceId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "agentId",
        "required": false,
        "schema": {
          "anyOf": [
            {
              "$ref": "#/components/schemas/Identifier"
            },
            {
              "const": ""
            }
          ]
        },
        "location": "query"
      },
      {
        "name": "taskId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "currency",
        "required": false,
        "schema": {
          "anyOf": [
            {
              "$ref": "#/components/schemas/CostCurrency"
            },
            {
              "const": "unknown"
            }
          ]
        },
        "location": "query"
      },
      {
        "name": "source",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/CostSource"
        },
        "location": "query"
      },
      {
        "name": "atBasis",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/CostAtBasis"
        },
        "location": "query"
      },
      {
        "name": "from",
        "required": false,
        "schema": {
          "type": "string",
          "format": "date-time"
        },
        "location": "query"
      },
      {
        "name": "before",
        "required": false,
        "schema": {
          "type": "string",
          "format": "date-time"
        },
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "offset",
        "required": false,
        "schema": {
          "type": "integer",
          "minimum": 0,
          "maximum": 1000000000
        },
        "location": "query"
      },
      {
        "name": "keyLineageId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "groupBy",
        "required": false,
        "schema": {
          "type": "string",
          "enum": [
            "key_lineage"
          ]
        },
        "location": "query"
      }
    ]
  },
  "getWorkbenchEffectivePermission": {
    "path": "/v1/admin/effective-permissions",
    "method": "GET",
    "parameters": [
      {
        "name": "action",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "workspaceId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "projectId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/PutConsumerEventSubscription"
    }
  },
  "listConsumerEventDeliveries": {
    "path": "/v1/admin/event-subscriptions/{id}/deliveries",
    "method": "GET",
    "parameters": [
      {
        "name": "id",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ]
  },
  "getGlobalReleaseGovernance": {
    "path": "/v1/admin/release-governance",
    "method": "GET",
    "parameters": []
  },
  "putGlobalReleaseGovernance": {
    "path": "/v1/admin/release-governance",
    "method": "PUT",
    "parameters": [],
    "body": {
      "$ref": "#/components/schemas/PutReleaseGovernanceRequest"
    }
  },
  "getReleaseInbox": {
    "path": "/v1/admin/release-inbox",
    "method": "GET",
    "parameters": [
      {
        "name": "projectId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "workspaceId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "view",
        "required": false,
        "schema": {
          "type": "string",
          "const": "counts"
        },
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "cursor",
        "required": false,
        "schema": {
          "type": "string",
          "minLength": 1,
          "maxLength": 256
        },
        "location": "query"
      }
    ]
  },
  "listWorkbenchRoleAssignments": {
    "path": "/v1/admin/role-assignments",
    "method": "GET",
    "parameters": []
  },
  "putWorkbenchRoleAssignment": {
    "path": "/v1/admin/role-assignments/{assignmentId}",
    "method": "PUT",
    "parameters": [
      {
        "name": "assignmentId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/PutRoleAssignment"
    }
  },
  "revokeWorkbenchRoleAssignment": {
    "path": "/v1/admin/role-assignments/{assignmentId}/revoke",
    "method": "POST",
    "parameters": [
      {
        "name": "assignmentId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/RoleAssignmentRevocationReason"
    }
  },
  "loginAdminSession": {
    "path": "/v1/admin/session",
    "method": "POST",
    "parameters": [],
    "body": {
      "$ref": "#/components/schemas/LoginRequest"
    }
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
    "parameters": [],
    "body": {
      "type": "object",
      "additionalProperties": false,
      "required": [
        "username",
        "password"
      ],
      "properties": {
        "username": {
          "type": "string",
          "minLength": 1,
          "maxLength": 255
        },
        "password": {
          "type": "string",
          "format": "password",
          "writeOnly": true,
          "minLength": 1,
          "maxLength": 4096
        }
      }
    }
  },
  "listWorkspaces": {
    "path": "/v1/admin/workspaces",
    "method": "GET",
    "parameters": [
      {
        "name": "view",
        "required": false,
        "schema": {
          "type": "string",
          "enum": [
            "menu"
          ]
        },
        "location": "query"
      }
    ]
  },
  "createWorkspace": {
    "path": "/v1/admin/workspaces",
    "method": "POST",
    "parameters": [],
    "body": {
      "$ref": "#/components/schemas/CreateWorkspaceRequest"
    }
  },
  "getWorkspace": {
    "path": "/v1/admin/workspaces/{workspaceId}",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ]
  },
  "updateWorkspace": {
    "path": "/v1/admin/workspaces/{workspaceId}",
    "method": "PATCH",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/UpdateWorkspaceRequest"
    }
  },
  "listProjects": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "query"
      },
      {
        "name": "view",
        "required": false,
        "schema": {
          "type": "string",
          "enum": [
            "menu"
          ]
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/CreateProjectRequest"
    }
  },
  "getProject": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/UpdateProjectRequest"
    }
  },
  "listProjectAgentResources": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "kind",
        "required": false,
        "schema": {
          "type": "string",
          "enum": [
            "harness",
            "skill"
          ]
        },
        "location": "query"
      },
      {
        "name": "status",
        "required": false,
        "schema": {
          "type": "string",
          "enum": [
            "active",
            "archived"
          ]
        },
        "location": "query"
      },
      {
        "name": "q",
        "required": false,
        "schema": {
          "type": "string",
          "maxLength": 128,
          "minLength": 1
        },
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "cursor",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/TaskCursor"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/CreateAgentResourceRequest"
    }
  },
  "getProjectAgentResource": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourceLifecycleRequest"
    }
  },
  "getProjectAgentResourceDraft": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/PutAgentResourceDraftRequest"
    }
  },
  "approveProjectAgentResourceDraft": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft/approve",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/ReviewAgentResourceDraftRequest"
    }
  },
  "putProjectAgentResourceAttachment": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft/attachments/{sha256}",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "sha256",
        "required": true,
        "schema": {
          "type": "string",
          "pattern": "^[0-9a-f]{64}$"
        },
        "location": "path"
      },
      {
        "name": "expectedDraftVersion",
        "required": true,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "query"
      }
    ]
  },
  "preflightProjectAgentResourceDraft": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft/preflight",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourceDraftVersionRequest"
    }
  },
  "rejectProjectAgentResourceDraft": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft/reject",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/ReviewAgentResourceDraftRequest"
    }
  },
  "publishProjectAgentResource": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/publish",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/PublishAgentResourceRequest"
    }
  },
  "applyProjectAgentResourceUpgrade": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/upgrades/apply",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourceUpgradeApplyRequest"
    }
  },
  "previewProjectAgentResourceUpgrade": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/upgrades/preview",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourceUpgradePreviewRequest"
    }
  },
  "getProjectAgentResourceUsage": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/usage",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "revision",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "query"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "cursor",
        "required": false,
        "schema": {
          "$ref": "#/components/schemas/TaskCursor"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "limit",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1,
          "maximum": 200,
          "default": 50
        },
        "location": "query"
      },
      {
        "name": "beforeRevision",
        "required": false,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "revision",
        "required": true,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "path"
      }
    ]
  },
  "getProjectAgentResourceAttachment": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/versions/{revision}/attachments/{sha256}",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "revision",
        "required": true,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "path"
      },
      {
        "name": "sha256",
        "required": true,
        "schema": {
          "type": "string",
          "pattern": "^[0-9a-f]{64}$"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "resourceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "revision",
        "required": true,
        "schema": {
          "type": "integer",
          "format": "int64",
          "minimum": 1
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentResourceLifecycleRequest"
    }
  },
  "getTaskBudget": {
    "path": "/v1/admin/workspaces/{workspaceId}/task-budgets",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "scope",
        "required": true,
        "schema": {
          "type": "string",
          "enum": [
            "workspace",
            "key",
            "parent",
            "child"
          ]
        },
        "location": "query"
      },
      {
        "name": "subjectId",
        "required": true,
        "schema": {
          "type": "string",
          "minLength": 1,
          "maxLength": 128,
          "pattern": "^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$"
        },
        "location": "query"
      },
      {
        "name": "period",
        "required": true,
        "schema": {
          "type": "string",
          "enum": [
            "day",
            "month"
          ]
        },
        "location": "query"
      },
      {
        "name": "currency",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CostCurrency"
        },
        "location": "query"
      },
      {
        "name": "at",
        "required": false,
        "schema": {
          "type": "string",
          "format": "date-time"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/TaskBudgetChange"
    }
  },
  "putCostBudget": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/cost-budgets/{currency}",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "currency",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CostCurrency"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/ProjectCostBudgetWrite"
    }
  },
  "listAccessClients": {
    "path": "/v1/admin/workspaces/{workspaceId}/access-clients",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "accessClient",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/AccessClientId"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/PutAccessClient"
    }
  },
  "listWorkspaceKeys": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/IssueWorkspaceKeyRequest"
    }
  },
  "updateGovernedWorkspaceKey": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}",
    "method": "PATCH",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/GovernanceUpdateKeyRequest"
    }
  },
  "getWorkspaceKey": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/GovernanceClaimKeyRequest"
    }
  },
  "putConsumerKeyCostAlert": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/api-keys/{lineage}/cost-alerts/{currency}",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "currency",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CostCurrency"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/GovernanceCostAlert"
    }
  },
  "deleteConsumerKeyCostAlert": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/api-keys/{lineage}/cost-alerts/{currency}",
    "method": "DELETE",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "currency",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CostCurrency"
        },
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
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/KeyReasonRequest"
    }
  },
  "rotateWorkspaceKey": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/rotate",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/GovernanceRotateKeyRequest"
    }
  },
  "suspendWorkspaceKey": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/suspend",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/KeyReasonRequest"
    }
  },
  "getProjectReleaseGovernance": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/release-governance",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      }
    ]
  },
  "putProjectReleaseGovernance": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/release-governance",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/PutReleaseGovernanceRequest"
    }
  },
  "putConsumerProjectStatus": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/status",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/CanonicalProjectId"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/ProjectStatusRequest"
    }
  },
  "putWorkspaceStatus": {
    "path": "/v1/admin/workspaces/{workspaceId}/status",
    "method": "PUT",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/WorkspaceStatusRequest"
    }
  },
  "revokeWorkspaceKey": {
    "path": "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/revoke",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      },
      {
        "name": "lineage",
        "required": true,
        "schema": {
          "$ref": "#/components/schemas/Identifier"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/RevokeKeyRequest"
    }
  },
  "loginOAuth": {
    "path": "/v1/admin/session/oauth",
    "method": "POST",
    "parameters": [],
    "body": {
      "type": "object",
      "properties": {
        "code": {
          "type": "string"
        },
        "redirectUri": {
          "type": "string",
          "format": "uri"
        },
        "state": {
          "type": "string"
        }
      },
      "required": [
        "code",
        "redirectUri",
        "state"
      ]
    }
  },
  "revokeAllClientKeys": {
    "path": "/v1/admin/workspaces/{workspaceId}/access-clients/{accessClient}/revoke-all",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "accessClient",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ],
    "body": {
      "type": "object",
      "properties": {
        "reason": {
          "type": "string"
        }
      },
      "required": [
        "reason"
      ]
    }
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
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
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
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/AgentGroupDraft"
    }
  },
  "getAgentGroup": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/groups/{groupId}",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "groupId",
        "required": true,
        "schema": {
          "type": "string"
        },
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
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "groupId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ],
    "body": {
      "type": "object",
      "properties": {
        "expectedRevision": {
          "type": "integer"
        },
        "draft": {
          "$ref": "#/components/schemas/AgentGroupDraft"
        }
      },
      "required": [
        "expectedRevision",
        "draft"
      ]
    }
  },
  "requestReleaseReview": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/reviews",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/ReviewRequest"
    }
  },
  "listReleaseReviews": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/reviews",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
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
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "reviewId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ],
    "body": {
      "type": "object",
      "properties": {
        "reason": {
          "type": "string"
        }
      },
      "required": [
        "reason"
      ]
    }
  },
  "rejectReleaseReview": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/reviews/{reviewId}/reject",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "reviewId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ],
    "body": {
      "type": "object",
      "properties": {
        "reason": {
          "type": "string"
        }
      },
      "required": [
        "reason"
      ]
    }
  },
  "listUpstreamAgents": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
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
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/CreateUpstreamAgentRequest"
    }
  },
  "probeUpstreamAgentCard": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/probe",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/ProbeUpstreamAgentRequest"
    }
  },
  "getUpstreamAgent": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}",
    "method": "GET",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "schema": {
          "type": "string"
        },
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
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/UpdateUpstreamAgentRequest"
    }
  },
  "deleteUpstreamAgent": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}",
    "method": "DELETE",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "schema": {
          "type": "string"
        },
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
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "schema": {
          "type": "string"
        },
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
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/CredentialLifetime"
    }
  },
  "rotateUpstreamAgentCredential": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}/credentials/{credentialId}/rotate",
    "method": "POST",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "credentialId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ],
    "body": {
      "$ref": "#/components/schemas/CredentialLifetime"
    }
  },
  "revokeUpstreamAgentCredential": {
    "path": "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}/credentials/{credentialId}",
    "method": "DELETE",
    "parameters": [
      {
        "name": "workspaceId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "projectId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "agentId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      },
      {
        "name": "credentialId",
        "required": true,
        "schema": {
          "type": "string"
        },
        "location": "path"
      }
    ]
  }
};
export const schemas = {
  "Identifier": {
    "type": "string",
    "pattern": "^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$",
    "description": "1 至 128 個 ASCII 字元，由英數起首，可含英數、點、底線、冒號與連字號。"
  },
  "TenantProjectId": {
    "type": "string",
    "pattern": "^prj_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"
  },
  "SubprojectTransferRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "targetWorkspaceId",
      "reason",
      "epoch",
      "revision",
      "acceptImmediately"
    ],
    "properties": {
      "targetWorkspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "reason": {
        "type": "string",
        "minLength": 1,
        "maxLength": 500,
        "pattern": "\\S"
      },
      "epoch": {
        "$ref": "#/components/schemas/TenantRevision"
      },
      "revision": {
        "$ref": "#/components/schemas/TenantRevision"
      },
      "acceptImmediately": {
        "type": "boolean"
      }
    }
  },
  "TenantRevision": {
    "type": "integer",
    "minimum": 1,
    "maximum": 9007199254740991
  },
  "SubprojectTransferDecision": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "epoch",
      "revision",
      "reason"
    ],
    "properties": {
      "epoch": {
        "$ref": "#/components/schemas/TenantRevision"
      },
      "revision": {
        "$ref": "#/components/schemas/TenantRevision"
      },
      "reason": {
        "type": "string",
        "minLength": 1,
        "maxLength": 500,
        "pattern": "\\S"
      }
    }
  },
  "SubprojectRenameRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "name",
      "revision"
    ],
    "properties": {
      "name": {
        "$ref": "#/components/schemas/Label"
      },
      "revision": {
        "$ref": "#/components/schemas/TenantRevision"
      }
    }
  },
  "Label": {
    "type": "string",
    "minLength": 1,
    "maxLength": 256,
    "pattern": "^[^\\u0000]*[^\\u0000\\u0009-\\u000D\\u0020\\u0085\\u00A0\\u1680\\u2000-\\u200A\\u2028\\u2029\\u202F\\u205F\\u3000][^\\u0000]*$",
    "description": "最多 256 個 UTF-8 位元組，至少包含一個非空白字元，且不可含 NUL。"
  },
  "SubprojectArchiveRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "reason",
      "revision"
    ],
    "properties": {
      "reason": {
        "type": "string",
        "pattern": "\\S"
      },
      "revision": {
        "$ref": "#/components/schemas/TenantRevision"
      }
    }
  },
  "SubprojectGrantCreate": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "sourceWorkspaceId",
      "accessClient",
      "revision",
      "independent",
      "denied",
      "rename",
      "archive",
      "reason"
    ],
    "properties": {
      "sourceWorkspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "accessClient": {
        "$ref": "#/components/schemas/TenantClientId"
      },
      "revision": {
        "$ref": "#/components/schemas/TenantRevision"
      },
      "independent": {
        "type": "boolean"
      },
      "denied": {
        "type": "boolean"
      },
      "rename": {
        "type": "boolean"
      },
      "archive": {
        "type": "boolean"
      },
      "reason": {
        "type": "string",
        "pattern": "\\S"
      }
    }
  },
  "TenantClientId": {
    "type": "string",
    "pattern": "^ac_[A-Za-z0-9_-]{1,125}$"
  },
  "SubprojectGrantUpdate": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "revision",
      "independent",
      "denied",
      "rename",
      "archive",
      "reason"
    ],
    "properties": {
      "revision": {
        "$ref": "#/components/schemas/TenantRevision"
      },
      "independent": {
        "type": "boolean"
      },
      "denied": {
        "type": "boolean"
      },
      "rename": {
        "type": "boolean"
      },
      "archive": {
        "type": "boolean"
      },
      "reason": {
        "type": "string",
        "pattern": "\\S"
      }
    }
  },
  "SubprojectPolicyRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "revision"
    ],
    "properties": {
      "revision": {
        "$ref": "#/components/schemas/TenantRevision"
      },
      "limit": {
        "type": "integer",
        "minimum": 1,
        "default": 100
      },
      "accessClient": {
        "$ref": "#/components/schemas/TenantClientId"
      },
      "createSubproject": {
        "type": "boolean"
      }
    },
    "minProperties": 2,
    "dependentRequired": {
      "accessClient": [
        "createSubproject"
      ],
      "createSubproject": [
        "accessClient"
      ]
    }
  },
  "SubprojectRateRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "revision",
      "rateLimit"
    ],
    "properties": {
      "revision": {
        "$ref": "#/components/schemas/TenantRevision"
      },
      "rateLimit": {
        "type": "integer",
        "minimum": 1,
        "default": 10,
        "description": "同一來源 Access Client 跨母案、跨 Key 最近 60 秒的新增上限。"
      }
    }
  },
  "TaskCursor": {
    "type": "string",
    "minLength": 1,
    "maxLength": 256,
    "pattern": "^[A-Za-z0-9_-]+$",
    "description": "由服務端產生的分頁游標，請原樣傳回。"
  },
  "CreateAgentResourceRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "kind",
      "settings",
      "changeReasonCode",
      "idempotencyKey"
    ],
    "properties": {
      "kind": {
        "type": "string",
        "enum": [
          "harness",
          "skill"
        ]
      },
      "settings": {
        "$ref": "#/components/schemas/AgentResourceSettings"
      },
      "changeReasonCode": {
        "$ref": "#/components/schemas/Identifier"
      },
      "idempotencyKey": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "if": {
      "properties": {
        "kind": {
          "const": "harness"
        }
      }
    },
    "then": {
      "properties": {
        "settings": {
          "not": {
            "required": [
              "package"
            ]
          }
        }
      }
    }
  },
  "AgentResourceSettings": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "slug",
      "name",
      "description",
      "contentFormat",
      "textBody",
      "requiredTools"
    ],
    "properties": {
      "slug": {
        "type": "string",
        "maxLength": 128,
        "pattern": "^[a-z0-9][a-z0-9-]{0,127}$"
      },
      "name": {
        "$ref": "#/components/schemas/Label"
      },
      "description": {
        "type": "string",
        "maxLength": 2048,
        "pattern": "^[^\\u0000]*$",
        "description": "最多 2,048 個 UTF-8 位元組。"
      },
      "contentFormat": {
        "type": "string",
        "const": "text/plain"
      },
      "textBody": {
        "type": "string",
        "maxLength": 32768,
        "minLength": 1,
        "pattern": "^[^\\u0000]*$",
        "description": "原始 UTF-8，1–32,768 位元組。"
      },
      "requiredTools": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/Identifier"
        },
        "maxItems": 64,
        "uniqueItems": true
      },
      "package": {
        "$ref": "#/components/schemas/AgentResourcePackage",
        "description": "B4 套件型 Skill。"
      }
    }
  },
  "AgentResourcePackage": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "hostType",
      "entrypoint",
      "version",
      "sha256",
      "attachments"
    ],
    "properties": {
      "hostType": {
        "$ref": "#/components/schemas/Identifier"
      },
      "entrypoint": {
        "type": "string",
        "maxLength": 255,
        "minLength": 1,
        "pattern": "^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}(?:/[A-Za-z0-9_][A-Za-z0-9._-]{0,127})*$"
      },
      "version": {
        "$ref": "#/components/schemas/Identifier"
      },
      "sha256": {
        "type": "string",
        "pattern": "^[0-9a-f]{64}$"
      },
      "attachments": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/AgentResourceAttachment"
        },
        "minItems": 1,
        "maxItems": 16
      }
    }
  },
  "AgentResourceAttachment": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "path",
      "sizeBytes",
      "sha256"
    ],
    "properties": {
      "path": {
        "type": "string",
        "maxLength": 255,
        "minLength": 1,
        "pattern": "^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}(?:/[A-Za-z0-9_][A-Za-z0-9._-]{0,127})*$"
      },
      "sizeBytes": {
        "type": "integer",
        "format": "int64",
        "minimum": 1,
        "maximum": 8388608
      },
      "sha256": {
        "type": "string",
        "pattern": "^[0-9a-f]{64}$"
      }
    }
  },
  "AgentResourceLifecycleRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "changeReasonCode",
      "idempotencyKey"
    ],
    "properties": {
      "changeReasonCode": {
        "$ref": "#/components/schemas/Identifier"
      },
      "idempotencyKey": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "PutAgentResourceDraftRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "baseRevision",
      "expectedDraftVersion",
      "settings",
      "changeReasonCode"
    ],
    "properties": {
      "baseRevision": {
        "type": "integer",
        "format": "int64",
        "minimum": 0
      },
      "expectedDraftVersion": {
        "type": "integer",
        "format": "int64",
        "minimum": 0
      },
      "settings": {
        "$ref": "#/components/schemas/AgentResourceSettings"
      },
      "changeReasonCode": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "ReviewAgentResourceDraftRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "expectedDraftVersion",
      "preflightId"
    ],
    "properties": {
      "expectedDraftVersion": {
        "type": "integer",
        "format": "int64",
        "minimum": 1
      },
      "preflightId": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "AgentResourceDraftVersionRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "expectedDraftVersion"
    ],
    "properties": {
      "expectedDraftVersion": {
        "type": "integer",
        "format": "int64",
        "minimum": 1
      }
    }
  },
  "AgentResourcePolicyDraftRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "baseRevision",
      "expectedDraftVersion",
      "settings",
      "reason"
    ],
    "properties": {
      "baseRevision": {
        "$ref": "#/components/schemas/NonNegativeInteger"
      },
      "expectedDraftVersion": {
        "$ref": "#/components/schemas/NonNegativeInteger"
      },
      "settings": {
        "$ref": "#/components/schemas/AgentResourcePolicySettings"
      },
      "reason": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "NonNegativeInteger": {
    "type": "integer",
    "format": "int64",
    "minimum": 0
  },
  "AgentResourcePolicySettings": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "baseline",
      "projectOverrides",
      "clearEmergencyDisableIds"
    ],
    "properties": {
      "baseline": {
        "$ref": "#/components/schemas/AgentResourcePolicyRule"
      },
      "projectOverrides": {
        "type": "array",
        "items": {
          "type": "object",
          "additionalProperties": false,
          "required": [
            "workspaceId",
            "projectId",
            "rule"
          ],
          "properties": {
            "workspaceId": {
              "$ref": "#/components/schemas/Identifier"
            },
            "projectId": {
              "$ref": "#/components/schemas/Identifier"
            },
            "rule": {
              "$ref": "#/components/schemas/AgentResourcePolicyRule"
            }
          }
        },
        "maxItems": 256,
        "uniqueItems": true,
        "description": "每組 Workspace／Project 只可出現一次。"
      },
      "clearEmergencyDisableIds": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/Identifier"
        },
        "maxItems": 64,
        "uniqueItems": true
      },
      "platformCases": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/PlatformAcceptanceCase"
        },
        "minItems": 1,
        "maxItems": 10,
        "description": "僅用於具有 required 規則的平台 Harness 政策。caseId 不可重複。"
      }
    }
  },
  "AgentResourcePolicyRule": {
    "oneOf": [
      {
        "type": "object",
        "additionalProperties": false,
        "required": [
          "state"
        ],
        "properties": {
          "state": {
            "type": "string",
            "const": "blocked"
          }
        }
      },
      {
        "type": "object",
        "additionalProperties": false,
        "required": [
          "state",
          "resourceRevision",
          "agentIds",
          "capabilities"
        ],
        "properties": {
          "state": {
            "$ref": "#/components/schemas/AgentResourcePolicyOpenState"
          },
          "resourceRevision": {
            "$ref": "#/components/schemas/PositiveInteger"
          },
          "agentIds": {
            "type": "array",
            "items": {
              "$ref": "#/components/schemas/Identifier"
            },
            "maxItems": 64,
            "uniqueItems": true
          },
          "capabilities": {
            "type": "array",
            "items": {
              "$ref": "#/components/schemas/Identifier"
            },
            "maxItems": 64,
            "uniqueItems": true
          },
          "order": {
            "type": "integer",
            "format": "int64",
            "minimum": 0,
            "default": 0
          },
          "toolAllowlist": {
            "type": "array",
            "items": {
              "$ref": "#/components/schemas/Identifier"
            },
            "maxItems": 64,
            "uniqueItems": true,
            "description": "省略表示無此限制，空陣列表示禁止全部工具。"
          },
          "requiredHostCapabilities": {
            "type": "array",
            "items": {
              "$ref": "#/components/schemas/AgentResourcePolicyHostCapability"
            },
            "maxItems": 4,
            "uniqueItems": true
          },
          "requiredSteps": {
            "type": "array",
            "items": {
              "$ref": "#/components/schemas/AgentResourcePolicyStep"
            },
            "maxItems": 16,
            "uniqueItems": true
          }
        }
      }
    ],
    "description": "Agent 與能力選擇器兩者皆須符合，各自的空陣列表示全部。步驟 ID 須在規則內唯一。"
  },
  "AgentResourcePolicyOpenState": {
    "allOf": [
      {
        "$ref": "#/components/schemas/AgentResourcePolicyState"
      },
      {
        "not": {
          "const": "blocked"
        }
      }
    ]
  },
  "AgentResourcePolicyState": {
    "type": "string",
    "enum": [
      "blocked",
      "optional",
      "default_on",
      "required"
    ]
  },
  "PositiveInteger": {
    "type": "integer",
    "format": "int64",
    "minimum": 1
  },
  "AgentResourcePolicyHostCapability": {
    "type": "string",
    "enum": [
      "layered_load",
      "gateway_tools_only",
      "egress_isolation",
      "gateway_verified_finish"
    ]
  },
  "AgentResourcePolicyStep": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "stepId",
      "stepType",
      "contractRevision",
      "profileId",
      "profileRevision"
    ],
    "properties": {
      "stepId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "stepType": {
        "type": "string",
        "const": "redact_literals"
      },
      "contractRevision": {
        "type": "integer",
        "const": 1
      },
      "profileId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "profileRevision": {
        "$ref": "#/components/schemas/PositiveInteger"
      }
    }
  },
  "PlatformAcceptanceCase": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "caseId",
      "title",
      "input",
      "assertions"
    ],
    "properties": {
      "caseId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "title": {
        "type": "string",
        "minLength": 1,
        "maxLength": 256
      },
      "input": {
        "type": "object",
        "description": "合成輸入，JSON 上限 16 KiB。"
      },
      "assertions": {
        "type": "array",
        "minItems": 1,
        "maxItems": 16,
        "items": {
          "type": "object",
          "additionalProperties": false,
          "required": [
            "kind",
            "expected"
          ],
          "properties": {
            "kind": {
              "enum": [
                "output_contains",
                "output_equals"
              ]
            },
            "expected": {
              "type": "string",
              "minLength": 1,
              "maxLength": 2048
            }
          }
        }
      }
    }
  },
  "AgentResourcePolicyReviewRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "expectedDraftVersion",
      "preflightId",
      "preflightDigest",
      "reason"
    ],
    "properties": {
      "expectedDraftVersion": {
        "$ref": "#/components/schemas/PositiveInteger"
      },
      "preflightId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "preflightDigest": {
        "$ref": "#/components/schemas/AgentResourcePolicySHA256"
      },
      "reason": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "AgentResourcePolicySHA256": {
    "type": "string",
    "pattern": "^[0-9a-f]{64}$"
  },
  "AgentResourcePolicyDraftVersionRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "expectedDraftVersion"
    ],
    "properties": {
      "expectedDraftVersion": {
        "$ref": "#/components/schemas/PositiveInteger"
      }
    }
  },
  "AgentResourcePolicyDisableRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "scope",
      "confirm",
      "reason",
      "idempotencyKey"
    ],
    "properties": {
      "scope": {
        "$ref": "#/components/schemas/AgentResourcePolicyDisableScope"
      },
      "confirm": {
        "type": "boolean",
        "const": true
      },
      "reason": {
        "$ref": "#/components/schemas/Identifier"
      },
      "idempotencyKey": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "AgentResourcePolicyDisableScope": {
    "oneOf": [
      {
        "type": "object",
        "additionalProperties": false,
        "required": [
          "kind"
        ],
        "properties": {
          "kind": {
            "type": "string",
            "const": "all"
          }
        }
      },
      {
        "type": "object",
        "additionalProperties": false,
        "required": [
          "kind",
          "projects"
        ],
        "properties": {
          "kind": {
            "type": "string",
            "const": "projects"
          },
          "projects": {
            "type": "array",
            "items": {
              "type": "object",
              "additionalProperties": false,
              "required": [
                "workspaceId",
                "projectId"
              ],
              "properties": {
                "workspaceId": {
                  "$ref": "#/components/schemas/Identifier"
                },
                "projectId": {
                  "$ref": "#/components/schemas/Identifier"
                }
              }
            },
            "maxItems": 256,
            "minItems": 1,
            "uniqueItems": true
          }
        }
      }
    ]
  },
  "AgentResourcePolicyPublishRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "expectedDraftVersion",
      "preflightId",
      "preflightDigest",
      "idempotencyKey"
    ],
    "properties": {
      "expectedDraftVersion": {
        "$ref": "#/components/schemas/PositiveInteger"
      },
      "preflightId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "preflightDigest": {
        "$ref": "#/components/schemas/AgentResourcePolicySHA256"
      },
      "idempotencyKey": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "PublishAgentResourceRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "expectedDraftVersion",
      "idempotencyKey"
    ],
    "properties": {
      "expectedDraftVersion": {
        "type": "integer",
        "format": "int64",
        "minimum": 1
      },
      "idempotencyKey": {
        "$ref": "#/components/schemas/Identifier"
      },
      "preflightId": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "AgentResourceUpgradeApplyRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "previewId",
      "idempotencyKey"
    ],
    "properties": {
      "previewId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "idempotencyKey": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "AgentResourceUpgradePreviewRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "fromRevision",
      "toRevision",
      "targets"
    ],
    "properties": {
      "fromRevision": {
        "type": "integer",
        "format": "int64",
        "minimum": 1
      },
      "toRevision": {
        "type": "integer",
        "format": "int64",
        "minimum": 1
      },
      "targets": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/AgentResourceUpgradeTarget"
        },
        "minItems": 1,
        "maxItems": 50,
        "uniqueItems": true
      }
    }
  },
  "AgentResourceUpgradeTarget": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "target",
      "expectedRevision"
    ],
    "properties": {
      "target": {
        "$ref": "#/components/schemas/ReleaseTarget"
      },
      "expectedRevision": {
        "type": "integer",
        "format": "int64",
        "minimum": 1
      }
    }
  },
  "ReleaseTarget": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "agentId"
    ],
    "properties": {
      "agentId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "dependentRequired": {
      "projectId": [
        "workspaceId"
      ],
      "workspaceId": [
        "projectId"
      ]
    }
  },
  "Timestamp": {
    "type": "string",
    "format": "date-time",
    "pattern": "Z$",
    "description": "UTC RFC 3339 時間，可含小數秒。"
  },
  "CreateAuditCheckpoint": {
    "type": "object",
    "additionalProperties": false,
    "properties": {
      "scope": {
        "$ref": "#/components/schemas/Scope"
      },
      "query": {
        "type": "object",
        "additionalProperties": false,
        "properties": {
          "action": {
            "$ref": "#/components/schemas/Identifier"
          },
          "outcome": {
            "type": "string",
            "enum": [
              "ok",
              "blocked",
              "denied",
              "failed",
              "unknown"
            ]
          },
          "reasonCode": {
            "$ref": "#/components/schemas/Identifier"
          },
          "taskId": {
            "$ref": "#/components/schemas/Identifier"
          },
          "attemptId": {
            "$ref": "#/components/schemas/Identifier"
          },
          "from": {
            "$ref": "#/components/schemas/Timestamp"
          },
          "before": {
            "$ref": "#/components/schemas/Timestamp"
          }
        }
      },
      "snapshot": {
        "type": "boolean",
        "default": false,
        "description": "固定建立時的事件範圍、條件及寫入上限。"
      }
    },
    "required": [
      "scope"
    ]
  },
  "Scope": {
    "type": "object",
    "additionalProperties": false,
    "required": [],
    "properties": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "dependentRequired": {
      "projectId": [
        "workspaceId"
      ]
    },
    "description": "範圍為 (workspaceId, projectId)。空物件代表全域；只有 workspaceId 代表整個 Workspace。"
  },
  "AcknowledgeAuditDelivery": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "cursor"
    ],
    "properties": {
      "cursor": {
        "$ref": "#/components/schemas/TaskCursor"
      }
    }
  },
  "CostCurrency": {
    "type": "string",
    "pattern": "^[A-Z]{3}$"
  },
  "CostSource": {
    "type": "string",
    "enum": [
      "task_fee",
      "managed_model",
      "external",
      "remote"
    ]
  },
  "CostAtBasis": {
    "type": "string",
    "enum": [
      "charged",
      "reserved",
      "attempt_claimed",
      "task_created"
    ]
  },
  "PutConsumerEventSubscription": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "url",
      "eventTypes",
      "enabled"
    ],
    "if": {
      "required": [
        "projectId"
      ],
      "properties": {
        "projectId": {
          "type": "string"
        }
      }
    },
    "then": {
      "required": [
        "workspaceId"
      ],
      "properties": {
        "workspaceId": {
          "$ref": "#/components/schemas/Identifier"
        }
      }
    },
    "properties": {
      "url": {
        "type": "string",
        "format": "uri",
        "description": "HTTPS。隔離測試可依設定使用 HTTP loopback。"
      },
      "eventTypes": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/ConsumerEventType"
        },
        "uniqueItems": true
      },
      "workspaceId": {
        "anyOf": [
          {
            "$ref": "#/components/schemas/Identifier"
          },
          {
            "type": "null"
          }
        ]
      },
      "projectId": {
        "anyOf": [
          {
            "$ref": "#/components/schemas/Identifier"
          },
          {
            "type": "null"
          }
        ]
      },
      "enabled": {
        "type": "boolean"
      }
    }
  },
  "ConsumerEventType": {
    "type": "string",
    "enum": [
      "budget.warning",
      "budget.exhausted",
      "key.cost_warning",
      "key.expiring",
      "key.idle",
      "key.suspended",
      "key.resumed",
      "key.revoked",
      "key.rotation_completed",
      "key.leaked",
      "key.pending_approval",
      "key.request_decided",
      "key.handover_pending",
      "review.due",
      "review.overdue",
      "project.status_changed"
    ]
  },
  "PutReleaseGovernanceRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "enabled"
    ],
    "properties": {
      "enabled": {
        "type": "boolean"
      }
    }
  },
  "PutRoleAssignment": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "role",
      "scope",
      "reason"
    ],
    "properties": {
      "role": {
        "type": "string",
        "enum": [
          "superadmin",
          "ai manager",
          "workspace admin",
          "workspace manager",
          "business manager",
          "audit"
        ]
      },
      "scope": {
        "$ref": "#/components/schemas/Scope"
      },
      "actorId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "subject": {
        "type": "string",
        "minLength": 1,
        "maxLength": 255
      },
      "groupId": {
        "type": "string",
        "minLength": 1,
        "maxLength": 512
      },
      "permissions": {
        "type": "array",
        "items": {
          "enum": [
            "audit.export",
            "key.leak.report"
          ]
        },
        "uniqueItems": true,
        "maxItems": 2
      },
      "reason": {
        "type": "string",
        "minLength": 1,
        "maxLength": 512
      }
    },
    "oneOf": [
      {
        "required": [
          "actorId"
        ]
      },
      {
        "required": [
          "subject"
        ]
      },
      {
        "required": [
          "groupId"
        ]
      }
    ]
  },
  "RoleAssignmentRevocationReason": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "reason"
    ],
    "properties": {
      "reason": {
        "type": "string",
        "minLength": 1,
        "maxLength": 512
      }
    }
  },
  "LoginRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "adminToken"
    ],
    "properties": {
      "adminToken": {
        "type": "string",
        "minLength": 1,
        "writeOnly": true,
        "description": "部署時設定的平台 bootstrap 或具名緊急 token。"
      },
      "reason": {
        "type": "string",
        "maxLength": 512,
        "description": "緊急登入必填，記入稽核。"
      }
    }
  },
  "CreateWorkspaceRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "id",
      "name"
    ],
    "properties": {
      "id": {
        "$ref": "#/components/schemas/Identifier"
      },
      "name": {
        "$ref": "#/components/schemas/Label"
      }
    }
  },
  "UpdateWorkspaceRequest": {
    "type": "object",
    "additionalProperties": false,
    "properties": {
      "name": {
        "description": "省略或為 null 時沿用既有名稱。",
        "anyOf": [
          {
            "$ref": "#/components/schemas/Label"
          },
          {
            "type": "null"
          }
        ]
      }
    }
  },
  "CreateProjectRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "name"
    ],
    "properties": {
      "name": {
        "$ref": "#/components/schemas/Label"
      },
      "background": {
        "description": "省略或為 null 時使用空字串。",
        "anyOf": [
          {
            "$ref": "#/components/schemas/Background"
          },
          {
            "type": "null"
          }
        ]
      },
      "limits": {
        "anyOf": [
          {
            "$ref": "#/components/schemas/ProjectLimitsInput"
          },
          {
            "type": "null"
          }
        ]
      },
      "policy": {
        "anyOf": [
          {
            "$ref": "#/components/schemas/PolicyInput"
          },
          {
            "type": "null"
          }
        ]
      },
      "slug": {
        "$ref": "#/components/schemas/ProjectSlug"
      }
    }
  },
  "Background": {
    "type": "string",
    "maxLength": 32768,
    "pattern": "^[^\\u0000]*$",
    "description": "提供給節點的 Project 背景，最多 32,768 個 UTF-8 位元組，且不可含 NUL。"
  },
  "ProjectLimitsInput": {
    "type": "object",
    "additionalProperties": false,
    "properties": {
      "capabilities": {
        "$ref": "#/components/schemas/NullableIdentifierList"
      },
      "tools": {
        "$ref": "#/components/schemas/NullableIdentifierList"
      },
      "resourcePools": {
        "$ref": "#/components/schemas/NullableIdentifierList"
      },
      "modelIds": {
        "$ref": "#/components/schemas/NullableIdentifierList"
      },
      "maxConcurrency": {
        "type": [
          "integer",
          "null"
        ],
        "format": "int64",
        "minimum": 0,
        "default": 0,
        "description": "零代表暫停派工。"
      },
      "modelRequestBudget": {
        "type": [
          "integer",
          "null"
        ],
        "format": "int64",
        "minimum": 0,
        "default": 0
      },
      "rateLimitRps": {
        "type": [
          "integer",
          "null"
        ],
        "format": "int64",
        "minimum": 0,
        "description": "Key 每秒請求數的設定上限。零代表不限，更新時省略或為 null 會沿用既有值。"
      }
    },
    "description": "省略或為 null 的清單預設為空陣列，省略或為 null 的配額預設為零。"
  },
  "NullableIdentifierList": {
    "type": [
      "array",
      "null"
    ],
    "items": {
      "$ref": "#/components/schemas/Identifier"
    }
  },
  "PolicyInput": {
    "type": "object",
    "additionalProperties": false,
    "properties": {
      "capabilities": {
        "$ref": "#/components/schemas/NullableIdentifierList"
      },
      "tools": {
        "$ref": "#/components/schemas/NullableIdentifierList"
      },
      "resourcePools": {
        "$ref": "#/components/schemas/NullableIdentifierList"
      },
      "modelIds": {
        "$ref": "#/components/schemas/NullableIdentifierList"
      },
      "maxConcurrency": {
        "type": [
          "integer",
          "null"
        ],
        "format": "int64",
        "minimum": 0,
        "default": 0,
        "description": "零代表暫停派工。"
      },
      "modelRequestBudget": {
        "type": [
          "integer",
          "null"
        ],
        "format": "int64",
        "minimum": 0,
        "default": 0
      }
    },
    "description": "省略或為 null 的清單預設為空陣列，省略或為 null 的配額預設為零。"
  },
  "ProjectSlug": {
    "type": [
      "string",
      "null"
    ],
    "pattern": "^[a-z0-9]+(-[a-z0-9]+)*$",
    "minLength": 3,
    "maxLength": 63,
    "description": "Workspace 內唯一，PATCH 省略時保留，傳 null 清除。"
  },
  "CanonicalProjectId": {
    "type": "string",
    "pattern": "^prj_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$",
    "description": "由 Gateway 產生且不可變更。"
  },
  "UpdateProjectRequest": {
    "type": "object",
    "additionalProperties": false,
    "properties": {
      "name": {
        "description": "省略或為 null 時沿用既有名稱。",
        "anyOf": [
          {
            "$ref": "#/components/schemas/Label"
          },
          {
            "type": "null"
          }
        ]
      },
      "background": {
        "description": "省略或為 null 時沿用既有背景。可使用空字串清除。",
        "anyOf": [
          {
            "$ref": "#/components/schemas/Background"
          },
          {
            "type": "null"
          }
        ]
      },
      "slug": {
        "$ref": "#/components/schemas/ProjectSlug"
      }
    }
  },
  "TaskBudgetChange": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "scope",
      "subjectId",
      "period",
      "currency",
      "mode",
      "limitMinor",
      "expectedVersion",
      "reason"
    ],
    "properties": {
      "scope": {
        "type": "string",
        "enum": [
          "workspace",
          "key",
          "parent",
          "child"
        ]
      },
      "subjectId": {
        "type": "string",
        "minLength": 1,
        "maxLength": 128,
        "pattern": "^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$"
      },
      "period": {
        "type": "string",
        "enum": [
          "day",
          "month"
        ]
      },
      "currency": {
        "$ref": "#/components/schemas/CostCurrency"
      },
      "mode": {
        "type": "string",
        "enum": [
          "hard",
          "shadow"
        ]
      },
      "limitMinor": {
        "type": "string",
        "description": "十進位字串，範圍為 0 至 9223372036854775807，單位為最小貨幣單位。",
        "pattern": "^[0-9]+$"
      },
      "expectedVersion": {
        "type": "integer",
        "minimum": 0,
        "format": "int64"
      },
      "reason": {
        "type": "string",
        "minLength": 1,
        "maxLength": 256
      }
    }
  },
  "ProjectCostBudgetWrite": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "expectedVersion",
      "period",
      "mode",
      "warningMicros",
      "limitMicros"
    ],
    "properties": {
      "expectedVersion": {
        "type": "integer",
        "minimum": 0
      },
      "period": {
        "type": "string",
        "enum": [
          "day",
          "month"
        ]
      },
      "mode": {
        "type": "string",
        "enum": [
          "shadow",
          "hard"
        ]
      },
      "warningMicros": {
        "$ref": "#/components/schemas/CostUnsigned"
      },
      "limitMicros": {
        "$ref": "#/components/schemas/CostUnsigned"
      }
    }
  },
  "CostUnsigned": {
    "type": "string",
    "description": "精確的非負十進位整數。成本微單位為最小貨幣單位的百萬分之一。",
    "pattern": "^[0-9]+$"
  },
  "AccessClientId": {
    "type": "string",
    "pattern": "^ac_[A-Za-z0-9_-]{1,125}$"
  },
  "PutAccessClient": {
    "type": "object",
    "additionalProperties": false,
    "properties": {
      "name": {
        "type": "string",
        "minLength": 1,
        "maxLength": 128
      },
      "enabled": {
        "type": "boolean"
      },
      "grants": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/WorkspaceGrant"
        }
      },
      "revision": {
        "type": "integer",
        "minimum": 0
      }
    },
    "required": [
      "name",
      "enabled",
      "grants",
      "revision"
    ]
  },
  "WorkspaceGrant": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "projectId",
      "enabled",
      "actions",
      "targets",
      "createSubproject"
    ],
    "properties": {
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      },
      "enabled": {
        "type": "boolean"
      },
      "actions": {
        "type": "array",
        "items": {
          "type": "string",
          "enum": [
            "discover",
            "invoke",
            "read",
            "resume",
            "cancel",
            "requestAgent",
            "registerSkill",
            "registerHarness"
          ]
        }
      },
      "targets": {
        "type": "array",
        "items": {
          "type": "string",
          "minLength": 1
        },
        "description": "限 Project 內別名或單一 *。純申請動作可用空陣列。"
      },
      "createSubproject": {
        "type": "boolean",
        "default": false
      }
    }
  },
  "IssueWorkspaceKeyRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "name",
      "environment",
      "owner",
      "owningTeam",
      "revision",
      "grants"
    ],
    "properties": {
      "name": {
        "$ref": "#/components/schemas/Label"
      },
      "expiresAt": {
        "$ref": "#/components/schemas/NullableTimestamp"
      },
      "environment": {
        "type": "string",
        "enum": [
          "non_prod"
        ]
      },
      "owner": {
        "$ref": "#/components/schemas/Identifier"
      },
      "owningTeam": {
        "$ref": "#/components/schemas/Identifier"
      },
      "description": {
        "anyOf": [
          {
            "$ref": "#/components/schemas/Label"
          },
          {
            "type": "null"
          }
        ]
      },
      "revision": {
        "type": "integer",
        "minimum": 0
      },
      "grants": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/WorkspaceGrant"
        },
        "description": "每個正式 Project ID 限一筆，必須在同一 Workspace。核發時至少啟用一個狀態為 active 的專案。",
        "minItems": 1
      },
      "rateLimitRps": {
        "$ref": "#/components/schemas/NonNegativeInteger",
        "default": 0,
        "description": "0 表示未設定 Key 每秒請求數上限。"
      },
      "maxConcurrency": {
        "$ref": "#/components/schemas/NonNegativeInteger",
        "default": 0,
        "description": "0 表示未設定譜系並行上限。"
      },
      "accessClient": {
        "$ref": "#/components/schemas/AccessClientId"
      }
    }
  },
  "NullableTimestamp": {
    "type": [
      "string",
      "null"
    ],
    "format": "date-time",
    "pattern": "Z$"
  },
  "GovernanceUpdateKeyRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "revision"
    ],
    "properties": {
      "owner": {
        "$ref": "#/components/schemas/Identifier"
      },
      "owningTeam": {
        "$ref": "#/components/schemas/Identifier"
      },
      "description": {
        "anyOf": [
          {
            "$ref": "#/components/schemas/Label"
          },
          {
            "type": "null"
          }
        ]
      },
      "rateLimitRps": {
        "$ref": "#/components/schemas/NonNegativeInteger",
        "default": 0,
        "description": "0 表示未設定 Key 每秒請求數上限。"
      },
      "maxConcurrency": {
        "$ref": "#/components/schemas/NonNegativeInteger",
        "default": 0,
        "description": "0 表示未設定譜系並行上限。"
      },
      "revision": {
        "type": "integer",
        "minimum": 0
      },
      "grants": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/WorkspaceGrant"
        },
        "description": "每個正式 Project ID 限一筆，必須在同一 Workspace。PATCH 省略時不變，提供陣列則整份替換。空陣列撤回全部專案授權，不接受 null。"
      },
      "name": {
        "$ref": "#/components/schemas/Label"
      },
      "environment": {
        "type": "string",
        "enum": [
          "prod",
          "non_prod"
        ]
      }
    }
  },
  "GovernanceClaimKeyRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "revision"
    ],
    "properties": {
      "owningTeam": {
        "$ref": "#/components/schemas/Identifier"
      },
      "revision": {
        "type": "integer",
        "minimum": 0
      }
    }
  },
  "GovernanceCostAlert": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "period",
      "warningMicros"
    ],
    "properties": {
      "period": {
        "type": "string",
        "enum": [
          "day",
          "month"
        ]
      },
      "warningMicros": {
        "$ref": "#/components/schemas/CostUnsigned"
      }
    }
  },
  "KeyReasonRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "revision",
      "reason"
    ],
    "properties": {
      "revision": {
        "type": "integer",
        "minimum": 0
      },
      "reason": {
        "type": "string",
        "minLength": 1
      }
    }
  },
  "GovernanceRotateKeyRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "revision"
    ],
    "properties": {
      "expiresAt": {
        "$ref": "#/components/schemas/NullableTimestamp",
        "description": "指定未來時間。省略或 null 時由核發起算 365 天。"
      },
      "overlapDays": {
        "$ref": "#/components/schemas/PositiveInteger",
        "description": "預設 14 天、上限 90 天，取自治理設定。"
      },
      "revision": {
        "type": "integer",
        "minimum": 0
      }
    }
  },
  "ProjectStatusRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "status",
      "reason"
    ],
    "properties": {
      "status": {
        "const": "archived"
      },
      "reason": {
        "type": "string",
        "minLength": 1
      }
    }
  },
  "WorkspaceStatusRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "status",
      "reason"
    ],
    "properties": {
      "status": {
        "type": "string",
        "enum": [
          "active",
          "archived"
        ]
      },
      "reason": {
        "type": "string",
        "minLength": 1
      }
    }
  },
  "RevokeKeyRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "revision"
    ],
    "properties": {
      "revision": {
        "type": "integer",
        "minimum": 0
      },
      "reason": {
        "type": "string",
        "minLength": 1
      }
    }
  },
  "AgentGroupDraft": {
    "type": "object",
    "properties": {
      "alias": {
        "type": "string"
      },
      "name": {
        "type": "string"
      },
      "agentIds": {
        "type": "array",
        "items": {
          "type": "string"
        },
        "minItems": 1,
        "uniqueItems": true
      }
    },
    "required": [
      "alias",
      "name",
      "agentIds"
    ]
  },
  "ReviewRequest": {
    "type": "object",
    "properties": {
      "targetType": {
        "type": "string",
        "enum": [
          "upstreamAgent",
          "group",
          "project"
        ]
      },
      "targetId": {
        "type": "string"
      },
      "revision": {
        "type": "integer"
      },
      "action": {
        "type": "string",
        "enum": [
          "publish",
          "enable",
          "disable"
        ]
      },
      "reason": {
        "type": "string"
      }
    },
    "required": [
      "targetType",
      "targetId",
      "revision",
      "action",
      "reason"
    ]
  },
  "CreateUpstreamAgentRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "alias",
      "name",
      "connectionMode",
      "role"
    ],
    "properties": {
      "alias": {
        "type": "string",
        "minLength": 1
      },
      "name": {
        "type": "string",
        "minLength": 1
      },
      "connectionMode": {
        "$ref": "#/components/schemas/UpstreamConnectionMode"
      },
      "role": {
        "$ref": "#/components/schemas/UpstreamAgentRole"
      },
      "endpoint": {
        "type": "string"
      },
      "cardUrl": {
        "type": "string",
        "format": "uri"
      },
      "authType": {
        "$ref": "#/components/schemas/UpstreamAuthType"
      },
      "authConfig": {
        "$ref": "#/components/schemas/UpstreamAuthConfig"
      },
      "credential": {
        "type": "string",
        "writeOnly": true
      },
      "capacity": {
        "type": "integer",
        "minimum": 1
      },
      "enabled": {
        "type": "boolean",
        "default": true
      }
    }
  },
  "UpstreamConnectionMode": {
    "type": "string",
    "enum": [
      "direct",
      "outbound"
    ]
  },
  "UpstreamAgentRole": {
    "type": "string",
    "enum": [
      "manager",
      "worker"
    ]
  },
  "UpstreamAuthType": {
    "type": "string",
    "enum": [
      "none",
      "bearer",
      "api_key_header",
      "oauth2_client_credentials"
    ]
  },
  "UpstreamAuthConfig": {
    "type": "object",
    "additionalProperties": false,
    "properties": {
      "headerName": {
        "type": "string"
      },
      "tokenUrl": {
        "type": "string",
        "format": "uri"
      },
      "clientId": {
        "type": "string"
      },
      "scopes": {
        "type": "array",
        "items": {
          "type": "string"
        }
      }
    }
  },
  "ProbeUpstreamAgentRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "cardUrl"
    ],
    "properties": {
      "cardUrl": {
        "type": "string",
        "format": "uri"
      },
      "authType": {
        "$ref": "#/components/schemas/UpstreamAuthType"
      },
      "authConfig": {
        "$ref": "#/components/schemas/UpstreamAuthConfig"
      },
      "credential": {
        "type": "string",
        "writeOnly": true
      }
    }
  },
  "UpdateUpstreamAgentRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "expectedRevision"
    ],
    "properties": {
      "name": {
        "type": "string",
        "minLength": 1
      },
      "endpoint": {
        "type": "string"
      },
      "authType": {
        "$ref": "#/components/schemas/UpstreamAuthType"
      },
      "authConfig": {
        "$ref": "#/components/schemas/UpstreamAuthConfig"
      },
      "credential": {
        "type": [
          "string",
          "null"
        ],
        "writeOnly": true
      },
      "capacity": {
        "type": "integer",
        "minimum": 1
      },
      "enabled": {
        "type": [
          "boolean",
          "null"
        ]
      },
      "expectedRevision": {
        "$ref": "#/components/schemas/PositiveInteger"
      }
    }
  },
  "CredentialLifetime": {
    "type": "object",
    "additionalProperties": false,
    "required": [],
    "properties": {
      "expiresAt": {
        "$ref": "#/components/schemas/NullableTimestamp",
        "description": "指定未來時間。省略或 null 時由核發起算 365 天。"
      }
    }
  }
};
