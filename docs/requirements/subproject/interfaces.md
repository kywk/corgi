# HTTP 與 SDK 目標契約

**SP4 已開放跨工作區移轉與重配。** SP0 已定稿[操作、作用域與錯誤矩陣](../../../contracts/subproject-sp0.md)及[共用向量](../../../integration/testdata/subproject/cases.json)。各批同步更新 [HTTP v1](../../../contracts/http-v1.md)、[OpenAPI](../../../contracts/openapi-v1.json)、註冊契約、錯誤映射與三語 SDK。沿用既有認證、JSON、UTC、大小限制與錯誤外框。

## 消費端

P = `/v1/projects/{parent}/subprojects`，parent 是母案正式 ID 或 Slug。C = `P/{childId}`，childId 是正式內部 ID。外部 ID 用 JSON 或 query 傳入，避免純點號被 URL 路徑正規化。不可拼接跨範圍子案。已獨立獲授權者可透過既有正式 Project 路由使用，無須取得母案清單權。

| 方法 | 輸入與權限 | 成功 |
| --- | --- | --- |
| POST P | 建立權，必填 Idempotency-Key、externalProjectId、name。拒絕指定 workspace、配置或開關 | 201 新建，200 已存在，回摘要 |
| GET P | 列出可見子案。externalProjectId 精確比對，可依 status 篩選，limit 預設 50、最大 100，cursor 續頁 | 200 subprojects 陣列、nextCursor。游標綁身分、母案與篩選，穩定依 ID 排序，逐頁重驗 |
| GET C | 子案存取 | 200 詳情，含可見 agents 與原因 |
| POST P/status-query | 外部 ID 陣列 1–100，逐案驗權 | 200 results 依輸入順序，附 index 與摘要或同形不可見錯誤，不建立連線 |
| PATCH C | 建立者與更名權，僅 name、revision | 200 更新摘要 |
| POST C/archive | 封存權，revision、reason | 200 封存摘要，已封存不重複寫入 |

建立範例與成功摘要（節錄）

```json
{"externalProjectId":"WS-001","name":"結帳流程測試"}
```

```json
{
  "id":"prj_019b4a2e-7c12-7000-8000-123456789abc",
  "parentProjectId":"prj_019b4a2e-7c12-7000-8000-123456789abd",
  "externalProjectId":"WS-001","name":"結帳流程測試",
  "status":"PENDING_CONFIGURATION","revision":1,
  "configured":0,"available":0,"total":2,
  "permissions":{"access":true,"createSubproject":false,"rename":false,"archive":false}
}
```

握手仍用 POST /v1/handshake，每一項的 `subproject` 包含 `parent` 與 `externalProjectId`，與直接指定 Project 的 `ref` 互斥。摘要與握手放寬 parentProjectId 的固定 null 及 createSubproject 的固定 false，僅可建立的母案回 true。保留原 Access Client 身分。消費端毋須傳目標 Workspace。握手後沿用正式子案 ID 的 availability、送件及任務路由，經[授權解析](governance.md)重驗。狀態詳細項含需求名、可用性、原因、配給版本與證據期限。子案禁止藉註冊寫入需求。

## 管理端

W = `/v1/admin/workspaces/{workspace_id}`，A = `W/projects/{project_id}`。依具名會話、動作與資源逐項授權。每次寫入須帶 revision，回傳新版本及稽核關聯。沿用既有角色映射，操作權見[後臺](admin.md)。

| 入口 | 行為 |
| --- | --- |
| GET A/subprojects | 母案管理清單，含可見範圍、進度、最近使用與移轉狀態 |
| PATCH A/subproject-policy | 母案未封存上限、Access Client 建立權。速率另由 PATCH W/access-clients/{id}/subproject-policy 設定 |
| GET A/subproject-access | 查詢可見授權與修訂 |
| GET A/subproject-access/impact | 母案依 accessClient 預覽撤權影響 |
| PATCH A/subproject、POST A/subproject/archive | 具名管理更名或不可逆封存，核對子案修訂 |
| POST A/subproject-access | 以可管理的來源身分參照另授單案存取，回傳 grantId。不得以其他 Workspace 的身分名稱直接綁定 |
| PATCH A/subproject-access/{grantId} | 子案獨立授權、單案拒絕、更名及封存權。grantId 對應完整來源身分 |
| POST W/subproject-bindings/preview、POST W/subproject-bindings/apply | 同一所屬工作區內逐案預覽、確認、提交，單案或批次 items 可指定 accessClient，省略採建立者。批次需明示 activate，依 batchId 與各列 previewHash 確認 |
| GET W/transfers | 本端移轉清單，歷史申請不授予當期管理權 |
| GET A/transfers | 當期子案的目標 ID、兼任範圍、epoch、revision、需求及執行中任務數 |
| POST A/transfers | 來源帶 Idempotency-Key，提交 targetWorkspaceId、reason、epoch、revision、acceptImmediately。立即接受仍驗兩端 |
| POST W/transfers/{transferId}/accept、reject、cancel | 目標接受或拒絕、來源取消，決定帶申請的 epoch、revision 及 reason。409 revision_conflict 時重新載入 |

啟停、封存與工作查詢沿用既有 Project 管理路由並補母子檢查。所有管理回應依角色遮蔽其他團隊的身分與資源明細。

## 失敗契約

| HTTP 與 code | 下游動作 |
| --- | --- |
| 400 invalid_request | 修正外部 ID、空白名稱、未知欄位或游標 |
| 401 unauthenticated / credential_suspended | 停止使用憑證 |
| 403 forbidden / target_disabled / project_suspended | 不重試，提示權限或管理狀態 |
| 404 project_inaccessible | 不存在、錯母案、越權、明確拒絕同形，禁止洩漏歸屬 |
| 409 idempotency_conflict / external_project_id_conflict / invalid_state | 分別為同鍵異內容、同 ID 異名、已封存或非法轉換 |
| 409 revision_conflict / subproject_limit_exceeded | 重讀確認或由管理員處理上限 |
| 409 agent_not_configured | SDK 附 externalProjectId、需求名、retryable=false，無任務副作用 |
| 429 rate_limited | Retry-After 整數秒，等待後沿用原建立鍵 |

建立及移轉申請逾時可用原鍵與原內容重試。原決定人重送相同決定、版本與理由可取回原結果，送件不因狀態變更自動重播。沿用 A2A 與 MCP 既有錯誤外框映射，不得走另一入口規避拒絕。

## SP61 任務成功費

GET、PUT `/v1/admin/workspaces/{workspace_id}/task-budgets` 共用[HTTP v1 欄位與範例](../../../contracts/http-v1.md#任務成功費預算與彙總)。管理端首次設定傳 expected_version 0，後續帶讀回版本與異動原因。送件超限回 409 task_budget_exhausted，不能計價回 403 task_price_unavailable。A2A HTTP 兩者皆回 403 並區分 reason。

## SP7 子案任務

[HTTP v1](../../../contracts/http-v1.md#子案原生任務sp7)定義五條路徑，均以正式子案 ID、需求名與 taskId 定址。查詢、驗回條、查技能需 read，取消需 cancel，回填需 resume。配給或歸屬已換一律回對應 409。既有歷史查詢仍受 SP4 原主體與當前權限規則約束。核准範圍見[正式決策](spec.md#sp7-正式決策q42q46)。
