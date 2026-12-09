# 消費端治理介面設計

本文件由 CG01 在 G0 凍結。需求編號見[規格](spec.md)。凍結後只能新增；變更已凍結內容須在[驗收紀錄](acceptance.md)記錄日期、原因與受影響任務。

## 共通規則

- 所有變更都是 v1 的**新增**。既有欄位、路徑與錯誤碼的語意不變，例外只有「可見範圍」與「強制欄位」兩項，見[相容性](#相容性)。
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

平台管理者（v1 `platform_admin`）擁有全部新增動作。

CG01 凍結更正了憑證傳輸的共通敘述，使其與核發、輪替、外洩通報及訂閱的必要欄位一致。正式形狀與可攜的驗證規則見 [HTTP v1](../../../contracts/http-v1.md#消費端治理的身分與錯誤)及[消費端事件 v1](../../../contracts/consumer-events-v1.md)。

## 資料與遷移

下表依批次說明遷移內容。實際號碼改由 PM 在派工時依合併順序分配（記於驗收紀錄的遷移分配表），一張 ticket 一支遷移，可能把下表一列拆成多支；045 起算。

| 遷移 | 批次 | 內容 |
| --- | --- | --- |
| 045 | G1 | `gateway_keys`：`lineage_id`（既有 Key 回填為自身 `id`）、`supersedes_key_id`、`revoke_after`（輪替重疊期結束時間）。`gateway_tasks` 與外部資源租約：`key_lineage_id`（既有資料為 `NULL`）。`gateway_projects`：`legacy_visibility_until`。把有效且 `expires_at IS NULL` 的 Key 設為 `now() + 設定天數`。 |
| 046 | G2 | `gateway_keys`：`environment`（`prod`／`non_prod`，既有資料 `NULL` 表示未指定）、`owner_actor_id`、`owning_team`、`description`、`suspended_at`、`suspended_reason`、`handover_state`、`handover_due_at`、`token_format`。`gateway_projects`：`status`（預設 `active`）、`status_reason`、`status_changed_at`。新表 `gateway_key_requests`、`gateway_governance_settings`。 |
| 047 | G2 | `gateway_event_outbox`、`gateway_event_subscriptions`、`gateway_event_deliveries`。 |
| 048 | G2 | `gateway_key_reviews`（譜系、到期時間、確認者、確認時間、結果）。 |
| 049 | G3 | `gateway_keys`：`rate_limit_rps`、`max_concurrency`。成本帳本與任務費用：`key_id`、`key_lineage_id`。新表 `gateway_key_cost_alerts`（譜系、幣別、週期、`warning_micros`、本週期已發送狀態）。 |

所有遷移可重跑，且舊版 Gateway 在同一資料庫上仍可運作：新欄位皆可為空或有預設值，舊版忽略新欄位。

## Key 物件

v1 Key 新增欄位，皆出現在列表與單筆回應：

```json
{
  "id": "key-…",
  "lineage_id": "key-…",
  "supersedes_key_id": "key-…",
  "status": "active",
  "environment": "prod",
  "owner_actor_id": "oidc:…",
  "owning_team": "payments",
  "description": "報表服務呼叫摘要 Agent",
  "revoke_after": "2027-01-01T00:00:00Z",
  "suspended_reason": null,
  "handover_state": "none",
  "rate_limit_rps": 0,
  "max_concurrency": 0,
  "metadata_complete": true
}
```

- `status`：`active`、`suspended`、`expired`、`revoked`，依欄位推導。判斷順序：撤銷、過期、暫停、有效。
- `handover_state`：`none`、`pending`、`suspended_pending`。
- `metadata_complete`：負責人、所屬團隊與環境皆有值。
- `rate_limit_rps`、`max_concurrency`：`0` 表示不限。

## 認證行為

| 狀況 | 回應 |
| --- | --- |
| Key 撤銷、過期或不存在 | 401 `unauthenticated`（不變） |
| Key 暫停 | 401 `credential_suspended` |
| Project `suspended`，建立任務或租約 | 403 `project_suspended`；讀取既有任務照常 |
| Project `archived` | 所有 Key 已撤銷，回 401 `unauthenticated` |
| 超過 Key 每秒請求數 | 429 `rate_limited`，`Retry-After` 為整數秒 |

## 可見範圍（CG-01、CG-02）

消費端讀取任務、結果參照、續行、取消、外部資源租約時，條件為：

```
task.project_id = actor.project_id
AND task.user_id = actor.user_id
AND (task.key_lineage_id IS NULL OR task.key_lineage_id = actor.key_lineage_id
     OR project.legacy_visibility_until > now())
```

- 宿主內嵌身分沒有譜系，略過第三個條件。
- 透過過渡旗標的跨譜系讀取，寫入稽核，原因碼 `legacy_visibility`。
- 建立任務的冪等範圍由 Project 改為「Project ∧ 譜系」，避免不同應用的冪等鍵互相命中。過渡旗標開啟時維持 Project 範圍。

| 方法與路徑 | Body | 回應 | 權限 |
| --- | --- | --- | --- |
| PUT `/projects/{project_id}/legacy-visibility` | `{"until":"…"}`，最多 180 天；`{"until":null}` 關閉 | 200 Project | 平台管理者 |

## 輪替與期限（CG-03–CG-05）

`POST /projects/{project_id}/keys/{key_id}/rotate` 新增選用的 `overlap_days`（預設與上限取自治理設定，預設 14 天、上限 90 天）。

- 新 Key 繼承 `lineage_id`、範圍、環境、負責人、所屬團隊、說明與流量設定；`supersedes_key_id` 指向舊 Key。
- 舊 Key 設 `revoke_after = now + overlap_days`。背景工作到期時撤銷舊 Key，原因碼 `rotation_completed`，發出 `key.rotation_completed`。
- 對已有後繼者的舊 Key 再輪替回 409 `invalid_state`，避免譜系分岔。
- `metadata_complete:false` 的 Key 輪替回 409 `metadata_required`（G2 起生效）。

過期、暫停讓執行中任務照常完成；撤銷（手動、輪替完成、外洩、封存、交接逾期）在背景工作中取消執行中任務，原因碼 `policy_revoked`。G1 以契約測試鎖定此語意，不改變現行程式行為。

## 中繼資料與核發（CG-06、CG-09、CG-10）

`POST /projects/{project_id}/keys` 新增 `environment`、`owner_actor_id`、`owning_team`、`description`。

- `environment:"prod"` 回 403 `approval_required`，須改用申請單。
- `environment:"non_prod"` 的 `expires_at` 不得超過 30 天，省略時為 30 天。
- 缺少任一中繼資料：強制日期前成功，回應帶 `Deprecation: true` 與 `Warning: 299 - "metadata_required"`；強制日期後回 400 `invalid_request`。`project_admin` 角色的 Key 同樣適用。

| 方法與路徑 | Body | 回應 | 權限 |
| --- | --- | --- | --- |
| PATCH `/projects/{project_id}/keys/{key_id}` | 選用 `owner_actor_id`、`owning_team`、`description`、`rate_limit_rps`、`max_concurrency` | 200 Key | `key.issue` |
| POST `/projects/{project_id}/key-requests` | `name`、`workspace_ids`、`owner_actor_id`、`owning_team`、`description`、選用 `expires_at`、`replaces_lineage_id` | 201 KeyRequest | `key.issue` |
| GET `/key-requests` | 選用 `project_id`、`workspace_id`、`status` | 200 `{"requests":[KeyRequest]}` | `key.issue` 或 `key.approve` |
| POST `/projects/{project_id}/key-requests/{request_id}/approve` | 選用 `note` | 200 KeyRequest | `key.approve`，且不是申請人 |
| POST `/projects/{project_id}/key-requests/{request_id}/reject` | `reason` | 200 KeyRequest | `key.approve`，且不是申請人 |
| POST `/projects/{project_id}/key-requests/{request_id}/issue` | | 201 `{"key":Key,"token":"…"}` | 僅申請人 |

- KeyRequest：`{id,project_id,workspace_ids,name,environment:"prod",owner_actor_id,owning_team,description,expires_at,replaces_lineage_id,status,requested_by,decided_by,decided_at,reason,request_expires_at,key_id}`。`expires_at` 是將核發 Key 的期限，`request_expires_at` 是申請單本身的失效時間。
- `status`：`pending`、`approved`、`rejected`、`expired`、`issued`。
- `pending` 7 天未處理轉為 `expired`；`approved` 7 天未領取也轉為 `expired`。
- 申請人自己核准或駁回回 403 `self_approval_forbidden`。非申請人領取回 404；重複領取回 409 `invalid_state`。
- `replaces_lineage_id` 用於擴大範圍或由測試改為正式：新 Key 開新譜系，舊譜系照常存在，直到管理者撤銷。
- 同範圍輪替仍用 `rotate`，不需申請單。

## 暫停、Project 狀態與離職（CG-07、CG-08、CG-11）

| 方法與路徑 | Body | 回應 | 權限 |
| --- | --- | --- | --- |
| POST `/projects/{project_id}/keys/{key_id}/suspend` | `reason` | 200 Key | `key.suspend` |
| POST `/projects/{project_id}/keys/{key_id}/resume` | `reason` | 200 Key | `key.suspend` |
| POST `/projects/{project_id}/keys/{key_id}/claim` | `owning_team`（選用，預設不變） | 200 Key，負責人改為呼叫者 | `key.issue` 且涵蓋該 Key 範圍 |
| PUT `/projects/{project_id}/status` | `status`、`reason` | 200 Project | 平台管理者 |
| POST `/actors/{actor_id}/offboard` | `reason` | 200 `{"revoked_sessions":n,"revoked_assignments":n,"handover_keys":n}` | 平台管理者 |

- 恢復只適用於暫停中的 Key；因交接逾期而暫停的 Key 須先接手才能恢復。
- Project 狀態轉換：`active ↔ suspended`、`active|suspended → archived`。`archived` 不可回復，同時撤銷全部 Key（原因碼 `project_archived`）。
- `offboard` 依序撤銷會話、撤銷該操作者全部角色指派、把 `owner_actor_id` 為該操作者的有效 Key 設為 `handover_state:pending`、`handover_due_at = now + 14 天`，並發出 `key.handover_pending`。重送結果相同。
- 交接逾期：暫停 Key（原因 `handover_overdue`），`handover_state:suspended_pending`；再 30 天撤銷（原因 `handover_abandoned`）。

## 複核與閒置（CG-12、CG-13）

| 方法與路徑 | Body | 回應 | 權限 |
| --- | --- | --- | --- |
| GET `/key-reviews` | 選用 `project_id`、`workspace_id`、`status`（`due`、`overdue`、`done`） | 200 `{"reviews":[KeyReview]}` | `key.review` 或 `audit.read` |
| POST `/projects/{project_id}/key-reviews/{review_id}/attest` | `outcome`（`keep`、`revoke`）、`note` | 200 KeyReview | `key.review`，所屬範圍 |

- 每個有效譜系一筆待複核項目，週期依環境（設定值，預設 `prod` 90 天、`non_prod` 180 天，未指定環境視為 `prod`）。到期前 14 天發出 `review.due`。
- `outcome:revoke` 撤銷該譜系所有有效 Key，原因碼 `review_revoked`。
- 到期後寬限 14 天未確認：暫停（原因 `review_overdue`），發出 `review.overdue`。
- 閒置以 `coalesce(last_used_at, created_at)` 計算，門檻見規格 CG-13；暫停原因 `idle`。每個門檻每支 Key 只發一次事件，Key 再次使用後重置。
- 稽核匯出新增 `key_review` 事件類別。

## 外洩通報與 Key 格式（CG-14、CG-15）

| 方法與路徑 | Body | 回應 | 權限 |
| --- | --- | --- | --- |
| POST `/security/leaked-tokens` | `{"token":"…","source":"…"}` | 200 `{"matched":true,"key_id":"…","project_id":"…"}` 或 `{"matched":false}` | `key.leak.report` |

- 也接受節點 token 前綴的格式，但本規格只處理 Project Key；其他前綴回 `matched:false`。
- 稽核保存 token 的雜湊前 8 碼、來源與結果，不保存原始 token。
- 新格式：`gw_project_` + base64url(32 bytes) + `_` + base62(CRC32(body))，長度固定。`token_format` 記錄 `v1` 或 `v2`；雜湊與比對方式不變。
- 提供檢查碼驗證的正規表示式與範例給 secret scanning 規則使用，放在契約附錄。

## 成本與流量（CG-16–CG-18）

- `GET /costs` 新增篩選 `key_lineage_id`，`entries` 新增 `key_id`、`key_lineage_id`；新增 `group_by=key_lineage` 讓 `totals` 依譜系分組。遷移前的明細兩個欄位為 `null`。
- `PUT /projects/{project_id}/keys/{key_id}/cost-alerts/{currency}`：`{period,warning_micros}`，以該 Key 的譜系儲存；權限 `budget.write`。`DELETE` 移除。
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
  "project_id": "…",
  "workspace_ids": ["…"],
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
- 訂閱：`PUT /event-subscriptions/{id}` `{url,event_types,project_id?,enabled}`；建立時回傳一次 `secret`。`POST /event-subscriptions/{id}/rotate-secret` 回新 secret，舊 secret 24 小時內並行簽章。`GET /event-subscriptions/{id}/deliveries`、`POST /event-deliveries/{id}/redeliver`。權限 `event.subscription.write`。
- 簽章標頭：`X-Gateway-Event-ID`、`X-Gateway-Event-Timestamp`（Unix 秒）、`X-Gateway-Signature: v1=<hex(HMAC-SHA256(secret, timestamp + "." + body))>`。收端應拒絕與現在相差超過 300 秒的時間戳，並以事件 ID 去重。
- 投遞：2xx 視為成功；其他狀態或逾時（10 秒）以 30 秒起、倍增、上限 1 小時重試，累計 24 小時後標為 `dead`。
- 訂閱 URL 須為 `https`；本機測試可用設定允許 `http://127.0.0.1`。

## 治理設定（CG-23）

`GET/PUT /governance-settings`，權限 `governance.settings.write`（讀取需 `settings.read`）。欄位與預設：

| 欄位 | 預設 |
| --- | --- |
| `non_prod_max_days` | 30 |
| `rotation_overlap_default_days`、`rotation_overlap_max_days` | 14、90 |
| `legacy_expiry_backfill_days` | 90 |
| `request_ttl_days` | 7 |
| `handover_suspend_days`、`handover_revoke_days` | 14、30 |
| `review_prod_days`、`review_non_prod_days`、`review_grace_days` | 90、180、14 |
| `idle_prod_notify_days`、`idle_prod_suspend_days` | 90、120 |
| `idle_non_prod_notify_days`、`idle_non_prod_suspend_days` | 30、45 |
| `metadata_required_from` | `null`（未啟用） |

## 指標（CG-22）

新增 `gateway_rate_limited_total{project}`、`gateway_keys_suspended{project,reason}`、`gateway_event_outbox_pending`、`gateway_event_deliveries_total{result}`。暫停 Key 數按 Project 與暫停原因碼彙總。不得使用 `key_id` 或 `lineage_id` 作為標籤。

## 相容性

| 變更 | 影響 | 處理 |
| --- | --- | --- |
| 可見範圍加上譜系 | 同 Project 不同 Key 之間，相同使用者的新任務不再互相可見；冪等範圍縮小到譜系 | G1 上線即生效。需要舊行為的 Project 由平台管理者開啟過渡旗標，最長 180 天。遷移前任務不受影響。 |
| 中繼資料必填 | v1 建立 Key 未帶新欄位時，在強制日期後回 400 | 強制日期前以 `Deprecation` 標頭警示；日期由平台公告並寫入治理設定。 |
| `prod` Key 必須申請 | 直接核發 `prod` Key 回 403 | 只影響帶 `environment:"prod"` 的新請求；未帶環境的請求在強制日期前照舊。 |
| 新錯誤碼與排隊原因 | `credential_suspended`、`project_suspended`、`rate_limited`、`approval_required`、`self_approval_forbidden`、`metadata_required`、`key_concurrency_exhausted` | 純新增。客戶端應把未知錯誤碼視同同狀態碼的通用錯誤。 |
| 舊 Key 補期限 | 原本永久有效的 Key 在 90 天後失效 | 部署前通知 credential custodian；G2 起排程發出 `key.expiring`；交接指南列出輪替步驟。 |

升級順序：先讓所有 Gateway 實例升到能讀新欄位的版本，再開啟會寫入新狀態的功能（暫停、申請單、流量限制）。退回時新欄位保留，舊版忽略；已暫停的 Key 在舊版上會恢復可用，退回前須評估。
