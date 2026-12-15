# 消費端治理介面設計

本頁整理[Key 治理](spec.md)。管理路由與欄位以 [HTTP v1](../../../contracts/http-v1.md) 及 [OpenAPI](../../../contracts/openapi-v1.json) 為準。

## 共通規則

- Workspace ⊃ Project。以下以 W 表示 `/workspaces/{workspace_id}`，使用正式 Project ID 指定授權。

- 管理路徑皆以 `/v1/admin` 開頭，沿用既有錯誤形狀、作用域判定（角色不足回 403，超出範圍回 404）與稽核欄位。
- 時間一律 UTC RFC 3339。天數設定為正整數。
- 簽發的原始憑證僅供認證、核發與輪替時一次性回傳，以及外洩通報的當次比對。事件訂閱的簽章金鑰僅在建立或輪替時一次性回傳。稽核、事件與日誌均排除這些原值。
- 新的工作台動作：`key.approve`、`key.suspend`、`key.review`、`key.leak.report`、`governance.settings.write`、`event.subscription.write`。

| 角色 | 新增動作 |
| --- | --- |
| superadmin | 全部新增動作 |
| workspace_admin | `key.approve`、`key.suspend`、`key.review` |
| audit | 無（讀取複核紀錄沿用 `audit.read`） |
| 其他角色 | 無；`key.leak.report` 可用 assignment 的 `permissions` 個別授予資安人員 |

## 資料

`gateway_key_lineages` 儲存 Workspace 層級的治理資料，`gateway_keys` 儲存憑證版本與輪替關係，`gateway_consumers` 依專案保留授權與任務歸屬。見[資料模型](../project-availability/data-model.md)及[資料庫版本](../../../db/README.md)。

## Key 物件

