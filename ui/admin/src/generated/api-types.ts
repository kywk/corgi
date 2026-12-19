// Generated from contracts/openapi-v1.json by npm run generate:api.
export interface paths {
    "/v1/projects/{projectIdOrSlug}/agents": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description ETag identifies the current page for this principal and project. Reauthorize before returning 304. */
        get: operations["listPublishedAgents"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/projects/{projectIdOrSlug}/agents/{alias}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["getPublishedAgent"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/.well-known/jwks.json": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["getSigningKeys"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/transfers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description 限具名 Workspace 管理員，按工作區驗 project.write。列出本端移轉紀錄，目標以 accepted 的 projectId 管理當期子案。 */
        get: operations["listSubprojectTransfer"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/transfers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description 限具名 Workspace 管理員，按工作區驗 project.write。僅限當期來源。canAcceptImmediately 是兼具管理權的 targets 子集，提交仍重驗。 */
        get: operations["previewSubprojectTransfer"];
        put?: never;
        /** @description 限具名 Workspace 管理員，按工作區驗 project.write。來源申請，每案至多一筆待決。立即接受須同時驗兩端，沿用申請理由。相同鍵及內容可重送。 */
        post: operations["requestSubprojectTransfer"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/transfers/{transferId}/accept": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** @description 限具名 Workspace 管理員，按工作區驗 project.write。目標接受，交易內重驗雙方現權並切換歸屬。同人同決定同理由同版本重送回原結果，版本過期回 revisionConflict，越界回 projectInaccessible。 */
        post: operations["acceptSubprojectTransfer"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/transfers/{transferId}/reject": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** @description 限具名 Workspace 管理員，按工作區驗 project.write。目標拒絕，保留配置。同人同決定同理由同版本重送回原結果，版本過期回 revisionConflict，越界回 projectInaccessible。 */
        post: operations["rejectSubprojectTransfer"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/transfers/{transferId}/cancel": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** @description 限具名 Workspace 管理員，按工作區驗 project.write。來源取消，保留配置。同人同決定同理由同版本重送回原結果，版本過期回 revisionConflict，越界回 projectInaccessible。 */
        post: operations["cancelSubprojectTransfer"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/projects/{projectId}/subprojects/{subprojectId}/archive": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** @description 依子案修訂不可逆封存，保留外部 ID 與歷史，不重複寫入。 */
        post: operations["archiveSubproject"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /** @description 具名管理員以子案修訂更新顯示名稱。 */
        patch: operations["adminRenameSubproject"];
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject/archive": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** @description 依子案修訂不可逆封存，保留外部 ID 與歷史，不重複寫入。 */
        post: operations["adminArchiveSubproject"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject-access": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description 列出子案授權，明拒優先。 */
        get: operations["listSubprojectAccess"];
        put?: never;
        /** @description 同工作區，以子案修訂新增授權，子案修訂加一。回傳授權修訂。 */
        post: operations["createSubprojectAccess"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject-access/{grantId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /** @description 以授權修訂完整更新旗標，關閉旗標撤權。僅授權修訂加一。 */
        patch: operations["updateSubprojectAccess"];
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject-access/impact": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description 依母案及來源身分預覽撤回母案存取的影響。 */
        get: operations["getSubprojectAccessImpact"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/projects/{projectId}/subprojects": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description 只列可見子案，依內部 ID 排序。外部 ID 精確比對，游標綁定身分、母案及篩選，末頁 nextCursor 為 null。 */
        get: operations["listSubprojects"];
        put?: never;
        /** @description 母案 Key 須有 discover，另驗來源 Access Client 在母案的建立權。先驗權，再比對冪等鍵、外部 ID，最後檢查數量及速率。 */
        post: operations["createSubproject"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/projects/{projectId}/subprojects/{subprojectId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description 驗母子關係與單案存取，只傳回可見需求與原因。 */
        get: operations["getSubproject"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /** @description 有更名權的建立者以子案修訂更新顯示名稱。 */
        patch: operations["renameSubproject"];
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subprojects": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description 母案政策與待配置清單，不分頁。母案與各 Client 的 revision 分別從 1 起算。 */
        get: operations["listAdminSubprojects"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/subproject-policy": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /** @description 限工作區管理員。帶母案 revision 更新未封存上限或指定 Client 建立權，省略欄位保持原值。 */
        patch: operations["updateSubprojectPolicy"];
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/access-clients/{id}/subproject-policy": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /** @description 限工作區管理員。使用 clients 中該 Access Client 的 revision 更新速率。 */
        patch: operations["updateSubprojectRateLimit"];
        trace?: never;
    };
    "/v1/admin/agent-resources": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 依資源範圍查詢 Harness 與 Skill */
        get: operations["listPlatformAgentResources"];
        put?: never;
        /** 原子建立資源與初始草稿 */
        post: operations["createPlatformAgentResource"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 查詢資源中繼資料 */
        get: operations["getPlatformAgentResource"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/archive": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 封存資源並保留既有引用 */
        post: operations["archivePlatformAgentResource"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/draft": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 讀取開啟中的草稿 */
        get: operations["getPlatformAgentResourceDraft"];
        /** 使用樂觀鎖新增或完整取代草稿 */
        put: operations["putPlatformAgentResourceDraft"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/draft/approve": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 以獨立具名管理者核准當版草稿 */
        post: operations["approvePlatformAgentResourceDraft"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/draft/attachments/{sha256}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /** 上傳並驗證當版草稿中的附件 */
        put: operations["putPlatformAgentResourceAttachment"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/draft/preflight": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 預檢當前草稿版本 */
        post: operations["preflightPlatformAgentResourceDraft"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/draft/reject": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 以獨立具名管理者駁回當版草稿 */
        post: operations["rejectPlatformAgentResourceDraft"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/policy": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 讀取平台資源目前的政策版
         * @description 僅供具 audit 角色或 superadmin 的身分。
         */
        get: operations["getAgentResourcePolicy"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/policy/draft": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 讀取當前政策草稿 */
        get: operations["getAgentResourcePolicyDraft"];
        /** 依預期版本完整更新政策草稿 */
        put: operations["putAgentResourcePolicyDraft"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/policy/draft/approve": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 核准固定政策草稿
         * @description 作者及同份草稿的編輯者均不可覆核。
         */
        post: operations["approveAgentResourcePolicyDraft"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/policy/draft/preflight": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 固定候選政策的預檢及影響摘要 */
        post: operations["preflightAgentResourcePolicyDraft"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/policy/draft/preflight/{preflightId}/impacts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 查詢預檢影響明細 */
        get: operations["listAgentResourcePolicyPreflightImpacts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/policy/draft/reject": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 駁回固定政策草稿
         * @description 作者及同份草稿的編輯者均不可覆核。
         */
        post: operations["rejectAgentResourcePolicyDraft"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/policy/emergency-disable": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 原子封鎖指定範圍的資源及其交付 */
        post: operations["emergencyDisableAgentResourcePolicy"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/policy/emergency-disables/{disableId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 查詢封鎖後的逐目標處置
         * @description 僅供具 audit 角色或 superadmin 的身分。
         */
        get: operations["getAgentResourcePolicyDisableProgress"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/policy/publish": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 重新驗證並發布不可變政策 revision */
        post: operations["publishAgentResourcePolicy"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/policy/revisions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 查詢平台資源政策歷史
         * @description 僅供具 audit 角色或 superadmin 的身分。
         */
        get: operations["listAgentResourcePolicyRevisions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/policy/revisions/{revision}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 查詢固定政策版
         * @description 僅供具 audit 角色或 superadmin 的身分。
         */
        get: operations["getAgentResourcePolicyRevision"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/publish": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 從當前草稿發布不可變版本 */
        post: operations["publishPlatformAgentResource"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/upgrades/apply": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 依預覽與目標版號分別建立發布草稿 */
        post: operations["applyPlatformAgentResourceUpgrade"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/upgrades/preview": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 預覽各發布目標的引用升級與阻擋原因 */
        post: operations["previewPlatformAgentResourceUpgrade"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/usage": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 查詢已發布配置中的固定引用 */
        get: operations["getPlatformAgentResourceUsage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/versions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 依版號遞減查詢版本中繼資料 */
        get: operations["listPlatformAgentResourceVersions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/versions/{revision}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 讀取固定版本與經授權的內容 */
        get: operations["getPlatformAgentResourceVersion"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/versions/{revision}/attachments/{sha256}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 下載同一資源範圍中固定版本的附件 */
        get: operations["getPlatformAgentResourceAttachment"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/agent-resources/{resourceId}/versions/{revision}/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 緊急撤銷固定版本 */
        post: operations["revokePlatformAgentResourceVersion"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/audit": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 查詢管理範圍內的稽核事件
         * @description 以 ID 遞增回傳稽核事件，保留範圍識別碼與結果碼。
         */
        get: operations["listAuditEvents"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/audit/events": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 搜尋企業稽核事件
         * @description 稽核及授權管理者可讀。依目前授權與查詢條件在資料庫篩選，按 at、eventId 遞減分頁。
         */
        get: operations["listEnterpriseAuditEvents"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/audit/exports": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 建立稽核匯出 checkpoint
         * @description 須具所選 scope 的稽核讀取及 audit.export。以固定 scope 和 query 從仍可取得的外送邊界開始。
         */
        post: operations["createAuditCheckpoint"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/audit/exports/{checkpointId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 取得一頁稽核匯出事件
         * @description 每次驗證目前對 checkpoint scope 的匯出權。持久確認前重送同一批事件，接收端用 eventId 去重。
         */
        get: operations["getAuditDelivery"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/audit/exports/{checkpointId}/ack": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 確認一頁稽核匯出事件
         * @description 下游持久寫入後提交 deliveryCursor。對目前已確認的 cursor 重送 ACK 會成功。
         */
        post: operations["acknowledgeAuditDelivery"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/costs": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 查詢授權範圍的成本、用量與預算
         * @description 先按有效 Project／Workspace 授權過濾明細與彙總。Project 警示僅供具整個 Project 授權的管理者讀取。預設取 UTC 當月。Agent、來源與時間基準篩選適用於明細與彙總。
         */
        get: operations["listCosts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/effective-permissions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 查驗目前身分的有效權限
         * @description 依 canonical Workspace 與 Project 驗權。可由 projectId 推得父 Workspace。403 表示缺少動作授權，404 表示目標不在有效範圍。
         */
        get: operations["getWorkbenchEffectivePermission"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/event-deliveries/{id}/redeliver": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 將事件重新排入投遞 */
        post: operations["redeliverConsumerEvent"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/event-subscriptions/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /** 建立或更新事件訂閱 */
        put: operations["putConsumerEventSubscription"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/event-subscriptions/{id}/deliveries": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出事件投遞紀錄 */
        get: operations["listConsumerEventDeliveries"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/event-subscriptions/{id}/rotate-secret": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 輪替事件訂閱的簽章金鑰 */
        post: operations["rotateConsumerEventSecret"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/nodes": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出平台的執行節點 */
        get: operations["listNodes"];
        put?: never;
        /**
         * 建立執行節點並核發憑證
         * @description 指定的 Project 須已存在。nodeDirect 須搭配 managed。external 須為 selfManaged worker、容量為 1、隸屬單一 Project，並指定該 Project 的 Workspace。節點 ID 重複時回 invalidState。
         */
        post: operations["createNode"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/nodes/{nodeId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * 更新執行節點設定
         * @description nodeDirect 與 external 保留原 kind、mode 與 modelRoute。這兩條路由須使用新節點 ID 及憑證啟用。縮小外部節點的 Workspace 範圍會取消超出範圍的執行中任務。
         */
        put: operations["updateNode"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/nodes/{nodeId}/credentials": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出節點憑證中繼資料 */
        get: operations["listNodeCredentials"];
        put?: never;
        /** 核發節點憑證 */
        post: operations["issueNodeCredential"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/nodes/{nodeId}/credentials/{credentialId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /** 撤銷節點憑證 */
        delete: operations["revokeNodeCredential"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/nodes/{nodeId}/credentials/{credentialId}/rotate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 輪替節點憑證 */
        post: operations["rotateNodeCredential"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/providers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出全域 Provider〔含同步狀態〕 */
        get: operations["listWorkbenchProviders"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/providers/{providerId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /** 建立或更新全域 Provider */
        put: operations["putWorkbenchProvider"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/providers/{providerId}/credentials": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 核發 outbound Provider 憑證
         * @description token 只出現一次。
         */
        post: operations["issueWorkbenchProviderCredential"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/providers/{providerId}/credentials/{credentialId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * 撤銷 outbound Provider 憑證
         * @description 使用中的 session 收到 4001 或 401。
         */
        delete: operations["revokeWorkbenchProviderCredential"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/providers/{providerId}/credentials/{credentialId}/rotate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 輪替 outbound Provider 憑證
         * @description 舊 token 保留到重疊期限。
         */
        post: operations["rotateWorkbenchProviderCredential"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/providers/{providerId}/model-changes/preview": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 預檢模型啟停與可見依賴
         * @description 限具名 human 且須 provider.read。預檢有效十分鐘，套用逐項重驗權限與版本。詳見 workbench-providers-v1.md。
         */
        post: operations["previewProviderModelChanges"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/providers/{providerId}/model-changes/apply": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 逐項套用模型啟停與查回收據
         * @description 限具名 human 且須 provider.read。預檢有效十分鐘，套用逐項重驗權限與版本。詳見 workbench-providers-v1.md。
         */
        post: operations["applyProviderModelChanges"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/providers/{providerId}/models": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出 Provider 模型與現行狀態 */
        get: operations["listWorkbenchProviderModels"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/providers/{providerId}/models/{modelId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /** 設定個別模型全域啟停 */
        put: operations["putWorkbenchProviderModel"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/providers/{providerId}/models/{modelId}/prices": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * 登錄不可變的模型價目
         * @description 生效時間與模型版本、出口及 routeKey 綁定核准的供應商模型。省略 routeKey 採用 primary。相同版本與內容可重送。
         */
        put: operations["createModelPrice"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/providers/{providerId}/sync": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 更新 Provider 模型清冊
         * @description 同步結果透過 syncStatus 與 syncErrorCode 表示。過期的同步結果回 409。
         */
        post: operations["syncWorkbenchProvider"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/release-governance": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 讀取全域配置治理
         * @description 回傳全域發布治理的狀態。
         */
        get: operations["getGlobalReleaseGovernance"];
        /**
         * 設定全域配置治理
         * @description 需有目的範圍的平台管理 grant 與具名身分。啟用後受影響的直接寫入回 409 invalidState。
         */
        put: operations["putGlobalReleaseGovernance"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/release-inbox": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 查詢授權範圍的分配數與待審收件匣
         * @description 計數與清單使用同一資料庫快照。具對應動作的角色依有效指派及當前分配委派查看可讀草稿。目錄草稿限 superadmin。待審草稿須有當版有效基準的預檢、要求核准、無阻擋且當版尚無審查決定。依更新時間與草稿 ID 遞減。
         */
        get: operations["getReleaseInbox"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/role-assignments": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出工作台角色指派 */
        get: operations["listWorkbenchRoleAssignments"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/role-assignments/{assignmentId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * 建立或恢復角色指派
         * @description 使用已知 actor ID、目前 LDAP 目錄的 subject 或群組屬性值。相同內容重試安全。
         */
        put: operations["putWorkbenchRoleAssignment"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/role-assignments/{assignmentId}/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 撤銷角色指派 */
        post: operations["revokeWorkbenchRoleAssignment"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/session": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 查詢目前管理身分 */
        get: operations["getAdminSession"];
        put?: never;
        /**
         * 建立管理 session
         * @description 同源瀏覽器可使用原平台 token，或使用具名緊急憑證及理由登入。
         */
        post: operations["loginAdminSession"];
        /**
         * 登出管理 session
         * @description 以 session cookie 驗證時撤銷該 session。成功時清除瀏覽器的管理 session cookie。
         */
        delete: operations["logoutAdminSession"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/session/ldap": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * LDAP 帳密登入
         * @description 以企業目錄驗證使用者，限同源管理台。
         */
        post: operations["loginAdminLDAP"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出可存取的 Workspace */
        get: operations["listWorkspaces"];
        put?: never;
        /**
         * 建立 Workspace
         * @description 只有 superadmin 可建立。Workspace ID 重複回 409 invalidState。
         */
        post: operations["createWorkspace"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 讀取 Workspace */
        get: operations["getWorkspace"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /** 更新 Workspace 名稱 */
        patch: operations["updateWorkspace"];
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出可存取的 Project */
        get: operations["listProjects"];
        put?: never;
        /**
         * 建立 Project
         * @description 只允許 superadmin 與涵蓋該 Workspace 的 workspace admin 建立。初始 policyVersion 為 1，啟用政策須在平台上限內。系統產生正式 ID，Workspace 內 Slug 重複時回 invalidState。
         */
        post: operations["createProject"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 查詢 Project */
        get: operations["getProject"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /** 更新 Project 名稱或背景 */
        patch: operations["updateProject"];
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 依資源範圍查詢 Harness 與 Skill */
        get: operations["listProjectAgentResources"];
        put?: never;
        /** 原子建立資源與初始草稿 */
        post: operations["createProjectAgentResource"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 查詢資源中繼資料 */
        get: operations["getProjectAgentResource"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/archive": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 封存資源並保留既有引用 */
        post: operations["archiveProjectAgentResource"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 讀取開啟中的草稿 */
        get: operations["getProjectAgentResourceDraft"];
        /** 使用樂觀鎖新增或完整取代草稿 */
        put: operations["putProjectAgentResourceDraft"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft/approve": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 以獨立具名管理者核准當版草稿 */
        post: operations["approveProjectAgentResourceDraft"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft/attachments/{sha256}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /** 上傳並驗證當版草稿中的附件 */
        put: operations["putProjectAgentResourceAttachment"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft/preflight": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 預檢當前草稿版本 */
        post: operations["preflightProjectAgentResourceDraft"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/draft/reject": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 以獨立具名管理者駁回當版草稿 */
        post: operations["rejectProjectAgentResourceDraft"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/publish": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 從當前草稿發布不可變版本 */
        post: operations["publishProjectAgentResource"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/upgrades/apply": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 依預覽與目標版號分別建立發布草稿 */
        post: operations["applyProjectAgentResourceUpgrade"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/upgrades/preview": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 預覽各發布目標的引用升級與阻擋原因 */
        post: operations["previewProjectAgentResourceUpgrade"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/usage": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 查詢已發布配置中的固定引用 */
        get: operations["getProjectAgentResourceUsage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/versions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 依版號遞減查詢版本中繼資料 */
        get: operations["listProjectAgentResourceVersions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/versions/{revision}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 讀取固定版本與經授權的內容 */
        get: operations["getProjectAgentResourceVersion"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/versions/{revision}/attachments/{sha256}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 下載同一資源範圍中固定版本的附件 */
        get: operations["getProjectAgentResourceAttachment"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/versions/{revision}/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 緊急撤銷固定版本 */
        post: operations["revokeProjectAgentResourceVersion"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/task-budgets": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 查詢任務成功費彙總與警示
         * @description 依 UTC 日或曆月、幣別及接受時歸屬統計。需 Workspace cost.read，母案彙總另需 budget.write。
         */
        get: operations["getTaskBudget"];
        /**
         * 設定任務成功費預算
         * @description 具名管理員須有 Workspace budget.write 與 cost.read，初版 expectedVersion 為零。
         */
        put: operations["putTaskBudget"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/cost-budgets/{currency}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * 設定 Project 的週期預算
         * @description 按 Project 與幣別設定 UTC 週期、影子或硬上限及警示門檻。
         */
        put: operations["putCostBudget"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/cost-reconciliations": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 以原路由嘗試識別對帳
         * @description 只使用可核實的證據。未知曾送出及未回報用量保留原預留。
         */
        post: operations["reconcileProjectModel"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/remote-cost-reconciliations": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 補登待對帳遠端用量 */
        post: operations["reconcileRemoteUsage"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/access-clients": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出可完整管理的 Access Client */
        get: operations["listAccessClients"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/access-clients/{accessClient}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /** 建立或取代 Access Client 授權上限 */
        put: operations["putAccessClient"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/api-keys": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出 Workspace API Key */
        get: operations["listWorkspaceKeys"];
        put?: never;
        /** 核發 Workspace API Key */
        post: operations["issueWorkspaceKey"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 查詢譜系目前的遮罩與專案授權 */
        get: operations["getWorkspaceKey"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /** 更新 Workspace API Key 基本資料、使用限制或完整專案授權 */
        patch: operations["updateGovernedWorkspaceKey"];
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/claim": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 接手待交接的 Key */
        post: operations["claimWorkspaceKeyOwnership"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/api-keys/{lineage}/cost-alerts/{currency}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /** 設定譜系的成本警示門檻 */
        put: operations["putConsumerKeyCostAlert"];
        post?: never;
        /** 移除譜系的成本警示門檻 */
        delete: operations["deleteConsumerKeyCostAlert"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/resume": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 恢復 Key */
        post: operations["resumeWorkspaceKey"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/rotate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 輪替 Workspace API Key
         * @description 核發同譜系的新憑證。重疊期共享專案授權，完整 token 僅在核發時回傳一次。
         */
        post: operations["rotateWorkspaceKey"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/suspend": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 暫停 Key */
        post: operations["suspendWorkspaceKey"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/release-governance": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 讀取 Project 配置治理
         * @description 回傳 Project 發布治理的目前狀態。Project 查詢需要整個 Project 的授權。
         */
        get: operations["getProjectReleaseGovernance"];
        /**
         * 設定 Project 配置治理
         * @description 需有目的範圍的平台管理 grant 與具名身分。啟用後受影響的直接寫入回 409 invalidState。
         */
        put: operations["putProjectReleaseGovernance"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/status": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /** 封存 Project，停用與啟用須經雙人覆核 */
        put: operations["putConsumerProjectStatus"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/status": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * 封存或恢復 Workspace
         * @description 封存 Workspace 前須先封存所有 Project。封存專案只停用該專案授權，其他專案共用的 Key 仍可使用。
         */
        put: operations["putWorkspaceStatus"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/api-keys/{lineage}/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 永久撤銷整個譜系 */
        post: operations["revokeWorkspaceKey"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/session/oauth": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post: operations["loginOAuth"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/access-clients/{accessClient}/revoke-all": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** @description Revoke every API key in all lineages for this access client in the workspace. */
        post: operations["revokeAllClientKeys"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/event-subscriptions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["listEventSubscriptions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/remote-agents": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["listRemoteAgents"];
        put?: never;
        /** @description Create a disabled draft. Publication requires independent review. */
        post: operations["createRemoteAgent"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/remote-agents/{agentId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["getRemoteAgent"];
        /** @description Save a new draft without changing the published revision. */
        put: operations["updateRemoteAgent"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/managed-agents": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["listManagedAgents"];
        put?: never;
        /** @description Create a disabled draft. Publication requires independent review. */
        post: operations["createManagedAgent"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/managed-agents/{agentId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["getManagedAgent"];
        /** @description Save a new draft without changing the published revision. */
        put: operations["updateManagedAgent"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/groups": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["listAgentGroups"];
        put?: never;
        /** @description Create a disabled draft. Publication requires independent review. */
        post: operations["createAgentGroup"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/groups/{groupId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["getAgentGroup"];
        /** @description Save a new draft without changing the published revision. */
        put: operations["updateAgentGroup"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/reviews": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["listReleaseReviews"];
        put?: never;
        /** @description Submit an immutable revision. Projects support enable and disable only. */
        post: operations["requestReleaseReview"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/reviews/{reviewId}/approve": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** @description Only a second authorized administrator may decide. Approval applies the requested change atomically. Return 409 for stale revisions or closed reviews. */
        post: operations["approveReleaseReview"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/reviews/{reviewId}/reject": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** @description Only a second authorized administrator may decide. Approval applies the requested change atomically. Return 409 for stale revisions or closed reviews. */
        post: operations["rejectReleaseReview"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
}
export type webhooks = Record<string, never>;
export interface components {
    schemas: {
        PublishedAgentPage: {
            items: components["schemas"]["PublishedAgent"][];
            nextCursor?: string;
        };
        PublishedAgent: {
            alias: string;
            /** Format: uri */
            cardUrl: string;
        };
        ProblemDetail: {
            /**
             * Format: uri-reference
             * @default about:blank
             */
            type?: string;
            title: string;
            status: number;
            detail?: string;
            /** Format: uri-reference */
            instance?: string;
        };
        JsonWebKeySet: {
            keys: components["schemas"]["JsonWebKey"][];
        };
        /** @description Public signing key with key-type-specific public parameters. */
        JsonWebKey: {
            kid: string;
            kty: string;
        };
        /** @description 1 至 128 個 ASCII 字元，由英數起首，可含英數、點、底線、冒號與連字號。 */
        Identifier: string;
        SubprojectTransferList: {
            transfers: components["schemas"]["SubprojectTransfer"][];
        };
        /** @description epoch、revision 固定為申請當刻子案版本。requirements 與 runningTasks 為需求數及執行中任務數。 */
        SubprojectTransfer: {
            transferId: components["schemas"]["Identifier"];
            projectId: components["schemas"]["TenantProjectId"];
            sourceWorkspaceId: components["schemas"]["Identifier"];
            targetWorkspaceId: components["schemas"]["Identifier"];
            /** @enum {string} */
            status: "pending" | "accepted" | "rejected" | "cancelled";
            epoch: components["schemas"]["TenantRevision"];
            revision: components["schemas"]["TenantRevision"];
            reason: string;
            decisionReason: string;
            runningTasks: number;
            requirements: number;
        };
        TenantProjectId: string;
        TenantRevision: number;
        SubprojectTransferPreview: {
            targets: components["schemas"]["Identifier"][];
            epoch: components["schemas"]["TenantRevision"];
            revision: components["schemas"]["TenantRevision"];
            runningTasks: number;
            requirements: number;
            canAcceptImmediately: components["schemas"]["Identifier"][];
        };
        SubprojectTransferRequest: {
            targetWorkspaceId: components["schemas"]["Identifier"];
            reason: string;
            epoch: components["schemas"]["TenantRevision"];
            revision: components["schemas"]["TenantRevision"];
            acceptImmediately: boolean;
        };
        SubprojectTransferDecision: {
            epoch: components["schemas"]["TenantRevision"];
            revision: components["schemas"]["TenantRevision"];
            reason: string;
        };
        TenantSlug: string;
        SubprojectSummary: {
            id: components["schemas"]["TenantProjectId"];
            parentProjectId: components["schemas"]["TenantProjectId"];
            externalProjectId: components["schemas"]["ExternalProjectId"];
            name: components["schemas"]["Label"];
            status: components["schemas"]["SubprojectStatus"];
            revision: components["schemas"]["TenantRevision"];
            configured: number;
            available: number;
            total: number;
            permissions: {
                access: boolean;
                /** @constant */
                createSubproject: false;
                rename: boolean;
                archive: boolean;
            };
        };
        /** @description 母案內永久唯一，區分大小寫，允許純點號。 */
        ExternalProjectId: string;
        /** @description 最多 256 個 UTF-8 位元組，至少包含一個非空白字元，且不可含 NUL。 */
        Label: string;
        /** @enum {string} */
        SubprojectStatus: "ARCHIVED" | "SUSPENDED" | "AVAILABLE" | "PARTIALLY_AVAILABLE" | "PENDING_CONFIGURATION" | "UNAVAILABLE";
        SubprojectArchiveRequest: {
            reason: string;
            revision: components["schemas"]["TenantRevision"];
        };
        SubprojectRenameRequest: {
            name: components["schemas"]["Label"];
            revision: components["schemas"]["TenantRevision"];
        };
        SubprojectGrants: {
            grants: components["schemas"]["SubprojectGrant"][];
        };
        SubprojectGrant: {
            /** Format: uuid */
            grantId: string;
            sourceWorkspaceId: components["schemas"]["Identifier"];
            accessClient: components["schemas"]["TenantClientId"];
            projectId: components["schemas"]["TenantProjectId"];
            derived: boolean;
            independent: boolean;
            denied: boolean;
            rename: boolean;
            archive: boolean;
            revision: components["schemas"]["TenantRevision"];
        };
        TenantClientId: string;
        SubprojectGrantCreate: {
            sourceWorkspaceId: components["schemas"]["Identifier"];
            accessClient: components["schemas"]["TenantClientId"];
            revision: components["schemas"]["TenantRevision"];
            independent: boolean;
            denied: boolean;
            rename: boolean;
            archive: boolean;
            reason: string;
        };
        SubprojectGrantUpdate: {
            revision: components["schemas"]["TenantRevision"];
            independent: boolean;
            denied: boolean;
            rename: boolean;
            archive: boolean;
            reason: string;
        };
        SubprojectImpact: {
            results: {
                projectId: components["schemas"]["TenantProjectId"];
                derived: boolean;
                independent: boolean;
                denied: boolean;
            }[];
        };
        CreateSubprojectRequest: {
            externalProjectId: components["schemas"]["ExternalProjectId"];
            name: components["schemas"]["Label"];
        };
        SubprojectPage: {
            subprojects: components["schemas"]["SubprojectSummary"][];
            nextCursor: string | null;
        };
        SubprojectDetail: {
            id: components["schemas"]["TenantProjectId"];
            parentProjectId: components["schemas"]["TenantProjectId"];
            externalProjectId: components["schemas"]["ExternalProjectId"];
            name: components["schemas"]["Label"];
            status: components["schemas"]["SubprojectStatus"];
            revision: components["schemas"]["TenantRevision"];
            configured: number;
            available: number;
            total: number;
            permissions: {
                access: boolean;
                /** @constant */
                createSubproject: false;
                rename: boolean;
                archive: boolean;
            };
            agents: components["schemas"]["TenantAgentStatus"][];
        };
        TenantAgentStatus: {
            alias: string;
            enabled: boolean;
            available: boolean;
        };
        SubprojectOverview: {
            revision: components["schemas"]["TenantRevision"];
            /** @default 100 */
            limit: number;
            activeCount: number;
            pendingCount: number;
            /** @description 最近一次保留中的建立拒絕，僅提供給可調整母案政策的工作區管理員。 */
            latestRejection?: {
                /** Format: date-time */
                at: string;
                code: string;
            };
            clients: components["schemas"]["SubprojectClient"][];
            subprojects: components["schemas"]["AdminSubproject"][];
        };
        SubprojectClient: {
            accessClient: components["schemas"]["TenantClientId"];
            name: string;
            /** @default false */
            createSubproject: boolean;
            /**
             * @description 同一來源 Access Client 跨母案、跨 Key 最近 60 秒的新增上限。
             * @default 10
             */
            rateLimit: number;
            revision: components["schemas"]["TenantRevision"];
        };
        AdminSubproject: {
            id: components["schemas"]["TenantProjectId"];
            parentProjectId: components["schemas"]["TenantProjectId"];
            externalProjectId: components["schemas"]["ExternalProjectId"];
            name: components["schemas"]["Label"];
            status: components["schemas"]["SubprojectStatus"];
            revision: components["schemas"]["TenantRevision"];
            configured: number;
            available: number;
            total: number;
            permissions: {
                access: boolean;
                /** @constant */
                createSubproject: false;
                rename: boolean;
                archive: boolean;
            };
            workspaceId: components["schemas"]["Identifier"];
            accessClient: components["schemas"]["TenantClientId"];
            /** Format: date-time */
            createdAt: string;
            /** Format: date-time */
            lastUsedAt: string | null;
        };
        SubprojectPolicyRequest: {
            revision: components["schemas"]["TenantRevision"];
            /** @default 100 */
            limit?: number;
            accessClient?: components["schemas"]["TenantClientId"];
            createSubproject?: boolean;
        };
        SubprojectPolicyResult: {
            revision: components["schemas"]["TenantRevision"];
            auditId: string;
        };
        SubprojectRateRequest: {
            revision: components["schemas"]["TenantRevision"];
            /**
             * @description 同一來源 Access Client 跨母案、跨 Key 最近 60 秒的新增上限。
             * @default 10
             */
            rateLimit: number;
        };
        /** @description 由服務端產生的分頁游標，請原樣傳回。 */
        TaskCursor: string;
        AgentResourcePage: {
            resources: components["schemas"]["AgentResource"][];
            nextCursor?: components["schemas"]["TaskCursor"];
        };
        AgentResource: {
            resourceId: components["schemas"]["Identifier"];
            /** @enum {string} */
            scope: "platform" | "project";
            projectId?: components["schemas"]["Identifier"];
            /** @enum {string} */
            kind: "harness" | "skill";
            slug: string;
            name: components["schemas"]["Label"];
            /** @description 最多 2,048 個 UTF-8 位元組。 */
            description: string;
            /** @enum {string} */
            status: "active" | "archived";
            /** Format: int64 */
            latestRevision: number;
            createdAt: components["schemas"]["Timestamp"];
            archive?: components["schemas"]["AgentResourceLifecycleRecord"];
        } & (unknown & unknown);
        /**
         * Format: date-time
         * @description UTC RFC 3339 時間，可含小數秒。
         */
        Timestamp: string;
        AgentResourceLifecycleRecord: {
            actor: components["schemas"]["AdminActor"];
            at: components["schemas"]["Timestamp"];
            changeReasonCode: components["schemas"]["Identifier"];
        };
        AdminActor: {
            /** @enum {string} */
            kind: "human" | "consumer" | "node" | "system";
            id: components["schemas"]["Identifier"];
            /** @enum {string} */
            role?: "superadmin" | "ai manager" | "workspace admin" | "workspace manager" | "business manager" | "audit" | "consumer" | "node";
        };
        CreateAgentResourceRequest: {
            /** @enum {string} */
            kind: "harness" | "skill";
            settings: components["schemas"]["AgentResourceSettings"];
            changeReasonCode: components["schemas"]["Identifier"];
            idempotencyKey: components["schemas"]["Identifier"];
        };
        AgentResourceSettings: {
            slug: string;
            name: components["schemas"]["Label"];
            /** @description 最多 2,048 個 UTF-8 位元組。 */
            description: string;
            /** @constant */
            contentFormat: "text/plain";
            /** @description 原始 UTF-8，1–32,768 位元組。 */
            textBody: string;
            requiredTools: components["schemas"]["Identifier"][];
            /** @description B4 套件型 Skill。 */
            package?: components["schemas"]["AgentResourcePackage"];
        };
        AgentResourcePackage: {
            hostType: components["schemas"]["Identifier"];
            entrypoint: string;
            version: components["schemas"]["Identifier"];
            sha256: string;
            attachments: components["schemas"]["AgentResourceAttachment"][];
        };
        AgentResourceAttachment: {
            path: string;
            /** Format: int64 */
            sizeBytes: number;
            sha256: string;
        };
        CreatedAgentResource: {
            resource: components["schemas"]["AgentResource"];
            draft: components["schemas"]["AgentResourceDraft"];
        };
        AgentResourceDraft: {
            resourceId: components["schemas"]["Identifier"];
            /** Format: int64 */
            baseRevision: number;
            /** Format: int64 */
            draftVersion: number;
            settings: components["schemas"]["AgentResourceSettings"];
            textSha256: string;
            /** Format: int64 */
            textSizeBytes: number;
            author: components["schemas"]["AdminActor"];
            updatedAt: components["schemas"]["Timestamp"];
            changeReasonCode: components["schemas"]["Identifier"];
            /** @enum {string} */
            state: "draft" | "approved" | "rejected";
            reviewRequired: boolean;
            preflight?: components["schemas"]["AgentResourcePreflight"];
            review?: components["schemas"]["AgentResourceReview"];
        };
        AgentResourcePreflight: {
            preflightId: components["schemas"]["Identifier"];
            resourceId: components["schemas"]["Identifier"];
            /** Format: int64 */
            baseRevision: number;
            /** Format: int64 */
            draftVersion: number;
            at: components["schemas"]["Timestamp"];
            reviewRequired: boolean;
            blockers: components["schemas"]["ResourcePreflightFinding"][];
        };
        ResourcePreflightFinding: {
            /** @enum {string} */
            code: "invalid_request" | "unauthenticated" | "forbidden" | "policy_denied" | "not_found" | "version_conflict" | "invalid_state" | "idempotency_conflict" | "stale_lease" | "resource_reference_conflict" | "resource_archived" | "resource_revoked" | "resource_digest_mismatch" | "resource_attachment_missing" | "resource_content_too_large" | "internal_error";
            field?: string;
            /** Format: int64 */
            limitBytes?: number;
            /** Format: int64 */
            actualBytes?: number;
            platformCase?: components["schemas"]["PlatformCaseMountLocation"];
        };
        PlatformCaseMountLocation: {
            platformPolicy: components["schemas"]["PlatformCasePolicyReference"];
            resource: components["schemas"]["AgentResourceReference"];
            /** @description 依平台政策順序列出缺少有效通過證據的案例 ID。 */
            caseIds: components["schemas"]["Identifier"][];
        };
        PlatformCasePolicyReference: {
            resourceId: components["schemas"]["Identifier"];
            /** @description 平台資源政策的發布版號。 */
            revision: components["schemas"]["PositiveInteger"];
        };
        /** Format: int64 */
        PositiveInteger: number;
        AgentResourceReference: {
            resourceId: components["schemas"]["Identifier"];
            /** Format: int64 */
            revision: number;
        };
        AgentResourceReview: {
            resourceId: components["schemas"]["Identifier"];
            /** Format: int64 */
            draftVersion: number;
            preflightId: components["schemas"]["Identifier"];
            actor: components["schemas"]["AdminActor"];
            scope: components["schemas"]["Scope"];
            at: components["schemas"]["Timestamp"];
            /** @enum {string} */
            decision: "approved" | "rejected";
            changeReasonCode: components["schemas"]["Identifier"];
        };
        /** @description 範圍為 (workspaceId, projectId)。空物件代表全域；只有 workspaceId 代表整個 Workspace。 */
        Scope: {
            workspaceId?: components["schemas"]["Identifier"];
            projectId?: components["schemas"]["Identifier"];
        };
        AgentResourceLifecycleRequest: {
            changeReasonCode: components["schemas"]["Identifier"];
            idempotencyKey: components["schemas"]["Identifier"];
        };
        PutAgentResourceDraftRequest: {
            /** Format: int64 */
            baseRevision: number;
            /** Format: int64 */
            expectedDraftVersion: number;
            settings: components["schemas"]["AgentResourceSettings"];
            changeReasonCode: components["schemas"]["Identifier"];
        };
        ReviewAgentResourceDraftRequest: {
            /** Format: int64 */
            expectedDraftVersion: number;
            preflightId: components["schemas"]["Identifier"];
        };
        AgentResourceDraftVersionRequest: {
            /** Format: int64 */
            expectedDraftVersion: number;
        };
        /** @description 強 ETag，保留前後引號。 */
        AgentResourcePolicyETag: string;
        AgentResourcePolicyRevision: {
            resourceId: components["schemas"]["Identifier"];
            revision: components["schemas"]["NonNegativeInteger"];
            previousRevision: components["schemas"]["NonNegativeInteger"];
            settings: components["schemas"]["AgentResourcePolicySettings"];
            etag: components["schemas"]["AgentResourcePolicyETag"];
            draftVersion?: components["schemas"]["PositiveInteger"];
            author?: components["schemas"]["AgentResourcePolicyPlatformActor"];
            publishedBy?: components["schemas"]["AgentResourcePolicyPlatformActor"];
            publishedAt?: components["schemas"]["Timestamp"];
            reason?: components["schemas"]["Identifier"];
            review?: components["schemas"]["AgentResourcePolicyReview"] & {
                /** @constant */
                decision?: "approved";
            };
        };
        /** Format: int64 */
        NonNegativeInteger: number;
        AgentResourcePolicySettings: {
            baseline: components["schemas"]["AgentResourcePolicyRule"];
            /** @description 每組 Workspace／Project 只可出現一次。 */
            projectOverrides: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["Identifier"];
                rule: components["schemas"]["AgentResourcePolicyRule"];
            }[];
            clearEmergencyDisableIds: components["schemas"]["Identifier"][];
            /** @description 僅用於具有 required 規則的平台 Harness 政策。caseId 不可重複。 */
            platformCases?: components["schemas"]["PlatformAcceptanceCase"][];
        };
        /** @description Agent 與能力選擇器兩者皆須符合，各自的空陣列表示全部。步驟 ID 須在規則內唯一。 */
        AgentResourcePolicyRule: {
            /** @constant */
            state: "blocked";
        } | {
            state: components["schemas"]["AgentResourcePolicyOpenState"];
            resourceRevision: components["schemas"]["PositiveInteger"];
            agentIds: components["schemas"]["Identifier"][];
            capabilities: components["schemas"]["Identifier"][];
            /**
             * Format: int64
             * @default 0
             */
            order?: number;
            /** @description 省略表示無此限制，空陣列表示禁止全部工具。 */
            toolAllowlist?: components["schemas"]["Identifier"][];
            requiredHostCapabilities?: components["schemas"]["AgentResourcePolicyHostCapability"][];
            requiredSteps?: components["schemas"]["AgentResourcePolicyStep"][];
        };
        AgentResourcePolicyOpenState: components["schemas"]["AgentResourcePolicyState"] & unknown;
        /** @enum {string} */
        AgentResourcePolicyState: "blocked" | "optional" | "default_on" | "required";
        /** @enum {string} */
        AgentResourcePolicyHostCapability: "layered_load" | "gateway_tools_only" | "egress_isolation" | "gateway_verified_finish";
        AgentResourcePolicyStep: {
            stepId: components["schemas"]["Identifier"];
            /** @constant */
            stepType: "redact_literals";
            /** @constant */
            contractRevision: 1;
            profileId: components["schemas"]["Identifier"];
            profileRevision: components["schemas"]["PositiveInteger"];
        };
        PlatformAcceptanceCase: {
            caseId: components["schemas"]["Identifier"];
            title: string;
            /** @description 合成輸入，JSON 上限 16 KiB。 */
            input: Record<string, never>;
            assertions: {
                /** @enum {unknown} */
                kind: "output_contains" | "output_equals";
                expected: string;
            }[];
        };
        AgentResourcePolicyPlatformActor: components["schemas"]["AgentResourcePolicyHumanActor"] & {
            /** @constant */
            role?: "superadmin";
        };
        AgentResourcePolicyHumanActor: components["schemas"]["AdminActor"] & {
            /** @constant */
            kind?: "human";
            /** @enum {string} */
            role: "superadmin" | "workspace admin" | "workspace manager";
        };
        AgentResourcePolicyReview: {
            resourceId: components["schemas"]["Identifier"];
            baseRevision: components["schemas"]["NonNegativeInteger"];
            draftVersion: components["schemas"]["PositiveInteger"];
            preflightId: components["schemas"]["Identifier"];
            preflightDigest: components["schemas"]["AgentResourcePolicySHA256"];
            actor: components["schemas"]["AgentResourcePolicyPlatformActor"];
            /** @constant */
            scope: Record<string, never>;
            /** @enum {string} */
            decision: "approved" | "rejected";
            reason: components["schemas"]["Identifier"];
            at: components["schemas"]["Timestamp"];
        };
        AgentResourcePolicySHA256: string;
        AgentResourcePolicyDraft: {
            resourceId: components["schemas"]["Identifier"];
            baseRevision: components["schemas"]["NonNegativeInteger"];
            draftVersion: components["schemas"]["PositiveInteger"];
            settings: components["schemas"]["AgentResourcePolicySettings"];
            reason: components["schemas"]["Identifier"];
            /** @enum {string} */
            state: "draft" | "approved" | "rejected";
            author: components["schemas"]["AgentResourcePolicyPlatformActor"];
            updatedAt: components["schemas"]["Timestamp"];
            etag: components["schemas"]["AgentResourcePolicyETag"];
            preflight?: components["schemas"]["AgentResourcePolicyPreflight"];
            review?: components["schemas"]["AgentResourcePolicyReview"];
        };
        AgentResourcePolicyPreflight: {
            preflightId: components["schemas"]["Identifier"];
            resourceId: components["schemas"]["Identifier"];
            baseRevision: components["schemas"]["NonNegativeInteger"];
            draftVersion: components["schemas"]["PositiveInteger"];
            preflightDigest: components["schemas"]["AgentResourcePolicySHA256"];
            at: components["schemas"]["Timestamp"];
            /** @constant */
            reviewRequired: true;
            impact: components["schemas"]["AgentResourcePolicyImpactCounts"];
            blockers: components["schemas"]["PolicyPreflightFinding"][];
        };
        AgentResourcePolicyImpactCounts: {
            added: components["schemas"]["NonNegativeInteger"];
            removed: components["schemas"]["NonNegativeInteger"];
            required: components["schemas"]["NonNegativeInteger"];
            conflicts: components["schemas"]["NonNegativeInteger"];
            staleConfigurations: components["schemas"]["NonNegativeInteger"];
        };
        PolicyPreflightFinding: {
            /** @enum {string} */
            code: "invalid_request" | "unauthenticated" | "forbidden" | "policy_denied" | "not_found" | "version_conflict" | "invalid_state" | "idempotency_conflict" | "stale_lease" | "resource_reference_conflict" | "resource_archived" | "resource_revoked" | "resource_digest_mismatch" | "resource_attachment_missing" | "resource_content_too_large" | "internal_error" | "resource_policy_selection_locked" | "resource_policy_requirements_conflict" | "resource_policy_emergency_disabled" | "resource_policy_runtime_unavailable" | "resource_policy_load_required" | "resource_policy_step_failed" | "resource_policy_result_mismatch";
            field?: string;
            /** Format: int64 */
            limitBytes?: number;
            /** Format: int64 */
            actualBytes?: number;
            resourceRevision?: components["schemas"]["PositiveInteger"];
        };
        AgentResourcePolicyDraftRequest: {
            baseRevision: components["schemas"]["NonNegativeInteger"];
            expectedDraftVersion: components["schemas"]["NonNegativeInteger"];
            settings: components["schemas"]["AgentResourcePolicySettings"];
            reason: components["schemas"]["Identifier"];
        };
        AgentResourcePolicyReviewRequest: {
            expectedDraftVersion: components["schemas"]["PositiveInteger"];
            preflightId: components["schemas"]["Identifier"];
            preflightDigest: components["schemas"]["AgentResourcePolicySHA256"];
            reason: components["schemas"]["Identifier"];
        };
        AgentResourcePolicyDraftVersionRequest: {
            expectedDraftVersion: components["schemas"]["PositiveInteger"];
        };
        AgentResourcePolicyImpactPage: {
            preflightId: components["schemas"]["Identifier"];
            impacts: {
                projectId: components["schemas"]["Identifier"];
                workspaceId?: components["schemas"]["Identifier"];
                agentId?: components["schemas"]["Identifier"];
                /** @enum {string} */
                kind: "added" | "removed" | "required" | "conflict" | "stale_configuration";
                problem?: components["schemas"]["PolicyPreflightFinding"];
                resourceRevision?: components["schemas"]["PositiveInteger"];
                field?: string;
            }[];
            nextCursor?: components["schemas"]["TaskCursor"];
        };
        AgentResourcePolicyDisableRequest: {
            scope: components["schemas"]["AgentResourcePolicyDisableScope"];
            /** @constant */
            confirm: true;
            reason: components["schemas"]["Identifier"];
            idempotencyKey: components["schemas"]["Identifier"];
        };
        AgentResourcePolicyDisableScope: {
            /** @constant */
            kind: "all";
        } | {
            /** @constant */
            kind: "projects";
            projects: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["Identifier"];
            }[];
        };
        AgentResourcePolicyDisable: {
            disableId: components["schemas"]["Identifier"];
            resourceId: components["schemas"]["Identifier"];
            scope: components["schemas"]["AgentResourcePolicyDisableScope"];
            /** @enum {string} */
            state: "active" | "cleared";
            initiatedAt: components["schemas"]["Timestamp"];
            submittedBy: components["schemas"]["AgentResourcePolicyPlatformActor"];
            reason: components["schemas"]["Identifier"];
            clearedByPolicyRevision?: components["schemas"]["PositiveInteger"];
        };
        AgentResourcePolicyDisableProgress: {
            disable: components["schemas"]["AgentResourcePolicyDisable"];
            targets: components["schemas"]["AgentResourcePolicyDisableTarget"][];
            nextCursor?: components["schemas"]["TaskCursor"];
        };
        AgentResourcePolicyDisableTarget: {
            workspaceId: components["schemas"]["Identifier"];
            projectId: components["schemas"]["Identifier"];
            taskId: components["schemas"]["Identifier"];
            attemptId?: components["schemas"]["Identifier"];
            leaseVersion?: components["schemas"]["PositiveInteger"];
            /** @enum {string} */
            state: "claim_blocked" | "cancel_requested" | "cancel_confirmed" | "result_revoked";
            updatedAt: components["schemas"]["Timestamp"];
        };
        AgentResourcePolicyPublishRequest: {
            expectedDraftVersion: components["schemas"]["PositiveInteger"];
            preflightId: components["schemas"]["Identifier"];
            preflightDigest: components["schemas"]["AgentResourcePolicySHA256"];
            idempotencyKey: components["schemas"]["Identifier"];
        };
        AgentResourcePolicyRevisionPage: {
            revisions: (components["schemas"]["AgentResourcePolicyRevision"] & {
                revision?: components["schemas"]["PositiveInteger"];
            })[];
            nextBeforeRevision?: components["schemas"]["PositiveInteger"];
        };
        PublishAgentResourceRequest: {
            /** Format: int64 */
            expectedDraftVersion: number;
            idempotencyKey: components["schemas"]["Identifier"];
            preflightId?: components["schemas"]["Identifier"];
        };
        AgentResourceVersion: {
            resourceId: components["schemas"]["Identifier"];
            /** Format: int64 */
            revision: number;
            /** Format: int64 */
            previousRevision: number;
            /** Format: int64 */
            draftVersion: number;
            slug: string;
            name: components["schemas"]["Label"];
            /** @description 最多 2,048 個 UTF-8 位元組。 */
            description: string;
            /** @enum {string} */
            status: "published" | "revoked";
            /** @constant */
            contentFormat: "text/plain";
            textSha256: string;
            /** Format: int64 */
            textSizeBytes: number;
            author: components["schemas"]["AdminActor"];
            publishedBy: components["schemas"]["AdminActor"];
            publishedAt: components["schemas"]["Timestamp"];
            changeReasonCode: components["schemas"]["Identifier"];
            settings?: components["schemas"]["AgentResourceSettings"];
            review?: components["schemas"]["AgentResourceReview"];
            revocation?: components["schemas"]["AgentResourceLifecycleRecord"];
            /** @constant */
            contentPurged?: true;
            bodyPurgedAt?: components["schemas"]["Timestamp"];
        } & unknown;
        AgentResourceUpgradeApplyRequest: {
            previewId: components["schemas"]["Identifier"];
            idempotencyKey: components["schemas"]["Identifier"];
        };
        AgentResourceUpgradeApplyResult: {
            results: components["schemas"]["AgentResourceUpgradeResult"][];
        };
        AgentResourceUpgradeResult: {
            target: components["schemas"]["ReleaseTarget"];
            /** Format: int64 */
            expectedRevision: number;
            /** @enum {string} */
            status: "ready" | "blocked" | "draft_created";
            changes: components["schemas"]["AgentResourceUpgradeChange"][];
            blockers: components["schemas"]["ResourcePreflightFinding"][];
            draftId?: components["schemas"]["Identifier"];
            /** Format: int64 */
            draftVersion?: number;
        };
        ReleaseTarget: {
            agentId: components["schemas"]["Identifier"];
            projectId?: components["schemas"]["Identifier"];
            workspaceId?: components["schemas"]["Identifier"];
        };
        AgentResourceUpgradeChange: {
            field: string;
            before: components["schemas"]["AgentResourceReference"];
            after: components["schemas"]["AgentResourceReference"];
        };
        AgentResourceUpgradePreviewRequest: {
            /** Format: int64 */
            fromRevision: number;
            /** Format: int64 */
            toRevision: number;
            targets: components["schemas"]["AgentResourceUpgradeTarget"][];
        };
        AgentResourceUpgradeTarget: {
            target: components["schemas"]["ReleaseTarget"];
            /** Format: int64 */
            expectedRevision: number;
        };
        AgentResourceUpgradePreview: {
            previewId: components["schemas"]["Identifier"];
            expiresAt: components["schemas"]["Timestamp"];
            results: components["schemas"]["AgentResourceUpgradeResult"][];
        };
        AgentResourceUsagePage: {
            usage: components["schemas"]["AgentResourceUsage"][];
            /** Format: int64 */
            total: number;
            nextCursor?: components["schemas"]["TaskCursor"];
        };
        AgentResourceUsage: {
            ref: components["schemas"]["AgentResourceReference"];
            target: components["schemas"]["ReleaseTarget"];
            /** Format: int64 */
            targetRevision: number;
            fields: string[];
        };
        AgentResourceVersionPage: {
            versions: (components["schemas"]["AgentResourceVersion"] & unknown)[];
            /** Format: int64 */
            nextBeforeRevision?: number;
        };
        AuditEvents: {
            events: components["schemas"]["AuditEvent"][];
        };
        AuditEvent: {
            id: components["schemas"]["PositiveInteger"];
            at: components["schemas"]["Timestamp"];
            action: string;
            outcome: string;
            projectId?: components["schemas"]["Identifier"];
            workspaceId?: components["schemas"]["Identifier"];
            userId?: components["schemas"]["Identifier"];
            taskId?: components["schemas"]["Identifier"];
            agentId?: components["schemas"]["Identifier"];
            attemptId?: components["schemas"]["Identifier"];
            nodeId?: components["schemas"]["Identifier"];
            toolId?: components["schemas"]["Identifier"];
            requestId?: components["schemas"]["Identifier"];
            modelRoute?: components["schemas"]["NodeModelRoute"];
            policyVersion?: components["schemas"]["PositiveInteger"];
            actor?: components["schemas"]["AdminActor"];
            credentialId?: components["schemas"]["Identifier"];
            targetActorId?: components["schemas"]["Identifier"];
            draftId?: components["schemas"]["Identifier"];
            draftVersion?: components["schemas"]["PositiveInteger"];
            changeReasonCode?: components["schemas"]["Identifier"];
            revision?: components["schemas"]["PositiveInteger"];
            previousRevision?: components["schemas"]["PositiveInteger"];
            restoredFromRevision?: components["schemas"]["PositiveInteger"];
            lifecycleChange?: components["schemas"]["AgentLifecycleChange"];
            reasonCode?: string;
            /** @description 緊急登入理由，供有權查閱此事件的 superadmin 讀取。 */
            reason?: string;
            resourceId?: components["schemas"]["Identifier"];
        };
        /** @enum {string} */
        NodeModelRoute: "gateway" | "node_direct" | "none" | "external";
        /** @description 有欄位讀取權時回傳所用的 grant 範圍、基準版本、責任人與用途前後值。 */
        AgentLifecycleChange: {
            scope: components["schemas"]["Scope"];
            baseRevision: components["schemas"]["NonNegativeInteger"];
            changes: components["schemas"]["ReleaseChange"][];
        };
        ReleaseChange: {
            field: string;
            before: unknown;
            after: unknown;
        };
        EnterpriseAuditPage: {
            events: components["schemas"]["EnterpriseAuditEvent"][];
            nextCursor?: components["schemas"]["TaskCursor"];
        };
        EnterpriseAuditEvent: {
            /** @constant */
            schemaVersion: 1;
            /** Format: uuid */
            eventId: string;
            at: components["schemas"]["Timestamp"];
            action: components["schemas"]["Identifier"];
            /** @enum {string} */
            outcome: "ok" | "blocked" | "denied" | "failed" | "unknown";
            reasonCode: components["schemas"]["Identifier"];
            scope: components["schemas"]["Scope"];
            agentId?: components["schemas"]["Identifier"];
            taskId?: components["schemas"]["Identifier"];
            attemptId?: components["schemas"]["Identifier"];
            nodeId?: components["schemas"]["Identifier"];
            toolId?: components["schemas"]["Identifier"];
            requestId?: components["schemas"]["Identifier"];
            modelId?: components["schemas"]["Identifier"];
            policyVersion?: components["schemas"]["PositiveInteger"];
            decisionPolicyVersion?: components["schemas"]["PositiveInteger"];
            agentRevision?: components["schemas"]["PositiveInteger"];
            assignmentRevision?: components["schemas"]["PositiveInteger"];
            modelVersion?: components["schemas"]["PositiveInteger"];
            leaseVersion?: components["schemas"]["PositiveInteger"];
            durationMs?: components["schemas"]["NonNegativeInteger"];
            actor?: components["schemas"]["AdminActor"];
            credentialId?: components["schemas"]["Identifier"];
            modelRoute?: components["schemas"]["NodeModelRoute"];
            draftId?: components["schemas"]["Identifier"];
            draftVersion?: components["schemas"]["PositiveInteger"];
            changeReasonCode?: components["schemas"]["Identifier"];
            revision?: components["schemas"]["PositiveInteger"];
            previousRevision?: components["schemas"]["PositiveInteger"];
            restoredFromRevision?: components["schemas"]["PositiveInteger"];
            lifecycleChange?: components["schemas"]["AgentLifecycleChange"];
            /** @enum {string} */
            retentionClass?: "task_payload" | "audit_event" | "audit_export" | "agent_resource_body";
            batchId?: components["schemas"]["Identifier"];
            cutoffAt?: components["schemas"]["Timestamp"];
            windowStartAt?: components["schemas"]["Timestamp"];
            purgedCount?: components["schemas"]["NonNegativeInteger"];
            resourceId?: components["schemas"]["Identifier"];
        };
        CreateAuditCheckpoint: {
            scope: components["schemas"]["Scope"];
            query?: {
                action?: components["schemas"]["Identifier"];
                /** @enum {string} */
                outcome?: "ok" | "blocked" | "denied" | "failed" | "unknown";
                reasonCode?: components["schemas"]["Identifier"];
                taskId?: components["schemas"]["Identifier"];
                attemptId?: components["schemas"]["Identifier"];
                from?: components["schemas"]["Timestamp"];
                before?: components["schemas"]["Timestamp"];
            };
            /**
             * @description 固定建立時的事件範圍、條件及寫入上限。
             * @default false
             */
            snapshot?: boolean;
        };
        AuditCheckpoint: {
            checkpointId: components["schemas"]["Identifier"];
            scope: components["schemas"]["Scope"];
            cursor: components["schemas"]["TaskCursor"];
            /** @constant */
            snapshot?: true;
        };
        AuditDelivery: {
            cursor: components["schemas"]["TaskCursor"];
            deliveryCursor?: components["schemas"]["TaskCursor"];
            events: components["schemas"]["EnterpriseAuditEvent"][];
        };
        AcknowledgeAuditDelivery: {
            cursor: components["schemas"]["TaskCursor"];
        };
        CostCurrency: string;
        /** @enum {string} */
        CostSource: "task_fee" | "managed_model" | "external" | "remote";
        /** @enum {string} */
        CostAtBasis: "charged" | "reserved" | "attempt_claimed" | "task_created";
        AdminCostPage: {
            entries: components["schemas"]["AdminCostEntry"][];
            totals: components["schemas"]["AdminCostTotal"][];
            budgets: components["schemas"]["AdminCostBudgetAlert"][];
            from: components["schemas"]["Timestamp"];
            before: components["schemas"]["Timestamp"];
            nextOffset?: number;
            byPriceVersion: components["schemas"]["OperationsPriceTotal"][];
        };
        AdminCostEntry: {
            target?: components["schemas"]["OperationsTarget"] | null;
            effectiveAgentId?: components["schemas"]["Identifier"] | null;
            /** @enum {unknown} */
            executionKind?: "production" | "rehearsal" | "evaluation";
            providerId?: components["schemas"]["Identifier"] | null;
            providerModelId?: string | null;
            inputMicrosPerToken?: components["schemas"]["CostUnsigned"] | null;
            outputMicrosPerToken?: components["schemas"]["CostUnsigned"] | null;
            source: components["schemas"]["CostSource"];
            at: components["schemas"]["Timestamp"];
            atBasis: components["schemas"]["CostAtBasis"];
            projectId: components["schemas"]["Identifier"];
            workspaceId: components["schemas"]["Identifier"];
            agentId?: components["schemas"]["Identifier"];
            taskId: components["schemas"]["Identifier"];
            attemptId?: components["schemas"]["Identifier"];
            requestId?: components["schemas"]["Identifier"];
            routeAttempt?: components["schemas"]["PositiveInteger"];
            routeKey?: components["schemas"]["Identifier"];
            modelRoute?: string;
            modelId?: components["schemas"]["Identifier"];
            modelVersion?: components["schemas"]["PositiveInteger"];
            agentRevision?: components["schemas"]["PositiveInteger"];
            assignmentRevision?: components["schemas"]["PositiveInteger"];
            priceVersion?: components["schemas"]["PositiveInteger"];
            priceEffectiveAt?: components["schemas"]["Timestamp"];
            periodStart?: components["schemas"]["Timestamp"];
            periodEnd?: components["schemas"]["Timestamp"];
            /** @enum {string} */
            state: "reserved" | "started" | "pending" | "settled" | "released" | "unknown";
            /** @enum {string} */
            outcome?: "pending" | "reserved" | "succeeded" | "failed" | "unknown" | "not_sent";
            reasonCode: string;
            currency: components["schemas"]["CostCurrency"] | null;
            taskFeeMinor: components["schemas"]["CostUnsigned"] | null;
            inputTokens: components["schemas"]["CostUnsigned"] | null;
            outputTokens: components["schemas"]["CostUnsigned"] | null;
            estimatedCostMicros: components["schemas"]["CostUnsigned"] | null;
            heldMicros: components["schemas"]["CostUnsigned"] | null;
            keyId: components["schemas"]["Identifier"] | null;
            keyLineageId: components["schemas"]["Identifier"] | null;
            consumerId?: string;
            principalId?: string;
            publicationId?: string;
            publicationRevision?: number;
            remote?: {
                priceMinor: string;
                usageCount: string | null;
                usageSource: string;
                reconciliationState: string;
            };
        };
        OperationsTarget: {
            /** @enum {unknown} */
            type: "agent" | "group";
            id: components["schemas"]["Identifier"];
        };
        /** @description 精確的非負十進位整數。成本微單位為最小貨幣單位的百萬分之一。 */
        CostUnsigned: string;
        AdminCostTotal: {
            currency: components["schemas"]["CostCurrency"] | null;
            successfulTaskFeesMinor: components["schemas"]["CostUnsigned"] | null;
            inputTokens: components["schemas"]["CostUnsigned"] | null;
            outputTokens: components["schemas"]["CostUnsigned"] | null;
            estimatedCostMicros: components["schemas"]["CostUnsigned"] | null;
            heldMicros: components["schemas"]["CostUnsigned"] | null;
            unresolvedModelAttempts: number;
            incompleteUsageAttempts: number;
            externalAttempts: number;
            /** @description 只在 groupBy=keyLineage 時提供。 */
            keyLineageId?: components["schemas"]["Identifier"] | null;
            pendingRemoteAttempts?: number;
        };
        AdminCostBudgetAlert: {
            workspaceId: components["schemas"]["Identifier"];
            /** @enum {string} */
            period: "day" | "month";
            /** @enum {string} */
            mode: "shadow" | "hard";
            warningMicros: components["schemas"]["CostUnsigned"];
            limitMicros: components["schemas"]["CostUnsigned"];
            projectId: components["schemas"]["Identifier"];
            currency: components["schemas"]["CostCurrency"];
            periodStart: components["schemas"]["Timestamp"];
            periodEnd: components["schemas"]["Timestamp"];
            estimatedCostMicros: components["schemas"]["CostUnsigned"];
            heldMicros: components["schemas"]["CostUnsigned"];
            /** @enum {string} */
            status: "normal" | "warning" | "shadow_limit_reached" | "hard_limit_reached";
            version: number;
        };
        OperationsPriceTotal: {
            projectId: components["schemas"]["Identifier"];
            modelId: components["schemas"]["Identifier"];
            modelRoute: components["schemas"]["NodeModelRoute"];
            routeKey: components["schemas"]["Identifier"];
            priceVersion: components["schemas"]["PositiveInteger"];
            periodStart: components["schemas"]["Timestamp"];
            periodEnd: components["schemas"]["Timestamp"];
            entryCount: components["schemas"]["PositiveInteger"];
            currency: components["schemas"]["CostCurrency"] | null;
            successfulTaskFeesMinor: components["schemas"]["CostUnsigned"] | null;
            inputTokens: components["schemas"]["CostUnsigned"] | null;
            outputTokens: components["schemas"]["CostUnsigned"] | null;
            estimatedCostMicros: components["schemas"]["CostUnsigned"] | null;
            heldMicros: components["schemas"]["CostUnsigned"] | null;
            unresolvedModelAttempts: number;
            incompleteUsageAttempts: number;
            externalAttempts: number;
        };
        EffectivePermission: {
            action: components["schemas"]["Identifier"];
            scope: components["schemas"]["Scope"];
            assignmentIds: components["schemas"]["Identifier"][];
            /** @enum {unknown} */
            reasonCode: "role_assignment";
        };
        ConsumerEventDelivery: {
            id: components["schemas"]["Identifier"];
            eventId: components["schemas"]["Identifier"];
            /** @enum {string} */
            status: "pending" | "delivered" | "dead";
            attempts: components["schemas"]["NonNegativeInteger"];
            lastStatus: number | null;
            nextAttemptAt: components["schemas"]["NullableTimestamp"];
        };
        /** Format: date-time */
        NullableTimestamp: string | null;
        PutConsumerEventSubscription: {
            /**
             * Format: uri
             * @description HTTPS。隔離測試可依設定使用 HTTP loopback。
             */
            url: string;
            eventTypes: components["schemas"]["ConsumerEventType"][];
            workspaceId?: components["schemas"]["Identifier"] | null;
            projectId?: components["schemas"]["Identifier"] | null;
            enabled: boolean;
        };
        /** @enum {string} */
        ConsumerEventType: "budget.warning" | "budget.exhausted" | "key.cost_warning" | "key.expiring" | "key.idle" | "key.suspended" | "key.resumed" | "key.revoked" | "key.rotation_completed" | "key.leaked" | "key.pending_approval" | "key.request_decided" | "key.handover_pending" | "review.due" | "review.overdue" | "project.status_changed";
        ConsumerEventSubscription: {
            id: components["schemas"]["Identifier"];
            /**
             * Format: uri
             * @description HTTPS。隔離測試可依設定使用 HTTP loopback。
             */
            url: string;
            eventTypes: components["schemas"]["ConsumerEventType"][];
            workspaceId: components["schemas"]["Identifier"] | null;
            projectId: components["schemas"]["Identifier"] | null;
            enabled: boolean;
            /** @description 僅在建立或輪替時回傳一次。 */
            secret?: string;
        };
        ConsumerEventDeliveries: {
            deliveries: components["schemas"]["ConsumerEventDelivery"][];
        };
        RotatedConsumerEventSecret: {
            /** @description 僅在建立或輪替時回傳一次。 */
            secret: string;
        };
        Nodes: {
            nodes: components["schemas"]["Node"][];
        };
        Node: {
            /** @description external 節點的群組；未宣告時為 Gateway 推定的單一 default 群組。 */
            workerPools?: components["schemas"]["WorkerPoolStatus"][];
            nodeId: components["schemas"]["Identifier"];
            name: components["schemas"]["Label"];
            kind: components["schemas"]["NodeKind"];
            mode: components["schemas"]["NodeMode"];
            modelRoute: components["schemas"]["NodeModelRoute"];
            poolId: components["schemas"]["Identifier"];
            capabilities: components["schemas"]["IdentifierList"];
            readyModelIds: components["schemas"]["IdentifierList"];
            /** @enum {string} */
            status: "online" | "busy" | "draining" | "offline";
            availableSlots: components["schemas"]["NonNegativeInteger"];
            lastHeartbeatAt: components["schemas"]["NullableTimestamp"];
            /** Format: int32 */
            capacity: number;
            readyModels?: components["schemas"]["ProjectReadyModels"];
            enabled: boolean;
            agentResourceCapabilities?: components["schemas"]["AgentResourceNodeCapabilities"];
            /** @description 允許使用節點的 Project。external 節點須恰有一項。省略時 CREATE 為空，UPDATE 沿用原設定。 */
            projects: components["schemas"]["NodeProjects"];
        } & unknown;
        WorkerPoolStatus: {
            /** @description 僅管理端節點投影。 */
            hostType?: string;
            poolId: components["schemas"]["Identifier"];
            providerId?: components["schemas"]["Identifier"];
            model?: components["schemas"]["Identifier"];
            capacity: number;
            busy: number;
        };
        /** @enum {string} */
        NodeKind: "manager" | "worker";
        /** @enum {string} */
        NodeMode: "managed" | "self_managed";
        IdentifierList: components["schemas"]["Identifier"][];
        /** @description 依節點核發的 Project 回報各 Project 的就緒模型。 */
        ProjectReadyModels: {
            workspaceId: components["schemas"]["Identifier"];
            projectId: components["schemas"]["Identifier"];
            modelIds: components["schemas"]["IdentifierList"];
        }[];
        AgentResourceNodeCapabilities: {
            /** @constant */
            manifestVersions: [
                2
            ];
            /** @constant */
            contentFormats: [
                "text/plain"
            ];
            /** Format: int64 */
            maxResolvedTextBytes: number;
            packageHosts?: components["schemas"]["Identifier"][];
            readyPackages?: components["schemas"]["AgentResourceReadyPackage"][];
            runtimeCapabilities: components["schemas"]["AgentResourcePolicyHostCapability"][];
        };
        AgentResourceReadyPackage: {
            workspaceId: components["schemas"]["Identifier"];
            projectId: components["schemas"]["Identifier"];
            ref: components["schemas"]["AgentResourceReference"];
            hostType: components["schemas"]["Identifier"];
            packageSha256: string;
        };
        NodeProjects: components["schemas"]["NodeProjectScope"][];
        NodeProjectScope: {
            workspaceId: components["schemas"]["Identifier"];
            projectId: components["schemas"]["Identifier"];
        };
        CreateNodeRequest: {
            id: components["schemas"]["Identifier"];
            name: components["schemas"]["Label"];
            expiresAt?: components["schemas"]["NullableTimestamp"];
            kind: components["schemas"]["NodeKind"];
            mode: components["schemas"]["NodeMode"];
            /** @description 省略時 managed 使用 gateway，selfManaged 使用 none。nodeDirect 與 external 須明確指定。 */
            modelRoute?: components["schemas"]["NodeModelRoute"];
            poolId: components["schemas"]["Identifier"];
            /**
             * Format: int32
             * @description external worker 固定為 1；external manager（selfManaged、external）為 1–64。
             */
            capacity: number;
            /** @default true */
            enabled?: boolean | null;
            /** @description 允許使用節點的 Project。external 節點須恰有一項。省略時 CREATE 為空，UPDATE 沿用原設定。 */
            projects?: components["schemas"]["NodeProjects"];
        };
        CreatedNode: {
            node: components["schemas"]["Node"];
            credential: components["schemas"]["NodeCredential"];
            /** @description 建立節點時核發的 Bearer 憑證。 */
            token: string;
        };
        NodeCredential: {
            id: components["schemas"]["Identifier"];
            issuedAt: components["schemas"]["NullableTimestamp"];
            expiresAt: components["schemas"]["NullableTimestamp"];
            revokedAt: components["schemas"]["NullableTimestamp"];
            lastUsedAt: components["schemas"]["NullableTimestamp"];
            nodeId: components["schemas"]["Identifier"];
            /** @constant */
            purpose: "node";
        };
        UpdateNodeRequest: {
            /** @description 可省略。提供非空 ID 時須與路徑的 nodeId 相同。 */
            id?: components["schemas"]["Identifier"] | ("" | null);
            name: components["schemas"]["Label"];
            kind: components["schemas"]["NodeKind"];
            mode: components["schemas"]["NodeMode"];
            /** @description nodeDirect 與 external 省略時沿用原路由，提供時須一致。gateway 與 none 依 mode 決定。 */
            modelRoute?: components["schemas"]["NodeModelRoute"];
            poolId: components["schemas"]["Identifier"];
            /**
             * Format: int32
             * @description external worker 固定為 1；external manager（selfManaged、external）為 1–64。
             */
            capacity: number;
            /** @description 省略或為 null 時沿用既有狀態。 */
            enabled?: boolean | null;
            /** @description 允許使用節點的 Project。external 節點須恰有一項。省略時 CREATE 為空，UPDATE 沿用原設定。 */
            projects?: components["schemas"]["NodeProjects"];
        };
        NodeCredentials: {
            credentials: components["schemas"]["NodeCredential"][];
        };
        CredentialLifetime: {
            /** @description 指定未來時間。省略或 null 時由核發起算 365 天。 */
            expiresAt?: components["schemas"]["NullableTimestamp"];
        };
        IssuedNodeCredential: {
            credential: components["schemas"]["NodeCredential"];
            token: string;
        };
        WorkbenchProviders: {
            providers: components["schemas"]["WorkbenchProvider"][];
        };
        WorkbenchProvider: {
            /** @enum {string} */
            connectionMode: "inbound" | "outbound";
            /** @enum {string} */
            connectionState: "connected" | "disconnected";
            /** @enum {string|null} */
            transport: "websocket" | "long_poll" | null;
            /** Format: date-time */
            lastSeenAt: string | null;
            sessionEpoch: number | null;
            id: components["schemas"]["Identifier"];
            kind: components["schemas"]["WorkbenchProviderKind"];
            name: components["schemas"]["Label"];
            endpoint: components["schemas"]["WorkbenchProviderEndpoint"];
            enabled: boolean;
            credentialConfigured: boolean;
            available: boolean;
            version: components["schemas"]["PositiveInteger"];
            /** @enum {string} */
            syncStatus: "pending" | "succeeded" | "failed";
            /** @enum {string} */
            syncErrorCode?: "provider_credential_missing" | "provider_credential_invalid" | "provider_authentication_failed" | "provider_unreachable" | "provider_catalog_invalid" | "provider_catalog_failed" | "provider_discovery_timeout" | "manager_discovery_failed" | "manager_revision_conflict";
            /** Format: date-time */
            lastSyncAttemptAt: string | null;
            /** Format: date-time */
            lastSyncSuccessAt: string | null;
            maxWorkers?: number;
            busyWorkers?: number;
            managerRevision?: components["schemas"]["PositiveInteger"];
            /** Format: date-time */
            availableUntil?: string;
        };
        /** @enum {string} */
        WorkbenchProviderKind: "openai_compatible" | "mcp_manager";
        /** @description OpenAI 相容 API 基底 URL 或 Manager MCP 完整 URL。使用 HTTPS，本機測試可用 loopback HTTP。禁止內嵌使用者資訊、查詢參數或 fragment。 */
        WorkbenchProviderEndpoint: string;
        PutWorkbenchProviderRequest: {
            /**
             * @description 僅 mcpManager 可用 outbound；outbound 須省略 endpoint 與 credential，inbound 須提供 endpoint。建立後不可變更。
             * @default inbound
             * @enum {string}
             */
            connectionMode?: "inbound" | "outbound";
            kind: components["schemas"]["WorkbenchProviderKind"];
            name: components["schemas"]["Label"];
            endpoint?: components["schemas"]["WorkbenchProviderEndpoint"];
            enabled: boolean;
            /** @description 建立傳 0，更新傳上次讀取的版號。 */
            expectedVersion: number;
            /** @description 寫入專用 Bearer 憑證。空字串清除。同一端點省略或傳 null 會保留。端點變更時須重新提交。 */
            credential?: string | null;
        };
        ProviderCredentialIssueRequest: {
            /**
             * @description mtls 為保留值，回 400。
             * @enum {string}
             */
            credentialType?: "bearer";
        };
        ProviderCredential: {
            credentialId: components["schemas"]["Identifier"];
            /** @enum {string} */
            credentialType: "bearer";
            /** @description 只在核發與輪替回應出現一次。 */
            token: string;
            /** Format: date-time */
            createdAt: string;
            /** Format: date-time */
            expiresAt: string | null;
            /**
             * Format: date-time
             * @description 僅輪替回應。
             */
            previousExpiresAt?: string;
        };
        ProviderCredentialRotateRequest: {
            /** @default 3600 */
            overlapSeconds?: number;
        };
        ProviderModelChange: {
            modelId: components["schemas"]["ProviderModelID"];
            enabled: boolean;
        };
        /** @description 上游回報的模型識別碼，最多 256 個 UTF-8 位元組。不可含空白或控制字元。放在路徑時須進行 URL 編碼。 */
        ProviderModelID: string;
        ProviderModelImpact: {
            modelId: components["schemas"]["ProviderModelID"];
            enabled: boolean;
            currentEnabled: boolean;
            present: boolean;
            /** Format: int64 */
            observedVersion: number;
            impactComplete: boolean;
            canApply: boolean;
            dependencies: {
                /** @enum {string} */
                kind: "agent" | "assignment" | "grant" | "user";
                workspaceId?: components["schemas"]["Identifier"];
                projectId?: components["schemas"]["Identifier"];
                agentId?: components["schemas"]["Identifier"];
                userId?: string;
            }[];
        };
        ProviderModelApplyItem: {
            modelId: components["schemas"]["ProviderModelID"];
            enabled: boolean;
            /** Format: int64 */
            observedVersion: number;
            idempotencyKey: components["schemas"]["Identifier"];
        };
        ProviderModelChangeResult: {
            modelId: components["schemas"]["ProviderModelID"];
            /** @enum {string} */
            status: "succeeded" | "failed" | "conflict" | "not_executed";
            replayed: boolean;
            /** Format: int64 */
            version?: number;
            /** @enum {string} */
            reasonCode?: "preview_expired" | "version_conflict" | "impact_changed" | "idempotency_conflict" | "model_unavailable" | "not_found" | "forbidden";
        };
        WorkbenchProviderModels: {
            models: components["schemas"]["WorkbenchProviderModel"][];
        };
        WorkbenchProviderModel: {
            providerId: components["schemas"]["Identifier"];
            modelId: components["schemas"]["ProviderModelID"];
            enabled: boolean;
            present: boolean;
            fallback?: components["schemas"]["ModelFallback"] | null;
        };
        ModelFallback: {
            dataRegion: components["schemas"]["Identifier"];
            profile: components["schemas"]["ModelFallbackProfile"];
            totalTimeoutMs: components["schemas"]["ModelFallbackTimeout"];
            cooldownMs: components["schemas"]["ModelFallbackCooldown"];
            targets: components["schemas"]["ModelFallbackTarget"][];
        };
        /**
         * @description 單一非串流文字 completion。chatTools 另支援 function tool 宣告及訊息。
         * @enum {string}
         */
        ModelFallbackProfile: "chat" | "chat_tools";
        ModelFallbackTimeout: number;
        ModelFallbackCooldown: number;
        ModelFallbackTarget: {
            routeKey: components["schemas"]["Identifier"];
            /** @enum {string} */
            modelRoute: "gateway" | "node_direct";
            dataRegion: components["schemas"]["Identifier"];
            profile: components["schemas"]["ModelFallbackProfile"];
        };
        WorkbenchProviderEnabledRequest: {
            enabled: boolean;
            /** @description 受管模型備援。省略沿用目前設定，null 清除。變更主綁定時須重新核准備援或明確清除。 */
            fallback?: components["schemas"]["PutModelFallback"] | null;
        };
        PutModelFallback: {
            dataRegion: components["schemas"]["Identifier"];
            profile: components["schemas"]["ModelFallbackProfile"];
            totalTimeoutMs: components["schemas"]["ModelFallbackTimeout"];
            cooldownMs: components["schemas"]["ModelFallbackCooldown"];
            nodeDirectPrimaryBindingSha256?: string;
            /** @description 按優先順序排列。每個出口最多兩個目標，路由鍵唯一，地區與能力須與主綁定一致。 */
            targets: components["schemas"]["PutModelFallbackTarget"][];
        };
        PutModelFallbackTarget: {
            routeKey: components["schemas"]["Identifier"];
            /** @enum {string} */
            modelRoute: "gateway" | "node_direct";
            dataRegion: components["schemas"]["Identifier"];
            profile: components["schemas"]["ModelFallbackProfile"];
            /** @description Gateway 備援使用 HTTPS 或 loopback HTTP。 */
            endpoint?: components["schemas"]["ModelEndpoint"] | "";
            model?: components["schemas"]["Label"] | "";
            credential?: string;
            bindingSha256?: string;
        };
        /**
         * Format: uri
         * @description 供應商的完整 Chat Completions HTTP(S) 端點，最多 2,048 個 UTF-8 位元組。須有主機名稱，不可含帳密、查詢參數或非空的片段。
         */
        ModelEndpoint: string;
        ManagedModelPrice: {
            modelVersion: components["schemas"]["PositiveInteger"];
            /** @enum {string} */
            modelRoute: "gateway" | "node_direct";
            /** @default primary */
            routeKey?: components["schemas"]["Identifier"];
            version: components["schemas"]["PositiveInteger"];
            effectiveAt: components["schemas"]["Timestamp"];
            currency: components["schemas"]["CostCurrency"];
            inputMicrosPerToken: components["schemas"]["CostUnsigned"];
            outputMicrosPerToken: components["schemas"]["CostUnsigned"];
            inputTokenLimit: number;
            outputTokenLimit: number;
            /** @enum {string} */
            outputLimitField: "max_tokens" | "max_completion_tokens";
            bindingSha256?: string;
        };
        ReleaseGovernance: {
            enabled: boolean;
            globalEnabled: boolean;
            projectEnabled: boolean;
            projectId?: components["schemas"]["Identifier"];
        };
        PutReleaseGovernanceRequest: {
            enabled: boolean;
        };
        ReleaseInbox: {
            /** @description 查詢篩選範圍。空物件查詢有效管理 grant 的聯集。 */
            scope: components["schemas"]["Scope"];
            observedAt: components["schemas"]["Timestamp"];
            assignmentCount: components["schemas"]["NonNegativeInteger"];
            pendingReviewCount: components["schemas"]["NonNegativeInteger"];
            drafts: components["schemas"]["ReleaseInboxDraft"][];
            nextCursor?: string;
        };
        ReleaseInboxDraft: {
            target: components["schemas"]["ReleaseTarget"];
            agentName?: string;
            draftId: components["schemas"]["Identifier"];
            draftVersion: components["schemas"]["PositiveInteger"];
            changeReasonCode: components["schemas"]["Identifier"];
            updatedAt: components["schemas"]["Timestamp"];
        };
        RoleAssignments: {
            assignments: components["schemas"]["RoleAssignment"][];
        };
        RoleAssignment: {
            id: components["schemas"]["Identifier"];
            /** @enum {string} */
            role: "superadmin" | "ai manager" | "workspace admin" | "workspace manager" | "business manager" | "audit";
            scope: components["schemas"]["Scope"];
            actorId?: components["schemas"]["Identifier"];
            groupId?: string;
            /** Format: uri */
            issuer?: string;
            permissions?: ("audit.export" | "key.leak.report")[];
            revision: number;
            revokedAt?: components["schemas"]["Timestamp"];
        };
        PutRoleAssignment: {
            /** @enum {string} */
            role: "superadmin" | "ai manager" | "workspace admin" | "workspace manager" | "business manager" | "audit";
            scope: components["schemas"]["Scope"];
            actorId?: components["schemas"]["Identifier"];
            subject?: string;
            groupId?: string;
            permissions?: ("audit.export" | "key.leak.report")[];
            reason: string;
        } & (unknown | unknown | unknown);
        RoleAssignmentRevocationReason: {
            reason: string;
        };
        LoginRequest: {
            /** @description 部署時設定的平台 bootstrap 或具名緊急 token。 */
            adminToken: string;
            /** @description 緊急登入必填，記入稽核。 */
            reason?: string;
        };
        LoggedInSession: components["schemas"]["AdminSession"];
        AdminSession: {
            actor: components["schemas"]["AdminActor"];
            assignments: {
                id: components["schemas"]["Identifier"];
                /** @enum {string} */
                role: "superadmin" | "ai manager" | "workspace admin" | "workspace manager" | "business manager" | "audit";
                scope: components["schemas"]["Scope"];
                actorId?: components["schemas"]["Identifier"];
                groupId?: string;
                /** Format: uri */
                issuer?: string;
                permissions?: ("audit.export" | "key.leak.report")[];
                revision: number;
                revokedAt?: components["schemas"]["Timestamp"];
                actions: components["schemas"]["Identifier"][];
            }[];
            workspaces: {
                id: components["schemas"]["Identifier"];
                projectIds: components["schemas"]["Identifier"][];
            }[];
        };
        Workspaces: {
            workspaces: (components["schemas"]["Workspace"] | components["schemas"]["WorkspaceMenuItem"])[];
        };
        Workspace: {
            id: components["schemas"]["Identifier"];
            name: components["schemas"]["Label"];
            /** @enum {string} */
            status: "active" | "archived";
            createdAt: components["schemas"]["Timestamp"];
        };
        WorkspaceMenuItem: {
            id: components["schemas"]["Identifier"];
            name: components["schemas"]["Label"];
        };
        CreateWorkspaceRequest: {
            id: components["schemas"]["Identifier"];
            name: components["schemas"]["Label"];
        };
        UpdateWorkspaceRequest: {
            /** @description 省略或為 null 時沿用既有名稱。 */
            name?: components["schemas"]["Label"] | null;
        };
        Projects: {
            projects: (components["schemas"]["Project"] | components["schemas"]["ProjectMenuItem"])[];
        };
        Project: {
            workspaceId: components["schemas"]["Identifier"];
            id: components["schemas"]["CanonicalProjectId"];
            name: components["schemas"]["Label"];
            background: components["schemas"]["Background"];
            policyVersion: components["schemas"]["PositiveInteger"];
            limits: components["schemas"]["ProjectLimits"];
            policy: components["schemas"]["Policy"];
            modelRequestsUsed: components["schemas"]["NonNegativeInteger"];
            modelRequestsReserved: components["schemas"]["NonNegativeInteger"];
            /**
             * @default active
             * @enum {string}
             */
            status: "active" | "suspended" | "archived";
            statusReason: string | null;
            statusChangedAt: components["schemas"]["NullableTimestamp"];
            createdAt: components["schemas"]["Timestamp"];
            slug: components["schemas"]["ProjectSlug"];
            revision: number;
        };
        /** @description 由 Gateway 產生且不可變更。 */
        CanonicalProjectId: string;
        /** @description 提供給節點的 Project 背景，最多 32,768 個 UTF-8 位元組，且不可含 NUL。 */
        Background: string;
        ProjectLimits: {
            capabilities: components["schemas"]["IdentifierList"];
            tools: components["schemas"]["IdentifierList"];
            resourcePools: components["schemas"]["IdentifierList"];
            modelIds: components["schemas"]["IdentifierList"];
            /** @description 零代表暫停派工。 */
            maxConcurrency: components["schemas"]["NonNegativeInteger"];
            modelRequestBudget: components["schemas"]["NonNegativeInteger"];
            /** @description Key 每秒請求數的設定上限。省略或為零時不限。 */
            rateLimitRps?: components["schemas"]["NonNegativeInteger"];
        };
        Policy: {
            capabilities: components["schemas"]["IdentifierList"];
            tools: components["schemas"]["IdentifierList"];
            resourcePools: components["schemas"]["IdentifierList"];
            modelIds: components["schemas"]["IdentifierList"];
            /** @description 零代表暫停派工。 */
            maxConcurrency: components["schemas"]["NonNegativeInteger"];
            modelRequestBudget: components["schemas"]["NonNegativeInteger"];
        };
        /** @description Workspace 內唯一，PATCH 省略時保留，傳 null 清除。 */
        ProjectSlug: string | null;
        ProjectMenuItem: {
            id: components["schemas"]["CanonicalProjectId"];
            name: components["schemas"]["Label"];
            workspaceId: components["schemas"]["Identifier"];
            slug: components["schemas"]["ProjectSlug"];
            /** @enum {string} */
            status?: "active" | "suspended" | "archived";
        };
        CreateProjectRequest: {
            name: components["schemas"]["Label"];
            /** @description 省略或為 null 時使用空字串。 */
            background?: components["schemas"]["Background"] | null;
            limits?: components["schemas"]["ProjectLimitsInput"] | null;
            policy?: components["schemas"]["PolicyInput"] | null;
            slug?: components["schemas"]["ProjectSlug"];
        };
        /** @description 省略或為 null 的清單預設為空陣列，省略或為 null 的配額預設為零。 */
        ProjectLimitsInput: {
            capabilities?: components["schemas"]["NullableIdentifierList"];
            tools?: components["schemas"]["NullableIdentifierList"];
            resourcePools?: components["schemas"]["NullableIdentifierList"];
            modelIds?: components["schemas"]["NullableIdentifierList"];
            /**
             * Format: int64
             * @description 零代表暫停派工。
             * @default 0
             */
            maxConcurrency?: number | null;
            /**
             * Format: int64
             * @default 0
             */
            modelRequestBudget?: number | null;
            /**
             * Format: int64
             * @description Key 每秒請求數的設定上限。零代表不限，更新時省略或為 null 會沿用既有值。
             */
            rateLimitRps?: number | null;
        };
        NullableIdentifierList: components["schemas"]["Identifier"][] | null;
        /** @description 省略或為 null 的清單預設為空陣列，省略或為 null 的配額預設為零。 */
        PolicyInput: {
            capabilities?: components["schemas"]["NullableIdentifierList"];
            tools?: components["schemas"]["NullableIdentifierList"];
            resourcePools?: components["schemas"]["NullableIdentifierList"];
            modelIds?: components["schemas"]["NullableIdentifierList"];
            /**
             * Format: int64
             * @description 零代表暫停派工。
             * @default 0
             */
            maxConcurrency?: number | null;
            /**
             * Format: int64
             * @default 0
             */
            modelRequestBudget?: number | null;
        };
        UpdateProjectRequest: {
            /** @description 省略或為 null 時沿用既有名稱。 */
            name?: components["schemas"]["Label"] | null;
            /** @description 省略或為 null 時沿用既有背景。可使用空字串清除。 */
            background?: components["schemas"]["Background"] | null;
            slug?: components["schemas"]["ProjectSlug"];
        };
        TaskBudgetReport: {
            /** @enum {string} */
            scope: "workspace" | "key" | "parent" | "child";
            subjectId: string;
            /** @enum {string} */
            period: "day" | "month";
            currency: components["schemas"]["CostCurrency"];
            /** @enum {string} */
            mode: "none" | "hard" | "shadow";
            limitMinor: string;
            /** Format: int64 */
            version: number;
            settledMinor: string;
            reservedMinor: string;
            /** @enum {string} */
            state: "normal" | "hard_limit_reached" | "shadow_limit_reached" | "unpriced";
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            before: string;
        };
        TaskBudgetChange: {
            /** @enum {string} */
            scope: "workspace" | "key" | "parent" | "child";
            subjectId: string;
            /** @enum {string} */
            period: "day" | "month";
            currency: components["schemas"]["CostCurrency"];
            /** @enum {string} */
            mode: "hard" | "shadow";
            /** @description 十進位字串，範圍為 0 至 9223372036854775807，單位為最小貨幣單位。 */
            limitMinor: string;
            /** Format: int64 */
            expectedVersion: number;
            reason: string;
        };
        ProjectCostBudgetWrite: {
            expectedVersion: number;
            /** @enum {string} */
            period: "day" | "month";
            /** @enum {string} */
            mode: "shadow" | "hard";
            warningMicros: components["schemas"]["CostUnsigned"];
            limitMicros: components["schemas"]["CostUnsigned"];
        };
        ProjectCostBudget: {
            /** @enum {string} */
            period: "day" | "month";
            /** @enum {string} */
            mode: "shadow" | "hard";
            warningMicros: components["schemas"]["CostUnsigned"];
            limitMicros: components["schemas"]["CostUnsigned"];
            version: number;
        };
        ProjectModelReconciliationRequest: {
            attemptId: components["schemas"]["Identifier"];
            requestId: components["schemas"]["Identifier"];
            routeAttempt: components["schemas"]["PositiveInteger"];
            routeKey: components["schemas"]["Identifier"];
            status: components["schemas"]["SettledModelStatus"];
            usage?: components["schemas"]["ManagedModelUsage"];
        };
        /** @enum {string} */
        SettledModelStatus: "succeeded" | "failed" | "unknown" | "not_sent";
        ManagedModelUsage: {
            /** Format: int64 */
            inputTokens?: number | null;
            /** Format: int64 */
            outputTokens?: number | null;
            /** @description 供應商回報的資料有無法驗證或表示的 token。 */
            invalid?: boolean;
        };
        ProjectModelReconciliation: {
            status: components["schemas"]["SettledModelStatus"];
            ledgerState: components["schemas"]["ManagedModelLedgerState"];
            reasonCode: string;
        };
        /** @enum {string} */
        ManagedModelLedgerState: "reserved" | "started" | "pending" | "settled" | "released";
        AccessClientList: {
            items: components["schemas"]["AccessClient"][];
            revision: number;
        };
        AccessClient: {
            accessClient: components["schemas"]["AccessClientId"];
            name: string;
            enabled: boolean;
            grants: components["schemas"]["WorkspaceGrant"][];
        };
        AccessClientId: string;
        WorkspaceGrant: {
            projectId: components["schemas"]["CanonicalProjectId"];
            enabled: boolean;
            actions: ("discover" | "invoke" | "read" | "resume" | "cancel" | "requestAgent" | "registerSkill" | "registerHarness")[];
            /** @description 限 Project 內別名或單一 *。純申請動作可用空陣列。 */
            targets: string[];
            /** @default false */
            createSubproject: boolean;
        };
        AccessClientResult: {
            accessClient: components["schemas"]["AccessClientId"];
            name: string;
            enabled: boolean;
            grants: components["schemas"]["WorkspaceGrant"][];
            revision: number;
        };
        PutAccessClient: {
            name: string;
            enabled: boolean;
            grants: components["schemas"]["WorkspaceGrant"][];
            revision: number;
        };
        WorkspaceKeys: {
            items: (components["schemas"]["WorkspaceKey"] | components["schemas"]["WorkspaceKeySummary"])[];
            revision: number;
        };
        WorkspaceKey: {
            workspaceId: components["schemas"]["Identifier"];
            id: components["schemas"]["Identifier"];
            name: components["schemas"]["Label"];
            createdAt: components["schemas"]["Timestamp"];
            expiresAt: components["schemas"]["NullableTimestamp"];
            revokedAt: components["schemas"]["NullableTimestamp"];
            lastUsedAt: components["schemas"]["NullableTimestamp"];
            lineageId: components["schemas"]["Identifier"];
            supersedesKeyId: components["schemas"]["Identifier"] | null;
            revokeAfter: components["schemas"]["NullableTimestamp"];
            /** @enum {string} */
            environment: "prod" | "non_prod";
            owner: components["schemas"]["Identifier"];
            owningTeam: components["schemas"]["Identifier"];
            description: components["schemas"]["Label"] | null;
            /** @enum {string} */
            status: "active" | "suspended" | "expired" | "revoked";
            suspendedReason: string | null;
            /** @enum {string} */
            handoverState: "none" | "pending" | "suspended_pending";
            /**
             * @description 0 表示未設定 Key 每秒請求數上限。
             * @default 0
             */
            rateLimitRps: components["schemas"]["NonNegativeInteger"];
            /**
             * @description 0 表示未設定譜系並行上限。
             * @default 0
             */
            maxConcurrency: components["schemas"]["NonNegativeInteger"];
            revision: number;
            /** @description 每個正式 Project ID 限一筆，必須在同一 Workspace。此譜系的逐專案授權。撤回全部授權後可為空陣列。 */
            grants: components["schemas"]["WorkspaceGrant"][];
            maskedKey: string;
            accessClient?: components["schemas"]["AccessClientId"];
        };
        WorkspaceKeySummary: {
            id: components["schemas"]["Identifier"];
            workspaceId: components["schemas"]["Identifier"];
            name: components["schemas"]["Label"];
            /** @enum {string} */
            environment: "prod" | "non_prod";
            /** @enum {string} */
            status: "active" | "suspended" | "expired" | "revoked";
            createdAt: components["schemas"]["Timestamp"];
            expiresAt: components["schemas"]["NullableTimestamp"];
            lastUsedAt: components["schemas"]["NullableTimestamp"];
            revokedAt: components["schemas"]["NullableTimestamp"];
            grants: {
                projectId: components["schemas"]["CanonicalProjectId"];
                enabled: boolean;
                actions: string[];
                targets: string[];
            }[];
        };
        IssueWorkspaceKeyRequest: {
            name: components["schemas"]["Label"];
            expiresAt?: components["schemas"]["NullableTimestamp"];
            /** @enum {string} */
            environment: "non_prod";
            owner: components["schemas"]["Identifier"];
            owningTeam: components["schemas"]["Identifier"];
            description?: components["schemas"]["Label"] | null;
            revision: number;
            /** @description 每個正式 Project ID 限一筆，必須在同一 Workspace。核發時至少啟用一個狀態為 active 的專案。 */
            grants: components["schemas"]["WorkspaceGrant"][];
            /**
             * @description 0 表示未設定 Key 每秒請求數上限。
             * @default 0
             */
            rateLimitRps?: components["schemas"]["NonNegativeInteger"];
            /**
             * @description 0 表示未設定譜系並行上限。
             * @default 0
             */
            maxConcurrency?: components["schemas"]["NonNegativeInteger"];
            accessClient?: components["schemas"]["AccessClientId"];
        };
        IssuedWorkspaceKey: {
            key: components["schemas"]["WorkspaceKey"];
            token: components["schemas"]["WorkspaceKeyFormat"];
        };
        /** @description 以 CRC-32/IEEE 驗證 base64url 本體，使用固定 6 字元的 base62 檢查碼。見 HTTP v1 的檢查碼附錄。 */
        WorkspaceKeyFormat: string;
        GovernanceUpdateKeyRequest: {
            owner?: components["schemas"]["Identifier"];
            owningTeam?: components["schemas"]["Identifier"];
            description?: components["schemas"]["Label"] | null;
            /**
             * @description 0 表示未設定 Key 每秒請求數上限。
             * @default 0
             */
            rateLimitRps?: components["schemas"]["NonNegativeInteger"];
            /**
             * @description 0 表示未設定譜系並行上限。
             * @default 0
             */
            maxConcurrency?: components["schemas"]["NonNegativeInteger"];
            revision: number;
            /** @description 每個正式 Project ID 限一筆，必須在同一 Workspace。PATCH 省略時不變，提供陣列則整份替換。空陣列撤回全部專案授權，不接受 null。 */
            grants?: components["schemas"]["WorkspaceGrant"][];
            name?: components["schemas"]["Label"];
            /** @enum {string} */
            environment?: "prod" | "non_prod";
        };
        GovernanceClaimKeyRequest: {
            owningTeam?: components["schemas"]["Identifier"];
            revision: number;
        };
        GovernanceCostAlert: {
            /** @enum {string} */
            period: "day" | "month";
            warningMicros: components["schemas"]["CostUnsigned"];
        };
        KeyReasonRequest: {
            revision: number;
            reason: string;
        };
        GovernanceRotateKeyRequest: {
            /** @description 指定未來時間。省略或 null 時由核發起算 365 天。 */
            expiresAt?: components["schemas"]["NullableTimestamp"];
            /** @description 預設 14 天、上限 90 天，取自治理設定。 */
            overlapDays?: components["schemas"]["PositiveInteger"];
            revision: number;
        };
        ProjectStatusRequest: {
            /** @constant */
            status: "archived";
            reason: string;
        };
        WorkspaceStatusRequest: {
            /** @enum {string} */
            status: "active" | "archived";
            reason: string;
        };
        RevokeKeyRequest: {
            revision: number;
            reason?: string;
        };
        RemoteAgent: {
            id: string;
            revision: number;
            enabled: boolean;
            alias: string;
            name: string;
            /** Format: uri */
            cardUrl: string;
        };
        RemoteAgentDraft: {
            alias: string;
            name: string;
            /** Format: uri */
            cardUrl: string;
        };
        ManagedAgent: {
            id: string;
            revision: number;
            enabled: boolean;
            alias: string;
            name: string;
            nodeId: string;
            modelId: string;
        };
        ManagedAgentDraft: {
            alias: string;
            name: string;
            nodeId: string;
            modelId: string;
        };
        AgentGroup: {
            id: string;
            revision: number;
            enabled: boolean;
            alias: string;
            name: string;
            agentIds: string[];
        };
        AgentGroupDraft: {
            alias: string;
            name: string;
            agentIds: string[];
        };
        ReleaseReview: {
            reviewId: string;
            request: components["schemas"]["ReviewRequest"];
            requestedBy: string;
            /** @enum {string} */
            status: "pending" | "approved" | "rejected";
        };
        ReviewRequest: {
            /** @enum {string} */
            targetType: "remoteAgent" | "managedAgent" | "group" | "project";
            targetId: string;
            revision: number;
            /** @enum {string} */
            action: "publish" | "enable" | "disable";
            reason: string;
        };
    };
    responses: {
        /** @description RFC 9457 Problem Details */
        Problem: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/problem+json": components["schemas"]["ProblemDetail"];
            };
        };
    };
    parameters: {
        /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
        AdminOrigin: string;
        AgentResourceKindFilter: "harness" | "skill";
        AgentResourceStatusFilter: "active" | "archived";
        /** @description 依 slug 或 name 搜尋，最多 128 個 UTF-8 位元組。 */
        AgentResourceQuery: string;
        AgentResourcePageLimit: number;
        AgentResourceCursor: components["schemas"]["TaskCursor"];
        AgentResourceId: components["schemas"]["Identifier"];
        AgentResourceAttachmentDigest: string;
        AgentResourceExpectedDraftVersion: number;
        AgentResourcePolicyPreflightId: components["schemas"]["Identifier"];
        AgentResourcePolicyDisableId: components["schemas"]["Identifier"];
        AgentResourceBeforeRevision: number;
        AgentResourceRevision: number;
        AgentResourceUsageRevision: number;
        /** @description 限制在指定 Workspace。 */
        AdminWorkspaceFilter: components["schemas"]["Identifier"];
        /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
        ProjectFilter: components["schemas"]["Identifier"];
        /** @description 前一頁最後一筆的數字 ID。僅回傳 ID 大於此值的事件，空值同省略。 */
        AuditAfterId: number;
        /** @description 每次查詢的上限。空值同省略。 */
        AuditLimit: number;
        OperationsTargetType: "agent" | "group";
        OperationsTargetID: components["schemas"]["Identifier"];
        /** @description 比對實際執行的 Agent。成本依該筆收據或成功費的 attempt 比對。 */
        OperationsEffectiveAgentID: components["schemas"]["Identifier"];
        OperationsExecutionKind: "production" | "rehearsal" | "evaluation";
        OperationsProviderID: components["schemas"]["Identifier"];
        /** @description 依送件時的公司 Agent ID 精確篩選。省略取所有任務，空值只取未記錄 Agent 的任務。 */
        AdminAgentFilter: components["schemas"]["Identifier"] | "";
        /** @description RFC 3339 起點，包含邊界。 */
        AdminFrom: string;
        /** @description RFC 3339 終點，不包含邊界。 */
        AdminBefore: string;
        ConsumerEventID: components["schemas"]["Identifier"];
        /** @description 節點 ID。 */
        NodeId: components["schemas"]["Identifier"];
        CredentialId: components["schemas"]["Identifier"];
        ProviderId: components["schemas"]["Identifier"];
        /** @description Project 內的模型 ID。 */
        ModelId: components["schemas"]["Identifier"];
        /** @description 回傳 ID 及名稱投影。 */
        MenuView: "menu";
        /** @description Workspace ID。 */
        WorkspaceId: components["schemas"]["Identifier"];
        /** @description Workspace 內的 Project ID。 */
        ProjectId: components["schemas"]["CanonicalProjectId"];
        /** @description Workspace API Key 譜系 ID，輪替後不變。 */
        Lineage: components["schemas"]["Identifier"];
        ConsumerCostCurrency: components["schemas"]["CostCurrency"];
    };
    requestBodies: never;
    headers: {
        /** @description Gateway 回應禁止儲存在快取。 */
        CacheControl: "no-store";
        NoSniff: "nosniff";
        AgentResourcePolicyETag: components["schemas"]["AgentResourcePolicyETag"];
        /** @description gateway_admin_session 的 Path 為公開部署前綴加 /v1/admin，具 HttpOnly 與 SameSite=Strict。請求使用 TLS 或管理 origin 設為 HTTPS 時加上 Secure。一般會話存續 28,800 秒，緊急會話存續 3,600 秒。 */
        SessionCookie: string;
        /** @description 以空值及 Max-Age=0 清除 gateway_admin_session。Path 為公開部署前綴加 /v1/admin，屬性與登入時相同。 */
        ExpiredSessionCookie: string;
    };
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    listPublishedAgents: {
        parameters: {
            query?: {
                cursor?: string;
            };
            header?: {
                "If-None-Match"?: string;
            };
            path: {
                projectIdOrSlug: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    ETag: string;
                    "Cache-Control"?: string;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PublishedAgentPage"];
                };
            };
            /** @description Not modified */
            304: {
                headers: {
                    ETag: string;
                    "Cache-Control"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getPublishedAgent: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                projectIdOrSlug: string;
                alias: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PublishedAgent"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getSigningKeys: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["JsonWebKeySet"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listSubprojectTransfer: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectTransferList"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    previewSubprojectTransfer: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectTransferPreview"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    requestSubprojectTransfer: {
        parameters: {
            query?: never;
            header: {
                /** @description 僅一個有效 UTF-8 值，不得全空白或含 NUL。 */
                "Idempotency-Key": string;
            };
            path: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectTransferRequest"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectTransfer"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    acceptSubprojectTransfer: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                transferId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectTransferDecision"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectTransfer"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    rejectSubprojectTransfer: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                transferId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectTransferDecision"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectTransfer"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    cancelSubprojectTransfer: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                transferId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectTransferDecision"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectTransfer"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    archiveSubproject: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                projectId: components["schemas"]["TenantProjectId"] | components["schemas"]["TenantSlug"];
                subprojectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectArchiveRequest"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectSummary"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            429: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    adminRenameSubproject: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectRenameRequest"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectSummary"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    adminArchiveSubproject: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectArchiveRequest"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectSummary"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listSubprojectAccess: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectGrants"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createSubprojectAccess: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectGrantCreate"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectGrant"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateSubprojectAccess: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["TenantProjectId"];
                grantId: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectGrantUpdate"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectGrant"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getSubprojectAccessImpact: {
        parameters: {
            query: {
                accessClient: components["schemas"]["TenantClientId"];
            };
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectImpact"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listSubprojects: {
        parameters: {
            query?: {
                externalProjectId?: components["schemas"]["ExternalProjectId"];
                status?: components["schemas"]["SubprojectStatus"];
                limit?: number;
                cursor?: string;
            };
            header?: never;
            path: {
                projectId: components["schemas"]["TenantProjectId"] | components["schemas"]["TenantSlug"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectPage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            429: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createSubproject: {
        parameters: {
            query?: never;
            header: {
                /** @description 僅一個有效 UTF-8 值，不得全空白或含 NUL。 */
                "Idempotency-Key": string;
            };
            path: {
                projectId: components["schemas"]["TenantProjectId"] | components["schemas"]["TenantSlug"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateSubprojectRequest"];
            };
        };
        responses: {
            /** @description 回傳現況，不重扣額度。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectSummary"];
                };
            };
            /** @description 新案待配置，無配給且停用。 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectSummary"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            429: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getSubproject: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                projectId: components["schemas"]["TenantProjectId"] | components["schemas"]["TenantSlug"];
                subprojectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectDetail"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            429: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    renameSubproject: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                projectId: components["schemas"]["TenantProjectId"] | components["schemas"]["TenantSlug"];
                subprojectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectRenameRequest"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectSummary"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            429: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listAdminSubprojects: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectOverview"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateSubprojectPolicy: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["TenantProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectPolicyRequest"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectPolicyResult"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateSubprojectRateLimit: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: components["schemas"]["Identifier"];
                id: components["schemas"]["TenantClientId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubprojectRateRequest"];
            };
        };
        responses: {
            /** @description 成功 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubprojectPolicyResult"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listPlatformAgentResources: {
        parameters: {
            query?: {
                kind?: components["parameters"]["AgentResourceKindFilter"];
                status?: components["parameters"]["AgentResourceStatusFilter"];
                /** @description 依 slug 或 name 搜尋，最多 128 個 UTF-8 位元組。 */
                q?: components["parameters"]["AgentResourceQuery"];
                limit?: components["parameters"]["AgentResourcePageLimit"];
                cursor?: components["parameters"]["AgentResourceCursor"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 依資源範圍查詢 Harness 與 Skill */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createPlatformAgentResource: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateAgentResourceRequest"];
            };
        };
        responses: {
            /** @description 原子建立資源與初始草稿 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CreatedAgentResource"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            413: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getPlatformAgentResource: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 查詢資源中繼資料 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResource"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    archivePlatformAgentResource: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourceLifecycleRequest"];
            };
        };
        responses: {
            /** @description 封存資源並保留既有引用 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResource"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getPlatformAgentResourceDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 讀取開啟中的草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceDraft"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putPlatformAgentResourceDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutAgentResourceDraftRequest"];
            };
        };
        responses: {
            /** @description 使用樂觀鎖新增或完整取代草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceDraft"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            413: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    approvePlatformAgentResourceDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ReviewAgentResourceDraftRequest"];
            };
        };
        responses: {
            /** @description 以獨立具名管理者核准當版草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceReview"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putPlatformAgentResourceAttachment: {
        parameters: {
            query: {
                expectedDraftVersion: components["parameters"]["AgentResourceExpectedDraftVersion"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
                sha256: components["parameters"]["AgentResourceAttachmentDigest"];
            };
            cookie?: never;
        };
        /** @description 原始附件，一檔最多 8,388,608 位元組。 */
        requestBody: {
            content: {
                "application/octet-stream": string;
            };
        };
        responses: {
            /** @description 附件已核對並綁定於目前草稿。 */
            204: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            413: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    preflightPlatformAgentResourceDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourceDraftVersionRequest"];
            };
        };
        responses: {
            /** @description 預檢當前草稿版本 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePreflight"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    rejectPlatformAgentResourceDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ReviewAgentResourceDraftRequest"];
            };
        };
        responses: {
            /** @description 以獨立具名管理者駁回當版草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceReview"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getAgentResourcePolicy: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 讀取平台資源目前的政策版 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    ETag: components["headers"]["AgentResourcePolicyETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyRevision"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getAgentResourcePolicyDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 讀取當前政策草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    ETag: components["headers"]["AgentResourcePolicyETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyDraft"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putAgentResourcePolicyDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourcePolicyDraftRequest"];
            };
        };
        responses: {
            /** @description 依預期版本完整更新政策草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    ETag: components["headers"]["AgentResourcePolicyETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyDraft"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    approveAgentResourcePolicyDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourcePolicyReviewRequest"];
            };
        };
        responses: {
            /** @description 核准固定政策草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyReview"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    preflightAgentResourcePolicyDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourcePolicyDraftVersionRequest"];
            };
        };
        responses: {
            /** @description 固定候選政策的預檢及影響摘要 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyPreflight"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listAgentResourcePolicyPreflightImpacts: {
        parameters: {
            query?: {
                limit?: components["parameters"]["AgentResourcePageLimit"];
                cursor?: components["parameters"]["AgentResourceCursor"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
                preflightId: components["parameters"]["AgentResourcePolicyPreflightId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 查詢預檢影響明細 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyImpactPage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    rejectAgentResourcePolicyDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourcePolicyReviewRequest"];
            };
        };
        responses: {
            /** @description 駁回固定政策草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyReview"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    emergencyDisableAgentResourcePolicy: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourcePolicyDisableRequest"];
            };
        };
        responses: {
            /** @description 原子封鎖指定範圍的資源及其交付 */
            202: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyDisable"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getAgentResourcePolicyDisableProgress: {
        parameters: {
            query?: {
                limit?: components["parameters"]["AgentResourcePageLimit"];
                cursor?: components["parameters"]["AgentResourceCursor"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
                disableId: components["parameters"]["AgentResourcePolicyDisableId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 查詢封鎖後的逐目標處置 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyDisableProgress"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    publishAgentResourcePolicy: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourcePolicyPublishRequest"];
            };
        };
        responses: {
            /** @description 重新驗證並發布不可變政策 revision */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    ETag: components["headers"]["AgentResourcePolicyETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyRevision"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listAgentResourcePolicyRevisions: {
        parameters: {
            query?: {
                limit?: components["parameters"]["AgentResourcePageLimit"];
                beforeRevision?: components["parameters"]["AgentResourceBeforeRevision"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 查詢平台資源政策歷史 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyRevisionPage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getAgentResourcePolicyRevision: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
                revision: components["parameters"]["AgentResourceRevision"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 查詢固定政策版 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    ETag: components["headers"]["AgentResourcePolicyETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePolicyRevision"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    publishPlatformAgentResource: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PublishAgentResourceRequest"];
            };
        };
        responses: {
            /** @description 從當前草稿發布不可變版本 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceVersion"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    applyPlatformAgentResourceUpgrade: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourceUpgradeApplyRequest"];
            };
        };
        responses: {
            /** @description 依預覽與目標版號分別建立發布草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceUpgradeApplyResult"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    previewPlatformAgentResourceUpgrade: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourceUpgradePreviewRequest"];
            };
        };
        responses: {
            /** @description 預覽各發布目標的引用升級與阻擋原因 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceUpgradePreview"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getPlatformAgentResourceUsage: {
        parameters: {
            query?: {
                revision?: components["parameters"]["AgentResourceUsageRevision"];
                limit?: components["parameters"]["AgentResourcePageLimit"];
                cursor?: components["parameters"]["AgentResourceCursor"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 查詢已發布配置中的固定引用 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceUsagePage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listPlatformAgentResourceVersions: {
        parameters: {
            query?: {
                limit?: components["parameters"]["AgentResourcePageLimit"];
                beforeRevision?: components["parameters"]["AgentResourceBeforeRevision"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 依版號遞減查詢版本中繼資料 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceVersionPage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getPlatformAgentResourceVersion: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
                revision: components["parameters"]["AgentResourceRevision"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 讀取固定版本與經授權的內容 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceVersion"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getPlatformAgentResourceAttachment: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
                revision: components["parameters"]["AgentResourceRevision"];
                sha256: components["parameters"]["AgentResourceAttachmentDigest"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 在授權範圍內的原始附件位元組。 */
            200: {
                headers: {
                    "Content-Length"?: number;
                    "Cache-Control"?: "no-store";
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/octet-stream": string;
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    revokePlatformAgentResourceVersion: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                resourceId: components["parameters"]["AgentResourceId"];
                revision: components["parameters"]["AgentResourceRevision"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourceLifecycleRequest"];
            };
        };
        responses: {
            /** @description 緊急撤銷固定版本 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceVersion"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listAuditEvents: {
        parameters: {
            query?: {
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                /** @description 前一頁最後一筆的數字 ID。僅回傳 ID 大於此值的事件，空值同省略。 */
                afterId?: components["parameters"]["AuditAfterId"];
                /** @description 每次查詢的上限。空值同省略。 */
                limit?: components["parameters"]["AuditLimit"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 稽核事件清單。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AuditEvents"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listEnterpriseAuditEvents: {
        parameters: {
            query?: {
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 事件動作。 */
                action?: components["schemas"]["Identifier"];
                /** @description 結構化結果。 */
                outcome?: "ok" | "blocked" | "denied" | "failed" | "unknown";
                /** @description 固定原因代碼。 */
                reasonCode?: components["schemas"]["Identifier"];
                /** @description 任務 ID。 */
                taskId?: components["schemas"]["Identifier"];
                /** @description Attempt ID。 */
                attemptId?: components["schemas"]["Identifier"];
                /** @description 事件時間起點，含端點。 */
                from?: components["schemas"]["Timestamp"];
                /** @description 事件時間終點，不含端點。 */
                before?: components["schemas"]["Timestamp"];
                /** @description 在中繼資料欄位不分大小寫做字面比對，最多 256 UTF-8 位元組。 */
                q?: string;
                /** @description 每次查詢的上限。空值同省略。 */
                limit?: components["parameters"]["AuditLimit"];
                /** @description 原樣帶入上一頁的 nextCursor。 */
                cursor?: components["schemas"]["TaskCursor"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 搜尋企業稽核事件 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EnterpriseAuditPage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createAuditCheckpoint: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateAuditCheckpoint"];
            };
        };
        responses: {
            /** @description 建立稽核匯出 checkpoint */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AuditCheckpoint"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getAuditDelivery: {
        parameters: {
            query?: {
                /** @description 目前已確認的 cursor，省略時使用服務端 checkpoint。 */
                cursor?: components["schemas"]["TaskCursor"];
                /** @description 每次查詢的上限。空值同省略。 */
                limit?: components["parameters"]["AuditLimit"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                checkpointId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 取得一頁稽核匯出事件 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AuditDelivery"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            410: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    acknowledgeAuditDelivery: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                checkpointId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AcknowledgeAuditDelivery"];
            };
        };
        responses: {
            /** @description 確認一頁稽核匯出事件 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AuditCheckpoint"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            410: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listCosts: {
        parameters: {
            query?: {
                targetType?: components["parameters"]["OperationsTargetType"];
                targetId?: components["parameters"]["OperationsTargetID"];
                /** @description 比對實際執行的 Agent。成本依該筆收據或成功費的 attempt 比對。 */
                effectiveAgentId?: components["parameters"]["OperationsEffectiveAgentID"];
                executionKind?: components["parameters"]["OperationsExecutionKind"];
                providerId?: components["parameters"]["OperationsProviderID"];
                attemptId?: components["schemas"]["Identifier"];
                requestId?: components["schemas"]["Identifier"];
                routeKey?: components["schemas"]["Identifier"];
                routeAttempt?: number;
                priceVersion?: components["schemas"]["PositiveInteger"];
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 依送件時的公司 Agent ID 精確篩選。省略取所有任務，空值只取未記錄 Agent 的任務。 */
                agentId?: components["parameters"]["AdminAgentFilter"];
                taskId?: components["schemas"]["Identifier"];
                /** @description unknown 選取無法歸入幣別的帳務資料。 */
                currency?: components["schemas"]["CostCurrency"] | "unknown";
                source?: components["schemas"]["CostSource"];
                atBasis?: components["schemas"]["CostAtBasis"];
                /** @description RFC 3339 起點，包含邊界。 */
                from?: components["parameters"]["AdminFrom"];
                /** @description RFC 3339 終點，不包含邊界。 */
                before?: components["parameters"]["AdminBefore"];
                limit?: number;
                offset?: number;
                /** @description 精確篩選明細與彙總。 */
                keyLineageId?: components["schemas"]["Identifier"];
                /** @description totals 按 Key 譜系與幣別彙總。 */
                groupBy?: "key_lineage";
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 逐筆明細、按幣別彙總及目前週期的預算警示。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AdminCostPage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getWorkbenchEffectivePermission: {
        parameters: {
            query: {
                action: components["schemas"]["Identifier"];
                workspaceId?: components["schemas"]["Identifier"];
                projectId?: components["schemas"]["Identifier"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 成功。 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EffectivePermission"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    redeliverConsumerEvent: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                id: components["parameters"]["ConsumerEventID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 將事件重新排入投遞 */
            202: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ConsumerEventDelivery"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putConsumerEventSubscription: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                id: components["parameters"]["ConsumerEventID"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutConsumerEventSubscription"];
            };
        };
        responses: {
            /** @description 建立或更新事件訂閱 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ConsumerEventSubscription"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listConsumerEventDeliveries: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                id: components["parameters"]["ConsumerEventID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 列出事件投遞紀錄 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ConsumerEventDeliveries"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    rotateConsumerEventSecret: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                id: components["parameters"]["ConsumerEventID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 輪替事件訂閱的簽章金鑰 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RotatedConsumerEventSecret"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listNodes: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 節點清單與席位狀態。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Nodes"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createNode: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateNodeRequest"];
            };
        };
        responses: {
            /** @description 新節點與其 Bearer 憑證。 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CreatedNode"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateNode: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description 節點 ID。 */
                nodeId: components["parameters"]["NodeId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["UpdateNodeRequest"];
            };
        };
        responses: {
            /** @description 更新後的節點。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Node"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listNodeCredentials: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description 節點 ID。 */
                nodeId: components["parameters"]["NodeId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 節點憑證清單。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["NodeCredentials"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    issueNodeCredential: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description 節點 ID。 */
                nodeId: components["parameters"]["NodeId"];
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["CredentialLifetime"];
            };
        };
        responses: {
            /** @description 新憑證與只回傳一次的 token。 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedNodeCredential"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    revokeNodeCredential: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description 節點 ID。 */
                nodeId: components["parameters"]["NodeId"];
                credentialId: components["parameters"]["CredentialId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 已撤銷該節點的指定憑證。 */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    rotateNodeCredential: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description 節點 ID。 */
                nodeId: components["parameters"]["NodeId"];
                credentialId: components["parameters"]["CredentialId"];
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["CredentialLifetime"];
            };
        };
        responses: {
            /** @description 同一節點的新憑證與只回傳一次的 token。 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedNodeCredential"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listWorkbenchProviders: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 操作結果。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkbenchProviders"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putWorkbenchProvider: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                providerId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutWorkbenchProviderRequest"];
            };
        };
        responses: {
            /** @description 操作結果。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkbenchProvider"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    issueWorkbenchProviderCredential: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                providerId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["ProviderCredentialIssueRequest"];
            };
        };
        responses: {
            /** @description 新憑證。 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProviderCredential"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    revokeWorkbenchProviderCredential: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                providerId: components["schemas"]["Identifier"];
                credentialId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 已撤銷。 */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    rotateWorkbenchProviderCredential: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                providerId: components["schemas"]["Identifier"];
                credentialId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["ProviderCredentialRotateRequest"];
            };
        };
        responses: {
            /** @description 新憑證。 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProviderCredential"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    previewProviderModelChanges: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                providerId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    items: components["schemas"]["ProviderModelChange"][];
                };
            };
        };
        responses: {
            /** @description 操作結果。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        previewId: components["schemas"]["Identifier"];
                        /** Format: date-time */
                        expiresAt: string;
                        items: components["schemas"]["ProviderModelImpact"][];
                    };
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    applyProviderModelChanges: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                providerId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    previewId: components["schemas"]["Identifier"];
                    items: components["schemas"]["ProviderModelApplyItem"][];
                };
            };
        };
        responses: {
            /** @description 操作結果。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["ProviderModelChangeResult"][];
                    };
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listWorkbenchProviderModels: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                providerId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 操作結果。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkbenchProviderModels"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putWorkbenchProviderModel: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                providerId: components["schemas"]["Identifier"];
                modelId: components["schemas"]["ProviderModelID"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["WorkbenchProviderEnabledRequest"];
            };
        };
        responses: {
            /** @description 操作結果。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkbenchProviderModel"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createModelPrice: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                providerId: components["parameters"]["ProviderId"];
                /** @description Project 內的模型 ID。 */
                modelId: components["parameters"]["ModelId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ManagedModelPrice"];
            };
        };
        responses: {
            /** @description 登錄不可變的模型價目。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ManagedModelPrice"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    syncWorkbenchProvider: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                providerId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": Record<string, never>;
            };
        };
        responses: {
            /** @description 操作結果。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkbenchProvider"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getGlobalReleaseGovernance: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 讀取全域配置治理。 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseGovernance"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putGlobalReleaseGovernance: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutReleaseGovernanceRequest"];
            };
        };
        responses: {
            /** @description 設定全域配置治理。 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseGovernance"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getReleaseInbox: {
        parameters: {
            query?: {
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 只取計數時使用 counts，省略 limit 與 cursor。 */
                view?: "counts";
                limit?: number;
                /** @description 沿用篩選並原樣帶入上一頁的 nextCursor。 */
                cursor?: string;
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 授權範圍的集合計數與當頁待審草稿。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseInbox"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listWorkbenchRoleAssignments: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 成功。 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RoleAssignments"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putWorkbenchRoleAssignment: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                assignmentId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutRoleAssignment"];
            };
        };
        responses: {
            /** @description 成功。 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RoleAssignment"];
                };
            };
            /** @description 成功。 */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RoleAssignment"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    revokeWorkbenchRoleAssignment: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                assignmentId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RoleAssignmentRevocationReason"];
            };
        };
        responses: {
            /** @description 已撤銷。 */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getAdminSession: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 目前已驗證的 actor、有效授權及前端顯示用角色。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AdminSession"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    loginAdminSession: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LoginRequest"];
            };
        };
        responses: {
            /** @description 已建立平台管理 session。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    "Set-Cookie": components["headers"]["SessionCookie"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LoggedInSession"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    logoutAdminSession: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 已登出。 */
            204: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    "Set-Cookie": components["headers"]["ExpiredSessionCookie"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    loginAdminLDAP: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    username: string;
                    /** Format: password */
                    password: string;
                };
            };
        };
        responses: {
            /** @description 已建立 LDAP 管理會話。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    "Set-Cookie": components["headers"]["SessionCookie"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LoggedInSession"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            503: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listWorkspaces: {
        parameters: {
            query?: {
                /** @description 回傳 ID 及名稱投影。 */
                view?: components["parameters"]["MenuView"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 依授權範圍過濾。選單與唯讀角色只取得名稱及 ID。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Workspaces"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createWorkspace: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateWorkspaceRequest"];
            };
        };
        responses: {
            /** @description 已建立的 Workspace。 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Workspace"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getWorkspace: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Workspace。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Workspace"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateWorkspace: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["UpdateWorkspaceRequest"];
            };
        };
        responses: {
            /** @description 更新後的 Workspace。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Workspace"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listProjects: {
        parameters: {
            query?: {
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                /** @description 回傳 ID 及名稱投影。 */
                view?: components["parameters"]["MenuView"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 依授權過濾。選單只含 ID、Workspace ID、名稱及 Slug，唯讀清單另含 status。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Projects"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createProject: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateProjectRequest"];
            };
        };
        responses: {
            /** @description 已建立的 Project。 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Project"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getProject: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 含狀態的 Project。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Project"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateProject: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["UpdateProjectRequest"];
            };
        };
        responses: {
            /** @description 更新後的 Project。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Project"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listProjectAgentResources: {
        parameters: {
            query?: {
                kind?: components["parameters"]["AgentResourceKindFilter"];
                status?: components["parameters"]["AgentResourceStatusFilter"];
                /** @description 依 slug 或 name 搜尋，最多 128 個 UTF-8 位元組。 */
                q?: components["parameters"]["AgentResourceQuery"];
                limit?: components["parameters"]["AgentResourcePageLimit"];
                cursor?: components["parameters"]["AgentResourceCursor"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 依資源範圍查詢 Harness 與 Skill */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createProjectAgentResource: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateAgentResourceRequest"];
            };
        };
        responses: {
            /** @description 原子建立資源與初始草稿 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CreatedAgentResource"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            413: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getProjectAgentResource: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 查詢資源中繼資料 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResource"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    archiveProjectAgentResource: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourceLifecycleRequest"];
            };
        };
        responses: {
            /** @description 封存資源並保留既有引用 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResource"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getProjectAgentResourceDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 讀取開啟中的草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceDraft"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putProjectAgentResourceDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutAgentResourceDraftRequest"];
            };
        };
        responses: {
            /** @description 使用樂觀鎖新增或完整取代草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceDraft"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            413: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    approveProjectAgentResourceDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ReviewAgentResourceDraftRequest"];
            };
        };
        responses: {
            /** @description 以獨立具名管理者核准當版草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceReview"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putProjectAgentResourceAttachment: {
        parameters: {
            query: {
                expectedDraftVersion: components["parameters"]["AgentResourceExpectedDraftVersion"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
                sha256: components["parameters"]["AgentResourceAttachmentDigest"];
            };
            cookie?: never;
        };
        /** @description 原始附件，一檔最多 8,388,608 位元組。 */
        requestBody: {
            content: {
                "application/octet-stream": string;
            };
        };
        responses: {
            /** @description 附件已核對並綁定於目前草稿。 */
            204: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            413: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    preflightProjectAgentResourceDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourceDraftVersionRequest"];
            };
        };
        responses: {
            /** @description 預檢當前草稿版本 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourcePreflight"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    rejectProjectAgentResourceDraft: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ReviewAgentResourceDraftRequest"];
            };
        };
        responses: {
            /** @description 以獨立具名管理者駁回當版草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceReview"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    publishProjectAgentResource: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PublishAgentResourceRequest"];
            };
        };
        responses: {
            /** @description 從當前草稿發布不可變版本 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceVersion"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    applyProjectAgentResourceUpgrade: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourceUpgradeApplyRequest"];
            };
        };
        responses: {
            /** @description 依預覽與目標版號分別建立發布草稿 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceUpgradeApplyResult"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    previewProjectAgentResourceUpgrade: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourceUpgradePreviewRequest"];
            };
        };
        responses: {
            /** @description 預覽各發布目標的引用升級與阻擋原因 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceUpgradePreview"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getProjectAgentResourceUsage: {
        parameters: {
            query?: {
                revision?: components["parameters"]["AgentResourceUsageRevision"];
                limit?: components["parameters"]["AgentResourcePageLimit"];
                cursor?: components["parameters"]["AgentResourceCursor"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 查詢已發布配置中的固定引用 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceUsagePage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listProjectAgentResourceVersions: {
        parameters: {
            query?: {
                limit?: components["parameters"]["AgentResourcePageLimit"];
                beforeRevision?: components["parameters"]["AgentResourceBeforeRevision"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 依版號遞減查詢版本中繼資料 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceVersionPage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getProjectAgentResourceVersion: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
                revision: components["parameters"]["AgentResourceRevision"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 讀取固定版本與經授權的內容 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceVersion"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getProjectAgentResourceAttachment: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
                revision: components["parameters"]["AgentResourceRevision"];
                sha256: components["parameters"]["AgentResourceAttachmentDigest"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 在授權範圍內的原始附件位元組。 */
            200: {
                headers: {
                    "Content-Length"?: number;
                    "Cache-Control"?: "no-store";
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/octet-stream": string;
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    revokeProjectAgentResourceVersion: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                resourceId: components["parameters"]["AgentResourceId"];
                revision: components["parameters"]["AgentResourceRevision"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentResourceLifecycleRequest"];
            };
        };
        responses: {
            /** @description 緊急撤銷固定版本 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentResourceVersion"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getTaskBudget: {
        parameters: {
            query: {
                scope: "workspace" | "key" | "parent" | "child";
                subjectId: string;
                period: "day" | "month";
                currency: components["schemas"]["CostCurrency"];
                at?: string;
            };
            header?: never;
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 期間用量與現行門檻，金額為最小貨幣單位。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TaskBudgetReport"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putTaskBudget: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["TaskBudgetChange"];
            };
        };
        responses: {
            /** @description 期間用量與現行門檻，金額為最小貨幣單位。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TaskBudgetReport"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putCostBudget: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                currency: components["schemas"]["CostCurrency"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ProjectCostBudgetWrite"];
            };
        };
        responses: {
            /** @description 設定 Project 的週期預算。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProjectCostBudget"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    reconcileProjectModel: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ProjectModelReconciliationRequest"];
            };
        };
        responses: {
            /** @description 以原路由嘗試識別對帳。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProjectModelReconciliation"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    reconcileRemoteUsage: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    attemptId: string;
                    dispatchId: string;
                    usageCount: string;
                };
            };
        };
        responses: {
            /** @description 已確認遠端用量 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        /** @constant */
                        reconciliationState?: "resolved";
                    };
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listAccessClients: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 列出可完整管理的 Access Client */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AccessClientList"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putAccessClient: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                accessClient: components["schemas"]["AccessClientId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutAccessClient"];
            };
        };
        responses: {
            /** @description 建立或取代 Access Client 授權上限 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AccessClientResult"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listWorkspaceKeys: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 僅有 settings.read 時回傳遮罩摘要，id 僅供此回應辨識列，不可用於管理操作。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkspaceKeys"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    issueWorkspaceKey: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["IssueWorkspaceKeyRequest"];
            };
        };
        responses: {
            /** @description 核發 Key。負責人、所屬團隊與環境必填。 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedWorkspaceKey"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getWorkspaceKey: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace API Key 譜系 ID，輪替後不變。 */
                lineage: components["parameters"]["Lineage"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 查詢譜系目前的遮罩與專案授權 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkspaceKey"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateGovernedWorkspaceKey: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace API Key 譜系 ID，輪替後不變。 */
                lineage: components["parameters"]["Lineage"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["GovernanceUpdateKeyRequest"];
            };
        };
        responses: {
            /** @description 修改 Key 中繼資料及已啟用的限額 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkspaceKey"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    claimWorkspaceKeyOwnership: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace API Key 譜系 ID，輪替後不變。 */
                lineage: components["parameters"]["Lineage"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["GovernanceClaimKeyRequest"];
            };
        };
        responses: {
            /** @description 接手待交接的 Key */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkspaceKey"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putConsumerKeyCostAlert: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                /** @description Workspace API Key 譜系 ID，輪替後不變。 */
                lineage: components["parameters"]["Lineage"];
                currency: components["parameters"]["ConsumerCostCurrency"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["GovernanceCostAlert"];
            };
        };
        responses: {
            /** @description 設定譜系的成本警示門檻 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["GovernanceCostAlert"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    deleteConsumerKeyCostAlert: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
                /** @description Workspace API Key 譜系 ID，輪替後不變。 */
                lineage: components["parameters"]["Lineage"];
                currency: components["parameters"]["ConsumerCostCurrency"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 移除譜系的成本警示門檻 */
            204: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    resumeWorkspaceKey: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace API Key 譜系 ID，輪替後不變。 */
                lineage: components["parameters"]["Lineage"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["KeyReasonRequest"];
            };
        };
        responses: {
            /** @description 恢復 Key */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkspaceKey"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    rotateWorkspaceKey: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace API Key 譜系 ID，輪替後不變。 */
                lineage: components["parameters"]["Lineage"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["GovernanceRotateKeyRequest"];
            };
        };
        responses: {
            /** @description 核發同譜系的新 Key 並保留重疊期。 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedWorkspaceKey"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    suspendWorkspaceKey: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace API Key 譜系 ID，輪替後不變。 */
                lineage: components["parameters"]["Lineage"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["KeyReasonRequest"];
            };
        };
        responses: {
            /** @description 暫停 Key */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkspaceKey"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getProjectReleaseGovernance: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 讀取 Project 配置治理。 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseGovernance"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putProjectReleaseGovernance: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutReleaseGovernanceRequest"];
            };
        };
        responses: {
            /** @description 設定 Project 配置治理。 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseGovernance"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putConsumerProjectStatus: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace 內的 Project ID。 */
                projectId: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ProjectStatusRequest"];
            };
        };
        responses: {
            /** @description 封存 Project，停用與啟用須經雙人覆核 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Project"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putWorkspaceStatus: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["WorkspaceStatusRequest"];
            };
        };
        responses: {
            /** @description 更新後的 Workspace。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Workspace"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    revokeWorkspaceKey: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description Workspace API Key 譜系 ID，輪替後不變。 */
                lineage: components["parameters"]["Lineage"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RevokeKeyRequest"];
            };
        };
        responses: {
            /** @description 永久撤銷整個譜系 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkspaceKey"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            500: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    loginOAuth: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    code: string;
                    /** Format: uri */
                    redirectUri: string;
                    state: string;
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    "Set-Cookie": components["headers"]["SessionCookie"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LoggedInSession"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    revokeAllClientKeys: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                accessClient: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    reason: string;
                };
            };
        };
        responses: {
            /** @description Completed */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listEventSubscriptions: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ConsumerEventSubscription"][];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listRemoteAgents: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RemoteAgent"][];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createRemoteAgent: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RemoteAgentDraft"];
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RemoteAgent"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getRemoteAgent: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
                agentId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RemoteAgent"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateRemoteAgent: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
                agentId: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    expectedRevision: number;
                    draft: components["schemas"]["RemoteAgentDraft"];
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RemoteAgent"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listManagedAgents: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ManagedAgent"][];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createManagedAgent: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ManagedAgentDraft"];
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ManagedAgent"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getManagedAgent: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
                agentId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ManagedAgent"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateManagedAgent: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
                agentId: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    expectedRevision: number;
                    draft: components["schemas"]["ManagedAgentDraft"];
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ManagedAgent"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listAgentGroups: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentGroup"][];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createAgentGroup: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AgentGroupDraft"];
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentGroup"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getAgentGroup: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
                groupId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentGroup"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateAgentGroup: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
                groupId: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    expectedRevision: number;
                    draft: components["schemas"]["AgentGroupDraft"];
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AgentGroup"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listReleaseReviews: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseReview"][];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    requestReleaseReview: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ReviewRequest"];
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseReview"];
                };
            };
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    approveReleaseReview: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
                reviewId: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    reason: string;
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseReview"];
                };
            };
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    rejectReleaseReview: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
                reviewId: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    reason: string;
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseReview"];
                };
            };
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
}
