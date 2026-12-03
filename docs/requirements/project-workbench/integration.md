# 現行功能對接矩陣

現行路徑以 [OpenAPI](../../../contracts/openapi-v1.json) 與 [HTTP v1](../../../contracts/http-v1.md) 核對。下表中管理端路徑省略 `/v1/admin`，花括號代表既有路徑參數。新增能力須在契約先提交資料形狀、權限、錯誤與正反例，再由 React 與 Go 實作共用。驗收編號對應[產品規格](SPEC.md)。

| 工作台能力 | 現行讀寫與程式入口 | 新版接線、缺口與驗收 |
| --- | --- | --- |
| 登入與會話 | `/session`、`/session/oidc`、`/session/oidc/callback`、`/actors/{actor_id}/sessions`、`/actors/{actor_id}/grant-revocations`；[OIDC](../../../internal/gateway/oidc.go) | 沿用伺服器會話、穩定 subject 與撤銷；新增 LDAP 群組映射、六角色指派 CRUD、有效權限查詢與解釋。確認 LDAP 接入方式後再定帳密表單或 IdP 轉址。PW-08/09 |
| 範圍、政策、Key | `/projects`、`/projects/{project_id}/workspaces`、同 Project 下的 `policy`、`keys`、`keys/{key_id}/rotate`；[政策](../../../ui/admin/src/projects.tsx)、[憑證](../../../ui/admin/src/keys.tsx) | 現行 Workspace 以 Project 為父範圍。新增 top-level Workspace 與 Project 歸屬，授權 scope、Key 所屬、版本與工作查詢一併轉換。沿用一次性顯示、輪替重疊與撤銷。PW-01/06/08 |
| Provider 與模型 | `/projects/{project_id}/models`、`models/{model_id}`、`models/{model_id}/prices`；[模型管理](../../../ui/admin/src/models.tsx) | 新增全域 Provider／模型 ID、連線憑證參照、模型同步狀態、全域啟停、Workspace grant 與實際調度時的授權判定。OpenAI 相容 API 需處理認證失敗、模型清單分頁與消失項目；祕密只由後端使用。PW-02/03 |
| 外部 AI Manager | 現行節點以 register／heartbeat／claim 與 attempt API 執行；MCP 工具與 A2A 各自有契約。[節點](../../../contracts/agent-nodes-v1.md) · [MCP](../../../contracts/mcp.md) · [A2A](../../../contracts/a2a.md) | 新增可識別 Manager 的能力宣告、模型清單 revision、重新連線更新、失聯後的可用性與執行轉接；節點報到、工具 MCP 與 Provider 宣告需各自驗證。PW-02/05 |
| Agent、Group、送件 | `/company-agents`、`/projects/{project_id}/workspaces/{workspace_id}/agents`；消費端 `GET /v1/agents`、`POST /v1/tasks`、task result／cancel／resume | 新增 Group 與明確型別的發布目標、成員順序、單一 Agent 綁定、分流狀態與 failover attempts。舊 agent_id 直呼透過範圍對映保留；工具權限、已驗證原使用者與 idempotency key 隨原請求傳遞。PW-01/03/05 |
| Harness、Skill 與治理 | `/agent-resources`、Project 範圍的 agent-resources、versions、draft attachments、upgrades、effective-agent-resources、資源 policy 與 emergency-disable；[資源契約](../../../contracts/agent-resources-v1.md) · [政策](../../../contracts/agent-resource-policy.md) | 沿用不可變版本、套件多附件、引用影響及緊急封鎖。擴充 Group／Agent 私有歸屬、共用引用、路徑相關解析；以實際 attempt 載入結果核對畫面。PW-04/07 |
| 發布與版本試跑 | `/release-inbox`、公司與分配 drafts／preflight／approve／reject／publish、revisions／restore、隔離 scope 的 evaluation/suite、quotes、runs；[發布](../../../internal/gateway/release_publish.go) · [試跑](../../../internal/gateway/evaluation_worker.go) | 新增 Project 對外目標清冊的版本；既有公司版本與分配版本沿用雙人覆核、預檢與樂觀鎖。測試結果從正式試跑查詢；本機固定回覆只供設計評估。PW-03/07 |
| 工作、演練、工作流程 | `/tasks`、`/tasks/{id}/diagnostics`、`/tasks/{id}/agent-configuration`、`/workflow-runs`、明細及 approval；[診斷 UI](../../../ui/admin/src/enterprise/diagnostics.tsx) · [工作流程](../../../internal/gateway/workflow_views.go) | 沿用分頁、狀態／原因與兩步流程。增加 group 目標、每次選路結果、有效 Provider／模型與覆寫來源、隔離演練標記。每次重試留存當次快照。PW-04/05 |
| 節點與容量 | `/nodes`、`/nodes/{node_id}/credentials`、`/resource-pools/{pool_id}`、節點 heartbeat 及資源租約；[節點管理](../../../ui/admin/src/nodes.tsx) | 以投影呈現專案可用節點、就緒狀態與容量，實體資源池及全域憑證操作仍依平台權限檢查；模型可選與節點可服務分別顯示。PW-02/05/08 |
| 成本統計與對帳 | `/statistics`、`/costs`、Project cost-budgets、cost-reconciliations、模型價格版本、attempt 的 reserve／start／settle；[帳本](../../../internal/gateway/costs.go) | 依新 scope 與 Provider／Agent／Group 維度加投影。以帳本與收據統計，不按現行牌價重算歷史；跨頁核對分幣別、預留、已結算與未知狀態。PW-05/06 |
| 稽核查詢與匯出 | `/audit/events`、`/audit/exports`、checkpoint 與 ack；[稽核路由](../../../internal/gateway/enterprise_diagnostics_routes.go) | 新增 Provider 授權、群組調整、演練及角色指派事件。保留伺服端範圍裁切、稽核讀取與匯出的權限差異；匯出檔應與核准快照相符。PW-08/09 |
| 外框、品牌、導覽 | [管理台路由](../../../ui/admin/src/routes.ts)、[既有 UI 元件](../../../ui/packages/design-system)、[選定原型](../../design/agent-platform/project.html) | 實作於 ui/admin 與共用元件；登入插畫、獨立小尺寸圖示、選單與目前位置沿用 DESIGN。每頁處理載入、空資料、錯誤與過期授權，正式資料來自 API。PW-10 |

## 切換驗收資料集

建立兩個舊 Project，各有同名 Workspace；各放入工作、Key、公司 Agent 分配、資源版本、費率與稽核，再加入尚在執行且有模型預留的工作。使用舊複合識別建立唯一映射，無法判定歸屬的資料列入待處理清單。逐 Project 記錄前後資源數、可探索目標、可操作範圍、未結清預留與分幣別金額；驗證同名 Workspace 不會合併或擴權。

先以測試環境重播回填並證明可重跑；透過舊入口與新入口比對讀取及下游送件，同冪等鍵只產生一筆工作。對既有 Bloodhound、Charlotte、LADDI、A2A 及嵌入式宿主，各留一份回歸與回復演練紀錄。切回舊入口時須可查到切換期間新增的工作與收據，並保存版本及稽核鏈。任何授權擴大、未能對映的生產 Key、對帳差額或重複扣款均應暫停該範圍切換。[既有租戶需求](../product-tenants/spec.md)