完整欄位見 [HTTP v1](../../../contracts/http-v1.md#workspace-api-key-欄位與輪替) 與 [OpenAPI](../../../contracts/openapi-v1.json) 的 WorkspaceKey。Key 管理須涵蓋 Workspace 與全部相關專案。僅具 `settings.read` 的清單回傳 WorkspaceKeySummary，沒有真實 ID、譜系或憑證。寫入帶目前 `revision`，過期回 409，重讀差異後再決定。

## 認證行為

| 狀況 | 回應 |
| --- | --- |
| Key 撤銷、過期或不存在 | 401 `unauthenticated`（不變） |
| Key 暫停 | 401 `credential_suspended` |
| Project `suspended`，建立任務或租約 | 403 `project_suspended`；讀取既有任務照常 |
| Project `archived` | 有效 Key 存取此專案回 404 `project_inaccessible`，其他專案授權不變 |
| 超過 Key 每秒請求數 | 429 `rate_limited`，`Retry-After` 為整數秒 |

## 可見範圍（CG-01）

任務與對話依 Workspace、Project、消費端、已驗證主體及發布別名隔離，每次操作重驗動作權限。Workspace API Key 與 OAuth 服務權杖代表服務，宿主須自行驗證登入者與任務的歸屬。需要 Gateway 區分使用者時採 OAuth 委派權杖。

Key 輪替沿用同一消費端及主體。外部資源租約限原主體與原範圍。A2A 跨綁定重送使用相同別名、主體、訊息識別與內容，先驗權再去重。詳見[消費端授權](../../../contracts/agent-consumers.md)與[A2A 與 MCP](../../../contracts/a2a.md)。
## 輪替與期限（CG-03–CG-05）

`POST W/api-keys/{lineage}/rotate` 送 `revision` 與選填 `overlapDays`（預設 14 天、上限預設 90 天）。新舊版本共用授權譜系。前一版本到達 `revokeAfter` 即失效，輪替完成會送出 `key.rotation_completed`。過期、暫停及撤銷阻擋所有新請求，已受理的工作繼續執行。

## 中繼資料與核發（CG-06、CG-09、CG-10）

- 非正式環境以 `POST W/api-keys` 核發。帶 `revision,name,environment,owner,owningTeam,grants`。以 `PATCH W/api-keys/{lineage}` 更新，省略 grants 保留現況，提供則整份替換。
- 正式環境以 `POST W/key-requests` 申請，第二人核准後，原申請人以 `POST W/key-requests/{request_id}/issue` 領取。申請與核准後的領取期限各為 7 天。自審 403、非申請人領取 404、重複領取 409。正式環境擴權須重新申請，詳見[操作指南](../../guides/consumer-key-governance.md)。

## 暫停、Project 狀態與離職（CG-07、CG-08、CG-11）

| 方法與路徑 | Body | 回應 | 權限 |
| --- | --- | --- | --- |
| POST `W/api-keys/{lineage}/suspend` 或 `resume` | `revision`、`reason` | 200 Key | `key.suspend` |
| POST `W/api-keys/{lineage}/claim` | `revision`、選填 `owningTeam` | 200 Key，負責人改為呼叫者，不核發 token | `key.issue` |
| PUT `W/projects/{project_id}/availability` | `enabled`、`revision` | 200 開關狀態 | `project.write` |
| PUT `W/projects/{project_id}/status` | `status:archived`、`reason` | 200 Project | `project.write` |
| POST `/actors/{actor_id}/offboard` | `reason` | 200 撤銷會話、指派及交接筆數 | superadmin |

- 恢復只適用於暫停中的 Key；因交接逾期而暫停的 Key 須先接手才能恢復。
- Project 狀態轉換：`active ↔ suspended`、`active|suspended → archived`。`archived` 不可回復，只移除此專案的授權。
- `offboard` 依序撤銷會話、撤銷該操作者全部角色指派、把 `owner_actor_id` 為該操作者的有效 Key 設為 `handover_state:pending`、`handover_due_at = now + 14 天`，並發出 `key.handover_pending`。重送結果相同。
- 交接逾期：暫停 Key（原因 `handover_overdue`），`handover_state:suspended_pending`；再 30 天撤銷（原因 `handover_abandoned`）。

## 複核與閒置（CG-12、CG-13）

| 方法與路徑 | Body | 回應 | 權限 |
| --- | --- | --- | --- |
| GET `/key-reviews` | 選用 `workspace_id`、`status`（`due`、`overdue`、`done`） | 200 `{"reviews":[KeyReview]}` | `key.review` 或 `audit.read` |
| POST `W/key-reviews/{review_id}/attest` | `revision`、`outcome`（`keep`、`revoke`）、`note` | 200 KeyReview | `key.review`，所屬範圍 |

- 每個有效譜系一筆待複核項目，週期依環境（設定值，預設 `prod` 90 天、`non_prod` 180 天，未指定環境視為 `prod`）。到期前 14 天發出 `review.due`。
- `outcome:revoke` 撤銷該譜系所有有效 Key，原因碼 `review_revoked`。
- 到期後寬限 14 天未確認：暫停（原因 `review_overdue`），發出 `review.overdue`。
- 閒置以 `coalesce(last_used_at, created_at)` 計算，門檻見規格 CG-13；暫停原因 `idle`。每個門檻每支 Key 只發一次事件，Key 再次使用後重置。
- 稽核匯出新增 `key_review` 事件類別。

## 外洩通報與 Key 格式（CG-14、CG-15）

| 方法與路徑 | Body | 回應 | 權限 |
| --- | --- | --- | --- |
| POST `/security/leaked-tokens` | `{"token":"…","source":"…"}` | 200 `{"matched":true,"keyId":"…","lineageId":"…"}` 或 `{"matched":false}` | `key.leak.report` |

- 也接受節點 token 前綴的格式，但本規格只處理 Workspace API Key；其他前綴回 `matched:false`。
- 稽核保存 token 的雜湊前 8 碼、來源與結果，不保存原始 token。
- Token 格式：環境前綴（`corgi_live_` 或 `corgi_test_`） + base64url(32 bytes) + `_` + base62(CRC32(body))，長度固定；檢查碼不符者視為未知。
- 提供檢查碼驗證的正規表示式與範例給 secret scanning 規則使用，放在契約附錄。

## 成本與流量（CG-16–CG-18）

- `GET /costs` 新增篩選 `key_lineage_id`，`entries` 新增 `key_id`、`key_lineage_id`；新增 `group_by=key_lineage` 讓 `totals` 依譜系分組。
- `PUT W/projects/{project_id}/api-keys/{lineage}/cost-alerts/{currency}`：`{period,warning_micros}`，以該 Key 的譜系儲存；權限 `budget.write`。`DELETE` 移除。
- 超過門檻發出 `key.cost_warning`，每週期一次；不阻擋請求。
- `rate_limit_rps` 以每實例 token bucket 實作，容量為 `ceil(rps / GATEWAY_INSTANCE_COUNT)`，屬近似限制；`GATEWAY_INSTANCE_COUNT` 預設 1。
- `max_concurrency` 在派工時以資料庫精確計算同譜系執行中的 attempt；額滿時任務排隊，原因 `key_concurrency_exhausted`（新增排隊原因）。
- Key 的兩個上限不得超過 Project 上限，超過回 400。

## 事件出口（CG-19、CG-20）

事件目錄與 webhook 規格放在新契約 `contracts/consumer-events-v1.md`。

信封：

```json
{
  "id": "evt-…",
  "type": "key.suspended",
  "version": 1,
  "occurred_at": "2026-12-08T00:00:00Z",
  "workspace_id": "…",
  "subject": {"kind": "key", "id": "key-…", "lineage_id": "key-…"},
  "data": {"reason_code": "idle"}
}
```

| 事件 | 觸發 | `data` |
| --- | --- | --- |
| `budget.warning`、`budget.exhausted` | Project 預算狀態進入警示或硬上限 | `currency`、`period_start`、`estimated_micros`、`limit_micros` |
| `key.cost_warning` | 譜系軟性門檻 | `currency`、`period_start`、`estimated_micros`、`warning_micros` |
| `key.expiring` | 到期前 30、7、1 天 | `expires_at` |
| `key.idle` | 閒置通知門檻 | `last_used_at`、`suspend_at` |
| `key.suspended`、`key.resumed` | 暫停、恢復 | `reason_code` |
| `key.revoked` | 任何撤銷 | `reason_code` |
| `key.rotation_completed` | 重疊期到期撤銷舊 Key | `successor_key_id` |
| `key.leaked` | 外洩通報命中 | `source` |
| `key.pending_approval`、`key.request_decided` | 申請單建立、核准、駁回、失效 | `request_id`、`status` |
| `key.handover_pending` | 離職或手動標記 | `previous_owner_actor_id`、`due_at` |
| `review.due`、`review.overdue` | 複核到期提醒、逾期 | `review_id`、`due_at` |
| `project.status_changed` | Project 狀態變更 | `status`、`reason` |

- 事件與造成事件的狀態變更在同一交易寫入 outbox；背景投遞器在多實例下以 `FOR UPDATE SKIP LOCKED` 取件。
- 訂閱：`PUT /event-subscriptions/{id}` `{url,event_types,workspace_id?,project_id?,enabled}`；建立時回傳一次 `secret`。`POST /event-subscriptions/{id}/rotate-secret` 回新 secret，舊 secret 24 小時內並行簽章。`GET /event-subscriptions/{id}/deliveries`、`POST /event-deliveries/{id}/redeliver`。權限 `event.subscription.write`。
- 簽章標頭：`X-Gateway-Event-ID`、`X-Gateway-Event-Timestamp`（Unix 秒）、`X-Gateway-Signature: v1=<hex(HMAC-SHA256(secret, timestamp + "." + body))>`。收端應拒絕與現在相差超過 300 秒的時間戳，並以事件 ID 去重。
- 投遞：2xx 視為成功；其他狀態或逾時（10 秒）以 30 秒起、倍增、上限 1 小時重試，累計 24 小時後標為 `dead`。
- 訂閱 URL 須為 `https`；本機測試可用設定允許 `http://127.0.0.1`。

## 治理設定（CG-23）

`GET/PUT /governance-settings`，權限 `governance.settings.write`（讀取需 `settings.read`）。PUT 需帶 `expected`（GET 原值）和 `settings`（新值）兩份完整設定。原子比對失敗回 `409 version_conflict`，須重新讀取並比較。欄位與預設：

| 欄位 | 預設 |
| --- | --- |
| `non_prod_max_days` | 30 |
| `rotation_overlap_default_days`、`rotation_overlap_max_days` | 14、90 |
| `request_ttl_days` | 7 |
| `handover_suspend_days`、`handover_revoke_days` | 14、30 |
| `review_prod_days`、`review_non_prod_days`、`review_grace_days` | 90、180、14 |
| `idle_prod_notify_days`、`idle_prod_suspend_days` | 90、120 |
| `idle_non_prod_notify_days`、`idle_non_prod_suspend_days` | 30、45 |

## 指標（CG-22）

新增 `gateway_rate_limited_total{project}`、`gateway_keys_suspended{project,reason}`、`gateway_event_outbox_pending`、`gateway_event_deliveries_total{result}`。暫停 Key 數按 Project 與暫停原因碼彙總。不得使用 `key_id` 或 `lineage_id` 作為標籤。

## 錯誤碼與排隊原因

治理新增的錯誤碼與原因：`credential_suspended`、`project_suspended`、`rate_limited`、`approval_required`、`self_approval_forbidden`、`key_concurrency_exhausted`。客戶端應把未知錯誤碼視同同狀態碼的通用錯誤。直接核發 `prod` Key 回 403 `approval_required`，須改走申請單。
