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
    "/v1/admin/costs": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 查詢授權範圍的成本、用量與預算
         * @description 依有效的工作區與專案授權過濾明細與彙總。預設取 UTC 當月。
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
    "/v1/admin/event-deliveries/{id}/redeliver": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 將事件重新排入投遞
         * @description 沿用原事件 ID 重新投遞，並重新計算 24 小時的重試期限。訂閱停用時回 409。
         */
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
        /**
         * 列出事件投遞紀錄
         * @description 由新到舊列出最近 200 筆。只限管理範圍內的訂閱。訂閱 ID 在多個 Project 重複時回 409。
         */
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
        /**
         * 輪替事件訂閱的簽章金鑰
         * @description 回傳新的簽章金鑰一次。24 小時內的投遞同時附上新、舊金鑰的簽章。訂閱 ID 在多個 Project 重複時回 409。
         */
        post: operations["rotateConsumerEventSecret"];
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
         * @description 同源瀏覽器以部署時設定的管理 token 登入。登入失敗次數過多時回 429，Retry-After 為可再試的秒數。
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
         * @description 以企業目錄驗證使用者，限同源管理台。登入失敗次數過多時回 429，Retry-After 為可再試的秒數。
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
        /**
         * 列出可存取的 Workspace
         * @description 管理角色可看到已封存的 Workspace。view=menu 只列使用中的 Workspace。
         */
        get: operations["listWorkspaces"];
        put?: never;
        /**
         * 建立 Workspace
         * @description 只有 superadmin 可建立，建立者成為新 Workspace 的 superadmin。Workspace ID 重複回 409 invalidState。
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
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/usage": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 查詢掛載這個資源的 Agent
         * @description 列出目前設定或已發布版本中掛載這個資源的 Agent。
         */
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
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/agent-resources/{resourceId}/versions/{revision}/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 永久停用已發布的版本
         * @description 無法復原。掛載這個版本的 Agent 不再開始新的執行，已開始的執行會繼續。同一版本重複撤銷會回傳原本的結果。
         */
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
         * @description 只有該 Workspace 的 superadmin 可執行。封存前須先封存所有 Project，否則回 409。封存期間，該 Workspace 的 Key 無法使用。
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
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出專案的上游 Agent */
        get: operations["listUpstreamAgents"];
        put?: never;
        /**
         * 建立上游 Agent（Direct 或 Outbound）草稿
         * @description 建立停用的上游 Agent 與未發布版本；正式發布須經雙人覆核。
         */
        post: operations["createUpstreamAgent"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/probe": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 即時探測遠端 Direct Agent 的 AgentCard */
        post: operations["probeUpstreamAgentCard"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 取得上游 Agent 詳細資料 */
        get: operations["getUpstreamAgent"];
        /**
         * 更新上游 Agent 設定
         * @description 更新設定；傳入 credential 為空字串或 null 時顯式清除既有憑證。
         */
        put: operations["updateUpstreamAgent"];
        post?: never;
        /** 刪除未被引用的上游 Agent */
        delete: operations["deleteUpstreamAgent"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}/credentials": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出上游 Outbound Agent 憑證中繼資料 */
        get: operations["listUpstreamAgentCredentials"];
        put?: never;
        /** 核發上游 Outbound Agent 憑證 */
        post: operations["issueUpstreamAgentCredential"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}/credentials/{credentialId}/rotate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** 輪替上游 Outbound Agent 憑證 */
        post: operations["rotateUpstreamAgentCredential"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents/{agentId}/credentials/{credentialId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /** 立即撤銷上游 Outbound Agent 憑證 */
        delete: operations["revokeUpstreamAgentCredential"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/upstream/outbound/connect": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Outbound Agent 建立 WebSocket 反向連線 */
        get: operations["connectOutboundAgent"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/upstream/outbound/poll": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Outbound Agent HTTP Long-Poll 領取下一個通道 Frame */
        post: operations["pollOutboundAgent"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/upstream/outbound/send": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Outbound Agent 上報通道 Frame（register、heartbeat、a2a.event、a2a.response、dispatch.roster、execution.claim、execution.stop） */
        post: operations["sendOutboundFrame"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/members": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 列出工作區成員 */
        get: operations["listWorkspaceMembers"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/workspaces/{workspaceId}/members/{userId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * 加入成員或調整角色
         * @description 不能調整自己的角色，也不能移除或停用最後一位可登入的 superadmin。只有 superadmin 能授予或變更 superadmin。
         */
        put: operations["putWorkspaceMember"];
        post?: never;
        /**
         * 移除成員
         * @description 同時移除這個工作區內的專案角色。不能調整自己的角色，也不能移除或停用最後一位可登入的 superadmin。只有 superadmin 能授予或變更 superadmin。
         */
        delete: operations["deleteWorkspaceMember"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/users": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 列出管理者帳號
         * @description 只有 superadmin 可使用。
         */
        get: operations["listAdminUsers"];
        put?: never;
        /**
         * 建立管理者帳號
         * @description 只有 superadmin 可使用。建立後還要加入工作區才能登入。
         */
        post: operations["createAdminUser"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/users/{userId}": {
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
        /**
         * 更新管理者帳號
         * @description 只有 superadmin 可使用。不能停用自己，也不能停用最後一位可登入的 superadmin。
         */
        patch: operations["updateAdminUser"];
        trace?: never;
    };
    "/v1/admin/monitoring/live": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 查詢即時槽位、佇列與執行中任務 */
        get: operations["getMonitoringLive"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/monitoring/summary": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 比較整體與各組的當期和前期指標
         * @description 依授權範圍篩選後查詢，預設近 24 小時。
         */
        get: operations["getMonitoringSummary"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/monitoring/series": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 依時間與分組查詢趨勢及容量分布
         * @description 依授權範圍篩選後查詢，預設近 24 小時。
         */
        get: operations["getMonitoringSeries"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/monitoring/tasks": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 按任務或個別嘗試查詢歷程
         * @description 依授權範圍篩選後查詢，預設近 24 小時。
         */
        get: operations["listMonitoringTasks"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/monitoring/tasks/{taskId}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** 查詢授權內的任務樹、派工與時間軸 */
        get: operations["getMonitoringTask"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/monitoring/insights": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * 列出異常依據與可查閱的相關任務
         * @description 依授權範圍篩選後查詢，預設近 24 小時。
         */
        get: operations["listMonitoringInsights"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/monitoring/exports": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * 匯出監控報表
         * @description 依相同查詢條件匯出，預設近 24 小時。下載前重新授權並稽核，排除任務內容與敏感資料。
         */
        post: operations["exportMonitoring"];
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
        /** @enum {string} */
        MonitoringOutcome: "success" | "failure" | "execution_timeout" | "attributed_offline" | "cancelled" | "gateway_error" | "awaiting_input" | "queue_timeout" | "unknown";
        MonitoringWindow: {
            /** Format: date-time */
            start: string;
            /** Format: date-time */
            end: string;
        };
        MonitoringTaskKey: {
            workspaceId: string;
            projectId: string;
            taskId: string;
        };
        MonitoringAgentKey: {
            workspaceId: string;
            sourceProjectId: string;
            agentId: string;
        };
        MonitoringTaskFact: {
            workspaceId: string;
            projectId: string;
            taskId: string;
            parentTaskId?: string;
            sourceProjectId: string;
            target: string;
            revision: string;
            groupId?: string;
            /** Format: date-time */
            acceptedAt: string;
            /** Format: date-time */
            completedAt: string;
            outcome: components["schemas"]["MonitoringOutcome"];
            queueMs: number | null;
            /** Format: date-time */
            queuedAt: string;
            /** Format: date-time */
            deadline: string;
        };
        MonitoringVersions: {
            agent: string;
            skill: string;
            harness: string;
        };
        MonitoringAttemptFact: {
            workspaceId: string;
            projectId: string;
            taskId: string;
            attemptId: string;
            agent: components["schemas"]["MonitoringAgentKey"];
            versions: components["schemas"]["MonitoringVersions"];
            /** Format: date-time */
            dispatchedAt: string;
            /** Format: date-time */
            startedAt: string;
            /** Format: date-time */
            endedAt: string;
            outcome: components["schemas"]["MonitoringOutcome"];
            reason?: string;
            first: boolean;
            retry: boolean;
            reassigned: boolean;
        };
        MonitoringRate: {
            numerator: number;
            denominator: number;
            /** @description 分子除以分母，分母為零時回傳 null。 */
            value: number | null;
        };
        MonitoringDistribution: {
            coverage: components["schemas"]["MonitoringRate"];
            totalMs: number;
            averageMs: number | null;
            p50Ms: number | null;
            p95Ms: number | null;
            p99Ms: number | null;
        };
        MonitoringResults: {
            success: components["schemas"]["MonitoringRate"];
            failure: components["schemas"]["MonitoringRate"];
            coverage: components["schemas"]["MonitoringRate"];
            outcomes: {
                [key: string]: number;
            };
        };
        MonitoringCapacity: {
            observations: number;
            missingReason?: string;
            slotSeconds: number;
            occupiedSlotSeconds: number;
            busyRate: number | null;
            peakConcurrency: number;
            averageIdleSeconds: number | null;
            saturatedSeconds: number;
            saturationPeriods: number;
            longestHighLoadSeconds: number;
        };
        /** @description 外部呼叫與委派依受理時間，嘗試依派工時間。服務與目標結果、響應與排隊依任務完成時間，Agent 結果與耗時依嘗試結束時間。容量按區間分攤。 */
        MonitoringSummary: {
            timeZone: string;
            window: components["schemas"]["MonitoringWindow"];
            externalCalls: number;
            delegations: number;
            attempts: number;
            completed: number;
            completedPerHour: number;
            service: components["schemas"]["MonitoringResults"];
            target: components["schemas"]["MonitoringResults"];
            agent: components["schemas"]["MonitoringResults"];
            retryRate: components["schemas"]["MonitoringRate"];
            reassignmentRate: components["schemas"]["MonitoringRate"];
            firstSuccessRate: components["schemas"]["MonitoringRate"];
            response: components["schemas"]["MonitoringDistribution"];
            queue: components["schemas"]["MonitoringDistribution"];
            attemptDuration: components["schemas"]["MonitoringDistribution"];
            failureReasons: {
                [key: string]: number;
            };
            consecutiveFailures: number;
            capacity: components["schemas"]["MonitoringCapacity"];
            completeSince?: {
                [key: string]: string;
            };
            /** Format: date-time */
            updatedAt: string;
        };
        MonitoringSnapshot: {
            agent: components["schemas"]["MonitoringAgentKey"];
            connected: boolean;
            dispatchable: boolean;
            slots: number;
            occupied: number;
            utilization: number | null;
        };
        MonitoringLive: {
            /** Format: date-time */
            at: string;
            agents: components["schemas"]["MonitoringSnapshot"][];
            queued: number;
            longestWaitSeconds: number;
            timeoutRisk: components["schemas"]["MonitoringTaskKey"][];
            dispatched: components["schemas"]["MonitoringAttemptFact"][];
            running: components["schemas"]["MonitoringAttemptFact"][];
            activeTasks: components["schemas"]["MonitoringTaskFact"][];
            /** @description 依序提供最近 5、15、60 分鐘的統計。 */
            recent: components["schemas"]["MonitoringSummary"][];
        };
        MonitoringInsight: {
            code: string;
            severity: string;
            metric: string;
            window: components["schemas"]["MonitoringWindow"];
            samples: number;
            value: number;
            threshold: number;
            baseline?: components["schemas"]["MonitoringWindow"];
            tasks: components["schemas"]["MonitoringTaskKey"][];
        };
        MonitoringHeatCell: {
            weekday?: number;
            hour: number;
            completed: number;
            hours: number;
            busyRate: number | null;
        };
        /** @description 跨統計單位或時間依據時，對應欄位使用 mixed。 */
        MonitoringMeta: {
            /** @description 實際套用的授權範圍與篩選條件。 */
            scope: {
                [key: string]: string;
            };
            /** @description 工作區時區，預設 Asia/Taipei。 */
            timezone: string;
            window: components["schemas"]["MonitoringWindow"];
            unit: string;
            timeBasis: string;
            /** Format: date-time */
            updatedAt: string;
            completeSince?: {
                [key: string]: string;
            };
            missingReason?: string;
        };
        MonitoringRow: {
            key: string;
            name: string;
            current: components["schemas"]["MonitoringSummary"];
            previous: components["schemas"]["MonitoringSummary"];
            workspaceId?: string;
            projectId?: string;
            sourceProjectId?: string;
            agentId?: string;
            groupId?: string;
            target?: string;
        };
        /** @description 以嘗試為單位時，每列只列出該次嘗試，保留任務最終結果。 */
        MonitoringTaskRecord: {
            task: components["schemas"]["MonitoringTaskFact"];
            attempts: components["schemas"]["MonitoringAttemptFact"][];
        };
        MonitoringEvent: {
            /** Format: date-time */
            at: string;
            kind: string;
            attemptId?: string;
            reason?: string;
        };
        MonitoringExportRequest: {
            /** @enum {string} */
            report: "agents" | "projects" | "series" | "tasks" | "failureReasons";
        };
        MonitoringLiveResponse: {
            meta: components["schemas"]["MonitoringMeta"];
            live: components["schemas"]["MonitoringLive"];
        };
        MonitoringSummaryResponse: {
            meta: components["schemas"]["MonitoringMeta"];
            current: components["schemas"]["MonitoringSummary"];
            previous: components["schemas"]["MonitoringSummary"];
            rows: components["schemas"]["MonitoringRow"][];
            breakdowns?: components["schemas"]["MonitoringBreakdown"][];
        };
        MonitoringSeriesResponse: {
            meta: components["schemas"]["MonitoringMeta"];
            rows: components["schemas"]["MonitoringRow"][];
            daily?: components["schemas"]["MonitoringHeatCell"][];
            weekly?: components["schemas"]["MonitoringHeatCell"][];
            breakdowns?: components["schemas"]["MonitoringBreakdown"][];
        };
        MonitoringTaskPage: {
            meta: components["schemas"]["MonitoringMeta"];
            items: components["schemas"]["MonitoringTaskRecord"][];
            nextCursor?: string;
        };
        MonitoringTaskDetail: {
            meta: components["schemas"]["MonitoringMeta"];
            task: components["schemas"]["MonitoringTaskFact"];
            attempts: components["schemas"]["MonitoringAttemptFact"][];
            parent?: components["schemas"]["MonitoringTaskKey"];
            children: components["schemas"]["MonitoringTaskKey"][];
            timeline: components["schemas"]["MonitoringEvent"][];
        };
        MonitoringInsightsResponse: {
            meta: components["schemas"]["MonitoringMeta"];
            items: components["schemas"]["MonitoringInsight"][];
        };
        MonitoringExportResponse: {
            meta: components["schemas"]["MonitoringMeta"];
            fileName: string;
            /** @description UTF-8 CSV 原文，解碼 JSON 後直接下載。 */
            csv: string;
        };
        MonitoringBreakdown: {
            agent: components["schemas"]["MonitoringAgentKey"];
            projectId?: string;
            target?: string;
            revision?: string;
            versions: components["schemas"]["MonitoringVersions"];
            current: components["schemas"]["MonitoringSummary"];
            previous: components["schemas"]["MonitoringSummary"];
        };
        PublishedAgentPage: {
            items: components["schemas"]["PublishedAgent"][];
            /** @description 還有下一頁時提供。目前一次回傳全部。 */
            nextCursor?: string;
        };
        /** @description 一個可呼叫的發布目標。消費端須忽略不認得的欄位與列舉值。 */
        PublishedAgent: {
            /** @description 呼叫時使用的別名。 */
            alias: string;
            /**
             * @description `managed` 為 Outbound Agent，`remote` 為直連 Agent，`group` 為 Agent 群組。
             * @enum {string}
             */
            kind: "managed" | "remote" | "group";
            /**
             * @description `paused` 時暫停接受新任務。
             * @enum {string}
             */
            status: "available" | "paused";
            /**
             * Format: uri
             * @description 已簽章的 Agent Card。
             */
            cardUrl: string;
            /**
             * Format: uri
             * @description A2A HTTP+JSON 介面的基底網址，後面接 `/v1/message:send` 等路徑。
             */
            a2aHttpUrl: string;
            /**
             * Format: uri
             * @description A2A JSON-RPC 2.0 端點。
             */
            a2aJsonRpcUrl: string;
            /**
             * Format: uri
             * @description 專案的 MCP 端點，同一專案的目標共用。
             */
            mcpUrl: string;
            /** @description 輸入資料的 JSON Schema。沒有設定時為 null。 */
            businessContractSchema: Record<string, never> | boolean | null;
            /** @description 這個 Agent 使用的 Skill 與 Harness。群組列出所有成員的聯集。 */
            resources: {
                /** @enum {string} */
                kind: "skill" | "harness";
                slug: string;
                name: components["schemas"]["Label"];
                revision: components["schemas"]["PositiveInteger"];
            }[];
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
            /** @description 原因代碼，供用戶端選擇譯文。意義不變，之後會新增。遇到不認得或沒有代碼時顯示 detail。 */
            code?: string;
            /** @description detail 用到的值，鍵為 x-messages 中大括號內的名稱。 */
            params?: {
                [key: string]: string | number | string[];
            };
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
        TenantProjectId: string;
        TenantRevision: number;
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
        /** @description 由服務端產生的分頁游標，請原樣傳回。 */
        TaskCursor: string;
        AgentResourcePage: {
            resources: components["schemas"]["AgentResource"][];
            nextCursor?: components["schemas"]["TaskCursor"];
        };
        AgentResource: {
            resourceId: components["schemas"]["Identifier"];
            projectId: components["schemas"]["Identifier"];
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
        } & unknown;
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
            kind: "human" | "consumer" | "system";
            id: components["schemas"]["Identifier"];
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
        };
        /** Format: int64 */
        PositiveInteger: number;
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
        /** Format: int64 */
        NonNegativeInteger: number;
        PublishAgentResourceRequest: {
            /** Format: int64 */
            expectedDraftVersion: number;
            idempotencyKey: components["schemas"]["Identifier"];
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
            revocation?: components["schemas"]["AgentResourceLifecycleRecord"];
        };
        AgentResourceUsagePage: {
            items: components["schemas"]["AgentResourceUsage"][];
        };
        AgentResourceUsage: {
            agentId: components["schemas"]["Identifier"];
            alias: string;
            agentName: string;
            /** @description 掛載的資源版本。 */
            revision: components["schemas"]["PositiveInteger"];
            /** @description 是 Agent 目前編輯中的設定。 */
            current: boolean;
            /** @description 用戶端目前使用的版本。 */
            serving: boolean;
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
            id: components["schemas"]["Identifier"];
            /** @description 操作對象。發布與覆核事件為目標的發布別名。 */
            subject: string;
            /** @description 變更後的主要設定，欄位依 action 而異。不含憑證、Token 或密鑰。 */
            details?: {
                [key: string]: unknown;
            };
            at: components["schemas"]["Timestamp"];
            /** @description 操作名稱。日後可能新增其他值。 */
            action: string;
            outcome: string;
            projectId?: components["schemas"]["Identifier"];
            workspaceId: components["schemas"]["Identifier"];
            actor: components["schemas"]["AdminActor"];
        };
        CostCurrency: string;
        AdminCostPage: {
            entries: components["schemas"]["AdminCostEntry"][];
            totals: components["schemas"]["AdminCostTotal"][];
            budgets: components["schemas"]["AdminCostBudgetAlert"][];
            from: components["schemas"]["Timestamp"];
            before: components["schemas"]["Timestamp"];
            nextOffset?: number;
        };
        /** @description Agent 回報的一筆用量。 */
        AdminCostEntry: {
            at: components["schemas"]["Timestamp"];
            workspaceId: components["schemas"]["Identifier"];
            projectId: components["schemas"]["Identifier"];
            taskId: components["schemas"]["Identifier"];
            attemptId?: components["schemas"]["Identifier"];
            agentId?: components["schemas"]["Identifier"];
            currency: components["schemas"]["CostCurrency"];
            inputTokens: components["schemas"]["CostUnsigned"];
            outputTokens: components["schemas"]["CostUnsigned"];
            estimatedCostMicros: components["schemas"]["CostUnsigned"];
        };
        /** @description 精確的非負十進位整數。名稱以 Micros 結尾的金額，單位為幣別一單位的百萬分之一，例如 USD 的 12500 為 0.0125 美元，與 Agent 回報的 estimatedCost 同一基準。 */
        CostUnsigned: string;
        AdminCostTotal: {
            currency: components["schemas"]["CostCurrency"];
            entryCount: components["schemas"]["NonNegativeInteger"];
            inputTokens: components["schemas"]["CostUnsigned"];
            outputTokens: components["schemas"]["CostUnsigned"];
            estimatedCostMicros: components["schemas"]["CostUnsigned"];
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
        ConsumerEventDelivery: {
            id: components["schemas"]["Identifier"];
            eventId: components["schemas"]["Identifier"];
            /** @enum {string} */
            status: "pending" | "delivered" | "dead";
            attempts: components["schemas"]["NonNegativeInteger"];
            /** @description 最近一次收到的 HTTP 狀態。尚未收到回應時為 null。 */
            lastStatus: number | null;
            nextAttemptAt: components["schemas"]["NullableTimestamp"];
        };
        /** Format: date-time */
        NullableTimestamp: string | null;
        PutConsumerEventSubscription: {
            /**
             * Format: uri
             * @description 必須使用 HTTPS，不能指向內部網路。
             */
            url: string;
            eventTypes: components["schemas"]["ConsumerEventType"][];
            workspaceId: components["schemas"]["Identifier"];
            projectId: components["schemas"]["Identifier"];
            enabled: boolean;
        };
        /**
         * @description 日後可能新增其他類型，只會送給有訂閱的接收端。
         * @enum {string}
         */
        ConsumerEventType: "task.updated" | "publication.changed";
        ConsumerEventSubscription: {
            id: components["schemas"]["Identifier"];
            /**
             * Format: uri
             * @description 必須使用 HTTPS，不能指向內部網路。
             */
            url: string;
            eventTypes: components["schemas"]["ConsumerEventType"][];
            workspaceId: components["schemas"]["Identifier"];
            projectId: components["schemas"]["Identifier"];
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
        CredentialLifetime: {
            /** @description 指定未來時間。省略或 null 時由核發起算 365 天。 */
            expiresAt?: components["schemas"]["NullableTimestamp"];
        };
        LoginRequest: {
            /** @description 部署時設定的管理 token。 */
            adminToken: string;
            /** @description 登入原因，選填，記入稽核。 */
            reason?: string;
        };
        LoggedInSession: components["schemas"]["AdminSession"];
        AdminSession: {
            actor: components["schemas"]["AdminActor"];
            assignments: components["schemas"]["RoleAssignment"][];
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
            limits: components["schemas"]["ProjectLimits"];
            /**
             * @default active
             * @enum {string}
             */
            status: "active" | "suspended" | "archived";
            statusChangedAt: components["schemas"]["NullableTimestamp"];
            createdAt: components["schemas"]["Timestamp"];
            slug: components["schemas"]["ProjectSlug"];
            revision: number;
        };
        /** @description 由 Gateway 產生且不可變更。 */
        CanonicalProjectId: string;
        ProjectLimits: {
            /**
             * Format: int64
             * @description 同時執行的任務上限。零代表不限。
             */
            maxConcurrency: number;
            /**
             * Format: int64
             * @description 每秒請求數上限。零代表不限。
             */
            rateLimitRps: number;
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
            limits?: components["schemas"]["ProjectLimitsInput"] | null;
            slug?: components["schemas"]["ProjectSlug"];
        };
        /** @description 建立時省略或為 null 代表不限，更新時代表沿用既有值。 */
        ProjectLimitsInput: {
            /**
             * Format: int64
             * @description 同時執行的任務上限。零代表不限。
             */
            maxConcurrency?: number | null;
            /**
             * Format: int64
             * @description 每秒請求數上限。零代表不限。
             */
            rateLimitRps?: number | null;
        };
        UpdateProjectRequest: {
            /** @description 省略或為 null 時沿用既有名稱。 */
            name?: components["schemas"]["Label"] | null;
            slug?: components["schemas"]["ProjectSlug"];
            limits?: components["schemas"]["ProjectLimitsInput"] | null;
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
            limitMicros: string;
            /** Format: int64 */
            version: number;
            settledMicros: string;
            reservedMicros: string;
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
            /** @description 十進位字串，範圍為 0 至 9223372036854775807，單位為幣別一單位的百萬分之一。 */
            limitMicros: string;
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
            actions: ("discover" | "invoke" | "read" | "resume" | "cancel")[];
            /** @description 限 Project 內的發布別名，或單一 * 代表全部。 */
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
            items: components["schemas"]["WorkspaceKey"][];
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
        IssueWorkspaceKeyRequest: {
            name: components["schemas"]["Label"];
            expiresAt?: components["schemas"]["NullableTimestamp"];
            /** @enum {string} */
            environment: "prod" | "non_prod";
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
        AgentGroup: {
            id: string;
            revision: number;
            enabled: boolean;
            /** @description 用戶端目前能否以別名呼叫。需經雙人覆核，與 enabled（是否接受派工）分開。 */
            published: boolean;
            /** @description 用戶端目前使用的版本，可能早於 revision。送審啟用或停用時指定這個版本。 */
            publicationRevision: components["schemas"]["PositiveInteger"];
            /** @description 可以送審發布的版本，送審發布時指定這個版本。核准前，用戶端仍使用 publicationRevision。目前內容已核准時省略。 */
            publishableRevision?: components["schemas"]["PositiveInteger"];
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
            requestedAt: components["schemas"]["Timestamp"];
            reviewedBy?: string;
            reviewedAt?: components["schemas"]["Timestamp"];
            /** @description 覆核人核准或退回時填寫的原因。 */
            decisionReason?: string;
            /** @description 核准後各成員 Agent 掛載的 Skill 與 Harness，與目前發布的版本對照。只在待審時提供，並只列出有掛載的成員。 */
            mounts?: components["schemas"]["MountChange"][];
        };
        ReviewRequest: {
            /** @enum {string} */
            targetType: "upstreamAgent" | "group" | "project";
            targetId: string;
            revision: number;
            /** @enum {string} */
            action: "publish" | "enable" | "disable";
            reason: string;
        };
        /** @enum {string} */
        UpstreamConnectionMode: "direct" | "outbound";
        /** @enum {string} */
        UpstreamAgentRole: "manager" | "worker";
        /** @enum {string} */
        UpstreamAuthType: "none" | "bearer" | "api_key_header" | "oauth2_client_credentials";
        UpstreamAuthConfig: {
            headerName?: string;
            /** Format: uri */
            tokenUrl?: string;
            clientId?: string;
            scopes?: string[];
        };
        UpstreamCrewMember: {
            name: string;
            skills: string[];
            modelProfile?: string | null;
            maxSlots: number;
            availableSlots: number;
        };
        UpstreamRuntimeMeta: {
            role?: components["schemas"]["UpstreamAgentRole"];
            modelProfile?: string | null;
            skills?: string[];
            maxSlots?: number;
            availableSlots?: number;
            crew?: components["schemas"]["UpstreamCrewMember"][];
        } & {
            [key: string]: unknown;
        };
        /** @description 直連 Agent 目前公布的 Agent Card 與已核准版本的比對結果。只供察看，不影響派工。未發布、沒有 Card 網址或尚未比對時省略。 */
        UpstreamCardCheck: {
            /**
             * @description matched 為一致，drifted 為內容不同，failed 為無法取得。曾發現不同但最近一次無法取得時，仍為 drifted 並附上 error。
             * @enum {string}
             */
            status: "matched" | "drifted" | "failed";
            /** @description 比對所用的已核准版本。 */
            revision: components["schemas"]["PositiveInteger"];
            checkedAt: components["schemas"]["Timestamp"];
            /** @description 內容不同的 Card 頂層欄位。 */
            changes: string[];
            /**
             * @description 最近一次無法取得 Card 的原因。
             * @enum {string}
             */
            error?: "unreachable" | "unauthorized" | "http_status" | "invalid_card" | "credential_unavailable" | "blocked_by_allowlist";
        };
        UpstreamAgentSummary: {
            id: components["schemas"]["Identifier"];
            alias: string;
            name: string;
            connectionMode: components["schemas"]["UpstreamConnectionMode"];
            role: components["schemas"]["UpstreamAgentRole"];
            /** @enum {string} */
            status: "online" | "busy" | "offline";
            capacity: number;
            availableSlots: number;
            modelProfile?: string | null;
            lastSeenAt?: components["schemas"]["NullableTimestamp"];
            enabled: boolean;
            /** @description 用戶端目前能否以別名呼叫。需經雙人覆核，與 enabled（是否接受派工）分開。 */
            published: boolean;
            /** @description 用戶端目前使用的版本，可能早於 revision。送審啟用或停用時指定這個版本。 */
            publicationRevision: components["schemas"]["PositiveInteger"];
            /** @description 可以送審發布的版本，送審發布時指定這個版本。核准前，用戶端仍使用 publicationRevision。目前內容已核准時省略。 */
            publishableRevision?: components["schemas"]["PositiveInteger"];
            cardCheck?: components["schemas"]["UpstreamCardCheck"];
            revision: components["schemas"]["PositiveInteger"];
        };
        UpstreamAgentList: {
            items: components["schemas"]["UpstreamAgentSummary"][];
        };
        UpstreamAgentDetail: {
            id: components["schemas"]["Identifier"];
            alias: string;
            name: string;
            connectionMode: components["schemas"]["UpstreamConnectionMode"];
            role: components["schemas"]["UpstreamAgentRole"];
            /** @enum {string} */
            status: "online" | "busy" | "offline";
            capacity: number;
            availableSlots: number;
            modelProfile?: string | null;
            lastSeenAt?: components["schemas"]["NullableTimestamp"];
            enabled: boolean;
            /** @description 用戶端目前能否以別名呼叫。需經雙人覆核，與 enabled（是否接受派工）分開。 */
            published: boolean;
            /** @description 用戶端目前使用的版本，可能早於 revision。送審啟用或停用時指定這個版本。 */
            publicationRevision: components["schemas"]["PositiveInteger"];
            /** @description 可以送審發布的版本，送審發布時指定這個版本。核准前，用戶端仍使用 publicationRevision。目前內容已核准時省略。 */
            publishableRevision?: components["schemas"]["PositiveInteger"];
            cardCheck?: components["schemas"]["UpstreamCardCheck"];
            revision: components["schemas"]["PositiveInteger"];
            endpoint: string;
            /**
             * Format: uri
             * @description 讀取 Agent Card 的網址。Card 不是從網址讀取時省略。
             */
            cardUrl?: string;
            authType: components["schemas"]["UpstreamAuthType"];
            authConfig: components["schemas"]["UpstreamAuthConfig"];
            credentialConfigured: boolean;
            agentCard: {
                [key: string]: unknown;
            };
            runtimeMeta: components["schemas"]["UpstreamRuntimeMeta"];
            resources: components["schemas"]["AgentMount"][];
        };
        CreateUpstreamAgentRequest: {
            alias: string;
            name: string;
            connectionMode: components["schemas"]["UpstreamConnectionMode"];
            role: components["schemas"]["UpstreamAgentRole"];
            endpoint?: string;
            /** Format: uri */
            cardUrl?: string;
            authType?: components["schemas"]["UpstreamAuthType"];
            authConfig?: components["schemas"]["UpstreamAuthConfig"];
            credential?: string;
            capacity?: number;
            /** @default true */
            enabled?: boolean;
            /** @description 這個 Agent 掛載的 Skill 與 Harness，依陣列順序送出。版本須已發布且未撤銷，同一資源只能掛一個版本，全文合計不超過 262,144 bytes。直連 Agent 的 Agent Card 須宣告支援 resource-mount/v1。變更會產生新版本，核准後才生效。 */
            resources?: components["schemas"]["MountResource"][];
        };
        UpdateUpstreamAgentRequest: {
            name?: string;
            endpoint?: string;
            /**
             * Format: uri
             * @description 重新讀取這個網址的 Agent Card 並存成新版本，送審核准後用戶端才會使用。沒有提供 endpoint 時沿用目前的端點。Card 需要驗證時須一併提供 credential，不會使用已儲存的憑證。只適用直連 Agent。
             */
            cardUrl?: string;
            authType?: components["schemas"]["UpstreamAuthType"];
            authConfig?: components["schemas"]["UpstreamAuthConfig"];
            credential?: string | null;
            capacity?: number;
            enabled?: boolean | null;
            expectedRevision: components["schemas"]["PositiveInteger"];
            /** @description 這個 Agent 掛載的 Skill 與 Harness，依陣列順序送出。版本須已發布且未撤銷，同一資源只能掛一個版本，全文合計不超過 262,144 bytes。直連 Agent 的 Agent Card 須宣告支援 resource-mount/v1。變更會產生新版本，核准後才生效。提供時整份替換，省略時沿用。 */
            resources?: components["schemas"]["MountResource"][];
        };
        ProbeUpstreamAgentRequest: {
            /** Format: uri */
            cardUrl: string;
            authType?: components["schemas"]["UpstreamAuthType"];
            authConfig?: components["schemas"]["UpstreamAuthConfig"];
            credential?: string;
        };
        ProbeUpstreamAgentResponse: {
            valid: boolean;
            endpoint: string;
            agentCard: {
                [key: string]: unknown;
            };
            interfaces: string[];
            extensions: string[];
            error?: string | null;
        };
        UpstreamAgentCredential: {
            credentialId: components["schemas"]["Identifier"];
            expiresAt: components["schemas"]["Timestamp"];
            revokedAt: components["schemas"]["NullableTimestamp"];
            createdAt: components["schemas"]["Timestamp"];
        };
        UpstreamAgentCredentials: {
            items: components["schemas"]["UpstreamAgentCredential"][];
        };
        IssuedUpstreamAgentCredential: {
            credential: components["schemas"]["UpstreamAgentCredential"];
            token: string;
        };
        OutboundFrame: {
            /** @enum {string} */
            frameType: "register" | "heartbeat" | "a2a.request" | "a2a.event" | "a2a.response" | "dispatch.roster" | "execution.claim" | "execution.stop" | "ack" | "error";
            correlationId?: string;
            payload?: unknown;
        };
        /**
         * @description member 只在被指派的專案有權限。
         * @enum {string}
         */
        WorkspaceRole: "superadmin" | "workspace admin" | "audit" | "member";
        /** @enum {string} */
        ProjectRole: "project admin";
        /** @description 有 projectId 時為專案角色，否則為工作區角色。 */
        RoleAssignment: {
            workspaceId: components["schemas"]["Identifier"];
            projectId?: components["schemas"]["Identifier"];
            /** @enum {string} */
            role: "superadmin" | "workspace admin" | "audit" | "member" | "project admin";
        };
        ProjectMembership: {
            projectId: components["schemas"]["Identifier"];
            role: components["schemas"]["ProjectRole"];
        };
        WorkspaceMember: {
            userId: components["schemas"]["Identifier"];
            login: components["schemas"]["LoginName"];
            /** @description 停用的帳號無法登入，角色仍保留。 */
            enabled: boolean;
            role: components["schemas"]["WorkspaceRole"];
            projects: components["schemas"]["ProjectMembership"][];
        };
        WorkspaceMembers: {
            members: components["schemas"]["WorkspaceMember"][];
        };
        PutWorkspaceMember: {
            role: components["schemas"]["WorkspaceRole"];
            /** @description 整份替換專案角色。省略時沿用，空陣列代表全部移除。 */
            projects?: components["schemas"]["ProjectMembership"][];
        };
        AdminUser: {
            id: components["schemas"]["Identifier"];
            login: components["schemas"]["LoginName"];
            enabled: boolean;
            /** @description 公司目錄中的 DN。null 代表不能以公司帳號登入。 */
            directorySubject: string | null;
            createdAt: components["schemas"]["Timestamp"];
        };
        AdminUsers: {
            users: components["schemas"]["AdminUser"][];
        };
        CreateAdminUserRequest: {
            id: components["schemas"]["Identifier"];
            login: components["schemas"]["LoginName"];
            /** @description 公司目錄中的 DN。使用者以公司帳號登入時，依此對應到這個帳號。需已設定 LDAP。 */
            directorySubject?: string | null;
        };
        UpdateAdminUserRequest: {
            login?: components["schemas"]["LoginName"];
            /** @description 停用會立即結束這個帳號的所有登入。 */
            enabled?: boolean;
            /** @description 公司目錄中的 DN。省略時沿用，null 會移除對應。 */
            directorySubject?: string | null;
        };
        MountResource: {
            resourceId: components["schemas"]["Identifier"];
            revision: components["schemas"]["PositiveInteger"];
        };
        MountedResource: {
            resourceId: components["schemas"]["Identifier"];
            /** @enum {string} */
            kind: "skill" | "harness";
            slug: string;
            name: components["schemas"]["Label"];
            revision: components["schemas"]["PositiveInteger"];
        };
        AgentMount: {
            resourceId: components["schemas"]["Identifier"];
            /** @enum {string} */
            kind: "skill" | "harness";
            slug: string;
            name: components["schemas"]["Label"];
            revision: components["schemas"]["PositiveInteger"];
            sha256: string;
            latestRevision: components["schemas"]["PositiveInteger"];
            /**
             * @description revoked 代表這個版本已撤銷，Agent 換掉它之前不會再接到新的執行。
             * @enum {string}
             */
            status: "published" | "revoked";
            archived: boolean;
            lastAssignedAt: components["schemas"]["NullableTimestamp"];
            /** @description 這個 Agent 最近一次回報已載入這個版本的時間。 */
            lastConfirmedAt: components["schemas"]["NullableTimestamp"];
        };
        MountChange: {
            agentId: components["schemas"]["Identifier"];
            agentName: string;
            proposed: components["schemas"]["MountedResource"][];
            /** @description 用戶端目前使用的版本。尚未發布時為空陣列。 */
            current: components["schemas"]["MountedResource"][];
        };
        /** @description 登入名稱，全平台不可重複。 */
        LoginName: string;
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
        /** @description 登入失敗次數過多。 */
        LoginBlocked: {
            headers: {
                "Retry-After": components["headers"]["RetryAfter"];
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
        AgentResourceBeforeRevision: number;
        AgentResourceRevision: number;
        AgentResourceUsageRevision: number;
        /** @description 限制在指定 Workspace。 */
        AdminWorkspaceFilter: components["schemas"]["Identifier"];
        /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
        ProjectFilter: components["schemas"]["Identifier"];
        /** @description 每次查詢的上限。空值同省略。 */
        AuditLimit: number;
        /** @description 只列出由這個 Agent 執行的用量。 */
        AdminAgentFilter: components["schemas"]["Identifier"];
        /** @description RFC 3339 起點，包含邊界。 */
        AdminFrom: string;
        /** @description RFC 3339 終點，不包含邊界。 */
        AdminBefore: string;
        ConsumerEventID: components["schemas"]["Identifier"];
        /** @description 回傳 ID 及名稱投影。 */
        MenuView: "menu";
        /** @description Workspace ID。 */
        WorkspaceId: components["schemas"]["Identifier"];
        /** @description Workspace 內的 Project ID。 */
        ProjectId: components["schemas"]["CanonicalProjectId"];
        /** @description Workspace API Key 譜系 ID，輪替後不變。 */
        Lineage: components["schemas"]["Identifier"];
        /** @description 管理者帳號 ID。 */
        UserId: components["schemas"]["Identifier"];
        MonitoringSourceProjectId: components["schemas"]["Identifier"];
        MonitoringGroupId: components["schemas"]["Identifier"];
        MonitoringTarget: string;
        MonitoringAgentId: components["schemas"]["Identifier"];
        /** @description Agent 類型。 */
        MonitoringType: string;
        MonitoringAgentVersion: string;
        MonitoringSkillVersion: string;
        MonitoringHarnessVersion: string;
        /** @description 欄位名稱，前置 - 代表降冪。 */
        MonitoringSort: string;
        /** @description 與 previousBefore 成對指定，預設相鄰等長前期。 */
        MonitoringPreviousFrom: string;
        /** @description 前期終點，不含邊界。 */
        MonitoringPreviousBefore: string;
        MonitoringGroupBy: "project" | "target" | "agent" | "group" | "agentVersion" | "skillVersion" | "harnessVersion";
        MonitoringGranularity: "minute" | "hour" | "day";
        MonitoringTaskId: components["schemas"]["Identifier"];
        MonitoringAttemptId: components["schemas"]["Identifier"];
        MonitoringOutcome: components["schemas"]["MonitoringOutcome"];
        MonitoringReason: string;
        MonitoringUnit: "task" | "attempt";
        /** @description 任務預設 acceptedAt，嘗試預設 dispatchedAt。結果下鑽各用 completedAt、endedAt。 */
        MonitoringTimeBasis: "acceptedAt" | "completedAt" | "dispatchedAt" | "endedAt";
    };
    requestBodies: never;
    headers: {
        /** @description Gateway 回應禁止儲存在快取。 */
        CacheControl: "no-store";
        NoSniff: "nosniff";
        /** @description gateway_admin_session 的 Path 為公開部署前綴加 /v1/admin，具 HttpOnly 與 SameSite=Strict。請求使用 TLS 或管理 origin 設為 HTTPS 時加上 Secure。一般會話存續 28,800 秒，緊急會話存續 3,600 秒。 */
        SessionCookie: string;
        /** @description 以空值及 Max-Age=0 清除 gateway_admin_session。Path 為公開部署前綴加 /v1/admin，屬性與登入時相同。 */
        ExpiredSessionCookie: string;
        /** @description 可再試之前的秒數。 */
        RetryAfter: number;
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
            201: {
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
    listAuditEvents: {
        parameters: {
            query?: {
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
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
    listCosts: {
        parameters: {
            query?: {
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 只列出由這個 Agent 執行的用量。 */
                agentId?: components["parameters"]["AdminAgentFilter"];
                taskId?: components["schemas"]["Identifier"];
                currency?: components["schemas"]["CostCurrency"];
                /** @description RFC 3339 起點，包含邊界。 */
                from?: components["parameters"]["AdminFrom"];
                /** @description RFC 3339 終點，不包含邊界。 */
                before?: components["parameters"]["AdminBefore"];
                limit?: number;
                offset?: number;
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
            /** @description 逐筆明細、按幣別彙總及目前週期的預算。 */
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
            429: components["responses"]["LoginBlocked"];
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
            429: components["responses"]["LoginBlocked"];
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
            /** @description 專案。 */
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
    getProjectAgentResourceUsage: {
        parameters: {
            query?: {
                revision?: components["parameters"]["AgentResourceUsageRevision"];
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
            /** @description 掛載這個資源的 Agent。 */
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
            /** @description 已撤銷的版本。 */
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
            /** @description 期間用量與現行門檻。預算按 UTC 日或月自動換期，用量依任務受理時間歸期。 */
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
            /** @description 期間用量與現行門檻。預算按 UTC 日或月自動換期，用量依任務受理時間歸期。 */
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
                    "application/json": {
                        items: components["schemas"]["ConsumerEventSubscription"][];
                    };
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
                    "application/json": {
                        items: components["schemas"]["AgentGroup"][];
                    };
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
            201: {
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
                    "application/json": {
                        items: components["schemas"]["ReleaseReview"][];
                    };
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
            201: {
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
    listUpstreamAgents: {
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
            /** @description 上游 Agent 清單 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UpstreamAgentList"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createUpstreamAgent: {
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
                "application/json": components["schemas"]["CreateUpstreamAgentRequest"];
            };
        };
        responses: {
            /** @description 已建立的上游 Agent 詳細資料 */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UpstreamAgentDetail"];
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
    probeUpstreamAgentCard: {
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
                "application/json": components["schemas"]["ProbeUpstreamAgentRequest"];
            };
        };
        responses: {
            /** @description AgentCard 探測結果 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProbeUpstreamAgentResponse"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            502: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    getUpstreamAgent: {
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
            /** @description 上游 Agent 詳細資料 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UpstreamAgentDetail"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateUpstreamAgent: {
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
                "application/json": components["schemas"]["UpdateUpstreamAgentRequest"];
            };
        };
        responses: {
            /** @description 更新後的上游 Agent 詳細資料 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UpstreamAgentDetail"];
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
    deleteUpstreamAgent: {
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
            /** @description 已刪除 */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listUpstreamAgentCredentials: {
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
            /** @description 憑證清單（不含明文 Token） */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UpstreamAgentCredentials"];
                };
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    issueUpstreamAgentCredential: {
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
        requestBody?: {
            content: {
                "application/json": components["schemas"]["CredentialLifetime"];
            };
        };
        responses: {
            /** @description 新核發憑證與一次性明文 Token */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedUpstreamAgentCredential"];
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
    rotateUpstreamAgentCredential: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
                agentId: string;
                credentialId: string;
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["CredentialLifetime"];
            };
        };
        responses: {
            /** @description 新憑證與一次性明文 Token */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedUpstreamAgentCredential"];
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
    revokeUpstreamAgentCredential: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workspaceId: string;
                projectId: string;
                agentId: string;
                credentialId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 已撤銷 */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    connectOutboundAgent: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Switching Protocols (WebSocket) */
            101: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description WebSocket 升級或通道就緒 */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    pollOutboundAgent: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 取得一個 OutboundFrame */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OutboundFrame"];
                };
            };
            /** @description 長輪詢逾時，無待處理 Frame */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    sendOutboundFrame: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["OutboundFrame"];
            };
        };
        responses: {
            /** @description 已受理之 OutboundFrame */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OutboundFrame"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    listWorkspaceMembers: {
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
            /** @description 列出工作區成員。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkspaceMembers"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    putWorkspaceMember: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description 管理者帳號 ID。 */
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutWorkspaceMember"];
            };
        };
        responses: {
            /** @description 加入成員或調整角色。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkspaceMember"];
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
    deleteWorkspaceMember: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description Workspace ID。 */
                workspaceId: components["parameters"]["WorkspaceId"];
                /** @description 管理者帳號 ID。 */
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 移除成員。 */
            204: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content?: never;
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
    listAdminUsers: {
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
            /** @description 列出管理者帳號。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AdminUsers"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    createAdminUser: {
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
                "application/json": components["schemas"]["CreateAdminUserRequest"];
            };
        };
        responses: {
            /** @description 建立管理者帳號。 */
            201: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AdminUser"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            409: components["responses"]["Problem"];
            "4XX": components["responses"]["Problem"];
            "5XX": components["responses"]["Problem"];
        };
    };
    updateAdminUser: {
        parameters: {
            query?: never;
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                /** @description 管理者帳號 ID。 */
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["UpdateAdminUserRequest"];
            };
        };
        responses: {
            /** @description 更新管理者帳號。 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AdminUser"];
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
    getMonitoringLive: {
        parameters: {
            query?: {
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                sourceProjectId?: components["parameters"]["MonitoringSourceProjectId"];
                groupId?: components["parameters"]["MonitoringGroupId"];
                target?: components["parameters"]["MonitoringTarget"];
                agentId?: components["parameters"]["MonitoringAgentId"];
                /** @description Agent 類型。 */
                type?: components["parameters"]["MonitoringType"];
                agentVersion?: components["parameters"]["MonitoringAgentVersion"];
                skillVersion?: components["parameters"]["MonitoringSkillVersion"];
                harnessVersion?: components["parameters"]["MonitoringHarnessVersion"];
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
            /** @description 查詢即時槽位、佇列與執行中任務 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MonitoringLiveResponse"];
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
    getMonitoringSummary: {
        parameters: {
            query?: {
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                sourceProjectId?: components["parameters"]["MonitoringSourceProjectId"];
                groupId?: components["parameters"]["MonitoringGroupId"];
                target?: components["parameters"]["MonitoringTarget"];
                agentId?: components["parameters"]["MonitoringAgentId"];
                /** @description Agent 類型。 */
                type?: components["parameters"]["MonitoringType"];
                agentVersion?: components["parameters"]["MonitoringAgentVersion"];
                skillVersion?: components["parameters"]["MonitoringSkillVersion"];
                harnessVersion?: components["parameters"]["MonitoringHarnessVersion"];
                /** @description RFC 3339 起點，包含邊界。 */
                from?: components["parameters"]["AdminFrom"];
                /** @description RFC 3339 終點，不包含邊界。 */
                before?: components["parameters"]["AdminBefore"];
                /** @description 與 previousBefore 成對指定，預設相鄰等長前期。 */
                previousFrom?: components["parameters"]["MonitoringPreviousFrom"];
                /** @description 前期終點，不含邊界。 */
                previousBefore?: components["parameters"]["MonitoringPreviousBefore"];
                groupBy?: components["parameters"]["MonitoringGroupBy"];
                /** @description 欄位名稱，前置 - 代表降冪。 */
                sort?: components["parameters"]["MonitoringSort"];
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
            /** @description 比較整體與各組的當期和前期指標 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MonitoringSummaryResponse"];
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
    getMonitoringSeries: {
        parameters: {
            query?: {
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                sourceProjectId?: components["parameters"]["MonitoringSourceProjectId"];
                groupId?: components["parameters"]["MonitoringGroupId"];
                target?: components["parameters"]["MonitoringTarget"];
                agentId?: components["parameters"]["MonitoringAgentId"];
                /** @description Agent 類型。 */
                type?: components["parameters"]["MonitoringType"];
                agentVersion?: components["parameters"]["MonitoringAgentVersion"];
                skillVersion?: components["parameters"]["MonitoringSkillVersion"];
                harnessVersion?: components["parameters"]["MonitoringHarnessVersion"];
                /** @description RFC 3339 起點，包含邊界。 */
                from?: components["parameters"]["AdminFrom"];
                /** @description RFC 3339 終點，不包含邊界。 */
                before?: components["parameters"]["AdminBefore"];
                /** @description 與 previousBefore 成對指定，預設相鄰等長前期。 */
                previousFrom?: components["parameters"]["MonitoringPreviousFrom"];
                /** @description 前期終點，不含邊界。 */
                previousBefore?: components["parameters"]["MonitoringPreviousBefore"];
                groupBy?: components["parameters"]["MonitoringGroupBy"];
                /** @description 欄位名稱，前置 - 代表降冪。 */
                sort?: components["parameters"]["MonitoringSort"];
                granularity?: components["parameters"]["MonitoringGranularity"];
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
            /** @description 依時間與分組查詢趨勢及容量分布 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MonitoringSeriesResponse"];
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
    listMonitoringTasks: {
        parameters: {
            query?: {
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                sourceProjectId?: components["parameters"]["MonitoringSourceProjectId"];
                groupId?: components["parameters"]["MonitoringGroupId"];
                target?: components["parameters"]["MonitoringTarget"];
                agentId?: components["parameters"]["MonitoringAgentId"];
                /** @description Agent 類型。 */
                type?: components["parameters"]["MonitoringType"];
                agentVersion?: components["parameters"]["MonitoringAgentVersion"];
                skillVersion?: components["parameters"]["MonitoringSkillVersion"];
                harnessVersion?: components["parameters"]["MonitoringHarnessVersion"];
                /** @description RFC 3339 起點，包含邊界。 */
                from?: components["parameters"]["AdminFrom"];
                /** @description RFC 3339 終點，不包含邊界。 */
                before?: components["parameters"]["AdminBefore"];
                taskId?: components["parameters"]["MonitoringTaskId"];
                attemptId?: components["parameters"]["MonitoringAttemptId"];
                outcome?: components["parameters"]["MonitoringOutcome"];
                reason?: components["parameters"]["MonitoringReason"];
                unit?: components["parameters"]["MonitoringUnit"];
                /** @description 任務預設 acceptedAt，嘗試預設 dispatchedAt。結果下鑽各用 completedAt、endedAt。 */
                timeBasis?: components["parameters"]["MonitoringTimeBasis"];
                /** @description 欄位名稱，前置 - 代表降冪。 */
                sort?: components["parameters"]["MonitoringSort"];
                limit?: number;
                /** @description 沿用相同篩選與排序的穩定分頁游標。 */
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
            /** @description 按任務或個別嘗試查詢歷程 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MonitoringTaskPage"];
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
    getMonitoringTask: {
        parameters: {
            query: {
                workspaceId: components["schemas"]["Identifier"];
                projectId: components["schemas"]["Identifier"];
            };
            header?: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
            };
            path: {
                taskId: components["schemas"]["Identifier"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description 查詢授權內的任務樹、派工與時間軸 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MonitoringTaskDetail"];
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
    listMonitoringInsights: {
        parameters: {
            query?: {
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                sourceProjectId?: components["parameters"]["MonitoringSourceProjectId"];
                groupId?: components["parameters"]["MonitoringGroupId"];
                target?: components["parameters"]["MonitoringTarget"];
                agentId?: components["parameters"]["MonitoringAgentId"];
                /** @description Agent 類型。 */
                type?: components["parameters"]["MonitoringType"];
                agentVersion?: components["parameters"]["MonitoringAgentVersion"];
                skillVersion?: components["parameters"]["MonitoringSkillVersion"];
                harnessVersion?: components["parameters"]["MonitoringHarnessVersion"];
                /** @description RFC 3339 起點，包含邊界。 */
                from?: components["parameters"]["AdminFrom"];
                /** @description RFC 3339 終點，不包含邊界。 */
                before?: components["parameters"]["AdminBefore"];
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
            /** @description 列出異常依據與可查閱的相關任務 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MonitoringInsightsResponse"];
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
    exportMonitoring: {
        parameters: {
            query?: {
                /** @description 限制在指定 Workspace。 */
                workspaceId?: components["parameters"]["AdminWorkspaceFilter"];
                /** @description 限制在指定 Project。須同時指定 workspaceId。空值同省略。 */
                projectId?: components["parameters"]["ProjectFilter"];
                sourceProjectId?: components["parameters"]["MonitoringSourceProjectId"];
                groupId?: components["parameters"]["MonitoringGroupId"];
                target?: components["parameters"]["MonitoringTarget"];
                agentId?: components["parameters"]["MonitoringAgentId"];
                /** @description Agent 類型。 */
                type?: components["parameters"]["MonitoringType"];
                agentVersion?: components["parameters"]["MonitoringAgentVersion"];
                skillVersion?: components["parameters"]["MonitoringSkillVersion"];
                harnessVersion?: components["parameters"]["MonitoringHarnessVersion"];
                /** @description RFC 3339 起點，包含邊界。 */
                from?: components["parameters"]["AdminFrom"];
                /** @description RFC 3339 終點，不包含邊界。 */
                before?: components["parameters"]["AdminBefore"];
                /** @description 與 previousBefore 成對指定，預設相鄰等長前期。 */
                previousFrom?: components["parameters"]["MonitoringPreviousFrom"];
                /** @description 前期終點，不含邊界。 */
                previousBefore?: components["parameters"]["MonitoringPreviousBefore"];
                groupBy?: components["parameters"]["MonitoringGroupBy"];
                /** @description 欄位名稱，前置 - 代表降冪。 */
                sort?: components["parameters"]["MonitoringSort"];
                granularity?: components["parameters"]["MonitoringGranularity"];
                taskId?: components["parameters"]["MonitoringTaskId"];
                attemptId?: components["parameters"]["MonitoringAttemptId"];
                outcome?: components["parameters"]["MonitoringOutcome"];
                reason?: components["parameters"]["MonitoringReason"];
                unit?: components["parameters"]["MonitoringUnit"];
                /** @description 任務預設 acceptedAt，嘗試預設 dispatchedAt。結果下鑽各用 completedAt、endedAt。 */
                timeBasis?: components["parameters"]["MonitoringTimeBasis"];
            };
            header: {
                /** @description 登入或使用管理 session cookie 時，若帶此標頭，須與管理 origin 完全相符。預設以請求的 scheme 與 Host 組成。 */
                Origin?: components["parameters"]["AdminOrigin"];
                "X-CSRF-Token": string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MonitoringExportRequest"];
            };
        };
        responses: {
            /** @description 匯出監控報表 */
            200: {
                headers: {
                    "Cache-Control": components["headers"]["CacheControl"];
                    "X-Content-Type-Options": components["headers"]["NoSniff"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MonitoringExportResponse"];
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
}
