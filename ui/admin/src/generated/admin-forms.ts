// Generated from contracts/openapi-v1.json by npm run generate:api.
export const forms = {
  "adminRenameSubproject": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/TenantProjectId"
      }
    },
    "body": {
      "$ref": "#/components/schemas/SubprojectRenameRequest"
    }
  },
  "adminArchiveSubproject": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/TenantProjectId"
      }
    },
    "body": {
      "$ref": "#/components/schemas/SubprojectArchiveRequest"
    }
  },
  "listSubprojectAccess": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/TenantProjectId"
      }
    }
  },
  "createSubprojectAccess": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/TenantProjectId"
      }
    },
    "body": {
      "$ref": "#/components/schemas/SubprojectGrantCreate"
    }
  },
  "updateSubprojectAccess": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/TenantProjectId"
      },
      "grantId": {
        "type": "string",
        "format": "uuid"
      }
    },
    "body": {
      "$ref": "#/components/schemas/SubprojectGrantUpdate"
    }
  },
  "listAdminSubprojects": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/TenantProjectId"
      }
    }
  },
  "updateSubprojectPolicy": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/TenantProjectId"
      }
    },
    "body": {
      "$ref": "#/components/schemas/SubprojectPolicyRequest"
    }
  },
  "listAuditEvents": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "limit": {
        "type": "integer",
        "format": "int32",
        "minimum": 1,
        "maximum": 200,
        "default": 50
      }
    }
  },
  "listCosts": {
    "parameters": {
      "projectId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "agentId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "taskId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "currency": {
        "$ref": "#/components/schemas/CostCurrency"
      },
      "from": {
        "type": "string",
        "format": "date-time"
      },
      "before": {
        "type": "string",
        "format": "date-time"
      },
      "limit": {
        "type": "integer",
        "minimum": 1,
        "maximum": 200,
        "default": 50
      },
      "offset": {
        "type": "integer",
        "minimum": 0,
        "maximum": 1000000000
      }
    }
  },
  "redeliverConsumerEvent": {
    "parameters": {
      "id": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "putConsumerEventSubscription": {
    "parameters": {
      "id": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/PutConsumerEventSubscription"
    }
  },
  "listConsumerEventDeliveries": {
    "parameters": {
      "id": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "rotateConsumerEventSecret": {
    "parameters": {
      "id": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "listWorkspaces": {
    "parameters": {
      "view": {
        "type": "string",
        "enum": [
          "menu"
        ]
      }
    }
  },
  "createWorkspace": {
    "parameters": {},
    "body": {
      "$ref": "#/components/schemas/CreateWorkspaceRequest"
    }
  },
  "updateWorkspace": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/UpdateWorkspaceRequest"
    }
  },
  "listProjects": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "view": {
        "type": "string",
        "enum": [
          "menu"
        ]
      }
    }
  },
  "createProject": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/CreateProjectRequest"
    }
  },
  "updateProject": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      }
    },
    "body": {
      "$ref": "#/components/schemas/UpdateProjectRequest"
    }
  },
  "listProjectAgentResources": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      },
      "kind": {
        "type": "string",
        "enum": [
          "harness",
          "skill"
        ]
      },
      "status": {
        "type": "string",
        "enum": [
          "active",
          "archived"
        ]
      },
      "q": {
        "type": "string",
        "maxLength": 128,
        "minLength": 1
      },
      "limit": {
        "type": "integer",
        "format": "int64",
        "minimum": 1,
        "maximum": 200,
        "default": 50
      },
      "cursor": {
        "$ref": "#/components/schemas/TaskCursor"
      }
    }
  },
  "createProjectAgentResource": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      }
    },
    "body": {
      "$ref": "#/components/schemas/CreateAgentResourceRequest"
    }
  },
  "archiveProjectAgentResource": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      },
      "resourceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/AgentResourceLifecycleRequest"
    }
  },
  "putProjectAgentResourceDraft": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      },
      "resourceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/PutAgentResourceDraftRequest"
    }
  },
  "publishProjectAgentResource": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      },
      "resourceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/PublishAgentResourceRequest"
    }
  },
  "getProjectAgentResourceUsage": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      },
      "resourceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "revision": {
        "type": "integer",
        "format": "int64",
        "minimum": 1
      }
    }
  },
  "listProjectAgentResourceVersions": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      },
      "resourceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "limit": {
        "type": "integer",
        "format": "int64",
        "minimum": 1,
        "maximum": 200,
        "default": 50
      },
      "beforeRevision": {
        "type": "integer",
        "format": "int64",
        "minimum": 1
      }
    }
  },
  "revokeProjectAgentResourceVersion": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      },
      "resourceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "revision": {
        "type": "integer",
        "format": "int64",
        "minimum": 1
      }
    },
    "body": {
      "$ref": "#/components/schemas/AgentResourceLifecycleRequest"
    }
  },
  "getTaskBudget": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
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
        "maxLength": 128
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
      "at": {
        "type": "string",
        "format": "date-time"
      }
    }
  },
  "putTaskBudget": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/TaskBudgetChange"
    }
  },
  "putCostBudget": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      },
      "currency": {
        "$ref": "#/components/schemas/CostCurrency"
      }
    },
    "body": {
      "$ref": "#/components/schemas/ProjectCostBudgetWrite"
    }
  },
  "listAccessClients": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "putAccessClient": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "accessClient": {
        "$ref": "#/components/schemas/AccessClientId"
      }
    },
    "body": {
      "$ref": "#/components/schemas/PutAccessClient"
    }
  },
  "listWorkspaceKeys": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "issueWorkspaceKey": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/IssueWorkspaceKeyRequest"
    }
  },
  "updateGovernedWorkspaceKey": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "lineage": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/GovernanceUpdateKeyRequest"
    }
  },
  "claimWorkspaceKeyOwnership": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "lineage": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/GovernanceClaimKeyRequest"
    }
  },
  "resumeWorkspaceKey": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "lineage": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/KeyReasonRequest"
    }
  },
  "rotateWorkspaceKey": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "lineage": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/GovernanceRotateKeyRequest"
    }
  },
  "suspendWorkspaceKey": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "lineage": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/KeyReasonRequest"
    }
  },
  "putConsumerProjectStatus": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/CanonicalProjectId"
      }
    },
    "body": {
      "$ref": "#/components/schemas/ProjectStatusRequest"
    }
  },
  "putWorkspaceStatus": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/WorkspaceStatusRequest"
    }
  },
  "revokeWorkspaceKey": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "lineage": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/RevokeKeyRequest"
    }
  },
  "revokeAllClientKeys": {
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "accessClient": {
        "type": "string"
      }
    },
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
    "parameters": {}
  },
  "listAgentGroups": {
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "projectId": {
        "type": "string"
      }
    }
  },
  "createAgentGroup": {
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "projectId": {
        "type": "string"
      }
    },
    "body": {
      "$ref": "#/components/schemas/AgentGroupDraft"
    }
  },
  "updateAgentGroup": {
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "projectId": {
        "type": "string"
      },
      "groupId": {
        "type": "string"
      }
    },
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
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "projectId": {
        "type": "string"
      }
    },
    "body": {
      "$ref": "#/components/schemas/ReviewRequest"
    }
  },
  "listReleaseReviews": {
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "projectId": {
        "type": "string"
      }
    }
  },
  "approveReleaseReview": {
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "projectId": {
        "type": "string"
      },
      "reviewId": {
        "type": "string"
      }
    },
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
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "projectId": {
        "type": "string"
      },
      "reviewId": {
        "type": "string"
      }
    },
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
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "projectId": {
        "type": "string"
      }
    }
  },
  "createUpstreamAgent": {
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "projectId": {
        "type": "string"
      }
    },
    "body": {
      "$ref": "#/components/schemas/CreateUpstreamAgentRequest"
    }
  },
  "updateUpstreamAgent": {
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "projectId": {
        "type": "string"
      },
      "agentId": {
        "type": "string"
      }
    },
    "body": {
      "$ref": "#/components/schemas/UpdateUpstreamAgentRequest"
    }
  },
  "deleteUpstreamAgent": {
    "parameters": {
      "workspaceId": {
        "type": "string"
      },
      "projectId": {
        "type": "string"
      },
      "agentId": {
        "type": "string"
      }
    }
  },
  "listWorkspaceMembers": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "putWorkspaceMember": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "userId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/PutWorkspaceMember"
    }
  },
  "deleteWorkspaceMember": {
    "parameters": {
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "userId": {
        "$ref": "#/components/schemas/Identifier"
      }
    }
  },
  "listAdminUsers": {
    "parameters": {}
  },
  "createAdminUser": {
    "parameters": {},
    "body": {
      "$ref": "#/components/schemas/CreateAdminUserRequest"
    }
  },
  "updateAdminUser": {
    "parameters": {
      "userId": {
        "$ref": "#/components/schemas/Identifier"
      }
    },
    "body": {
      "$ref": "#/components/schemas/UpdateAdminUserRequest"
    }
  }
};
export const schemas = {
  "Identifier": {
    "type": "string",
    "description": "1 至 128 個 ASCII 字元，由英數起首，可含英數、點、底線、冒號與連字號。"
  },
  "TenantProjectId": {
    "type": "string"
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
    "description": "最多 256 個 UTF-8 位元組，至少包含一個非空白字元，且不可含 NUL。"
  },
  "TenantRevision": {
    "type": "integer",
    "minimum": 1,
    "maximum": 9007199254740991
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
        "type": "string"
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
        "type": "string"
      }
    }
  },
  "TenantClientId": {
    "type": "string"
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
        "type": "string"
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
  "CostCurrency": {
    "type": "string"
  },
  "PutConsumerEventSubscription": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "url",
      "eventTypes",
      "workspaceId",
      "projectId",
      "enabled"
    ],
    "properties": {
      "url": {
        "type": "string",
        "format": "uri",
        "description": "必須使用 HTTPS，不能指向內部網路。"
      },
      "eventTypes": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/ConsumerEventType"
        },
        "uniqueItems": true
      },
      "workspaceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "projectId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "enabled": {
        "type": "boolean"
      }
    }
  },
  "ConsumerEventType": {
    "type": "string",
    "enum": [
      "task.updated",
      "publication.changed"
    ],
    "description": "日後可能新增其他類型，只會送給有訂閱的接收端。"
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
      "slug": {
        "$ref": "#/components/schemas/ProjectSlug"
      }
    }
  },
  "ProjectLimitsInput": {
    "type": "object",
    "additionalProperties": false,
    "required": [],
    "properties": {
      "maxConcurrency": {
        "type": [
          "integer",
          "null"
        ],
        "format": "int64",
        "minimum": 0,
        "description": "同時執行的任務上限。零代表不限。"
      },
      "rateLimitRps": {
        "type": [
          "integer",
          "null"
        ],
        "format": "int64",
        "minimum": 0,
        "description": "每秒請求數上限。零代表不限。"
      }
    },
    "description": "建立時省略或為 null 代表不限，更新時代表沿用既有值。"
  },
  "ProjectSlug": {
    "type": [
      "string",
      "null"
    ],
    "minLength": 3,
    "maxLength": 63,
    "description": "Workspace 內唯一，PATCH 省略時保留，傳 null 清除。"
  },
  "CanonicalProjectId": {
    "type": "string",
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
      "slug": {
        "$ref": "#/components/schemas/ProjectSlug"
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
      }
    }
  },
  "TaskCursor": {
    "type": "string",
    "minLength": 1,
    "maxLength": 256,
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
        "maxLength": 128
      },
      "name": {
        "$ref": "#/components/schemas/Label"
      },
      "description": {
        "type": "string",
        "maxLength": 2048,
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
        "description": "原始 UTF-8，1–32,768 位元組。"
      },
      "requiredTools": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/Identifier"
        },
        "maxItems": 64,
        "uniqueItems": true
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
      "limitMicros",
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
        "maxLength": 128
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
      "limitMicros": {
        "type": "string",
        "description": "十進位字串，範圍為 0 至 9223372036854775807，單位為幣別一單位的百萬分之一。"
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
    "description": "精確的非負十進位整數。名稱以 Micros 結尾的金額，單位為幣別一單位的百萬分之一，例如 USD 的 12500 為 0.0125 美元，與 Agent 回報的 estimatedCost 同一基準。"
  },
  "AccessClientId": {
    "type": "string"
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
            "cancel"
          ]
        }
      },
      "targets": {
        "type": "array",
        "items": {
          "type": "string",
          "minLength": 1
        },
        "description": "限 Project 內的發布別名，或單一 * 代表全部。"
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
          "prod",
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
    "format": "date-time"
  },
  "NonNegativeInteger": {
    "type": "integer",
    "format": "int64",
    "minimum": 0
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
  "PositiveInteger": {
    "type": "integer",
    "format": "int64",
    "minimum": 1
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
      },
      "resources": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/MountResource"
        },
        "maxItems": 16,
        "description": "這個 Agent 掛載的 Skill 與 Harness，依陣列順序送出。版本須已發布且未撤銷，同一資源只能掛一個版本，全文合計不超過 262,144 bytes。直連 Agent 的 Agent Card 須宣告支援 resource-mount/v1。變更會產生新版本，核准後才生效。"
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
  "MountResource": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "resourceId",
      "revision"
    ],
    "properties": {
      "resourceId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "revision": {
        "$ref": "#/components/schemas/PositiveInteger"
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
      "cardUrl": {
        "type": "string",
        "format": "uri",
        "description": "重新讀取這個網址的 Agent Card 並存成新版本，送審核准後用戶端才會使用。沒有提供 endpoint 時沿用目前的端點。Card 需要驗證時須一併提供 credential，不會使用已儲存的憑證。只適用直連 Agent。"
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
      },
      "resources": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/MountResource"
        },
        "maxItems": 16,
        "description": "這個 Agent 掛載的 Skill 與 Harness，依陣列順序送出。版本須已發布且未撤銷，同一資源只能掛一個版本，全文合計不超過 262,144 bytes。直連 Agent 的 Agent Card 須宣告支援 resource-mount/v1。變更會產生新版本，核准後才生效。提供時整份替換，省略時沿用。"
      }
    }
  },
  "PutWorkspaceMember": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "role"
    ],
    "properties": {
      "role": {
        "$ref": "#/components/schemas/WorkspaceRole"
      },
      "projects": {
        "type": "array",
        "items": {
          "$ref": "#/components/schemas/ProjectMembership"
        },
        "maxItems": 1000,
        "description": "整份替換專案角色。省略時沿用，空陣列代表全部移除。"
      }
    }
  },
  "WorkspaceRole": {
    "type": "string",
    "enum": [
      "superadmin",
      "workspace admin",
      "audit",
      "member"
    ],
    "description": "member 只在被指派的專案有權限。"
  },
  "ProjectMembership": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "projectId",
      "role"
    ],
    "properties": {
      "projectId": {
        "$ref": "#/components/schemas/Identifier"
      },
      "role": {
        "$ref": "#/components/schemas/ProjectRole"
      }
    }
  },
  "ProjectRole": {
    "type": "string",
    "enum": [
      "project admin"
    ]
  },
  "CreateAdminUserRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [
      "id",
      "login"
    ],
    "properties": {
      "id": {
        "$ref": "#/components/schemas/Identifier"
      },
      "login": {
        "$ref": "#/components/schemas/LoginName"
      },
      "directorySubject": {
        "type": [
          "string",
          "null"
        ],
        "minLength": 1,
        "maxLength": 512,
        "description": "公司目錄中的 DN。使用者以公司帳號登入時，依此對應到這個帳號。需已設定 LDAP。"
      }
    }
  },
  "LoginName": {
    "type": "string",
    "minLength": 1,
    "maxLength": 128,
    "description": "登入名稱，全平台不可重複。"
  },
  "UpdateAdminUserRequest": {
    "type": "object",
    "additionalProperties": false,
    "required": [],
    "properties": {
      "login": {
        "$ref": "#/components/schemas/LoginName"
      },
      "enabled": {
        "type": "boolean",
        "description": "停用會立即結束這個帳號的所有登入。"
      },
      "directorySubject": {
        "type": [
          "string",
          "null"
        ],
        "minLength": 1,
        "maxLength": 512,
        "description": "公司目錄中的 DN。省略時沿用，null 會移除對應。"
      }
    }
  }
};
