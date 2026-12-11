# 消費端串接指南

給要從自己的後端呼叫 Corgi Agent 的應用開發者。完整欄位與錯誤碼以 [HTTP v1 消費端](../../contracts/http-v1.md#消費端)、[消費端調度 v1](../../contracts/workbench-dispatch-v1.md) 與 [OpenAPI](../../contracts/openapi-v1.json) 為準；本文只說明串接順序與各狀態該怎麼處理。範例使用 `https://gateway.example.invalid/corgi` 與 `notes-summary` 等佔位值。

## 上線前向平台方確認

| 項目 | 由誰準備 | 確認方式 |
| --- | --- | --- |
| Workspace 與 Project | 平台管理者 | 對方告知 `workspace_id`、`project_id`；請求本身不帶這兩個欄位。 |
| Project Key | 具 `key.issue` 的管理者核發；`prod` Key 須另一位管理者核准 | 一次性憑證直接存進後端的機密設定，不放前端、不寫日誌。記下到期日。 |
| 已發布的目標 | 平台管理者發布 Project 清冊 | 用 Key 呼叫 `GET /v1/targets`，回傳的 `targets` 含要用的 Agent 或 Group。 |
| 執行端在線 | 平台方的節點與模型 | 送一筆合成任務，確認在預期時間內離開 `queued`。 |

`GET /v1/targets` 回 revision `0` 與空陣列代表 Project 尚未發布；清單少了某個目標，通常是未發布、已停用，或 Project 政策、Provider 授權不允許其模型。這些都要請平台方處理，消費端無法自行修正。

客服產品各用獨立的 Project、Agent 分配與 Project Key。請平台方發布強制載入的客服平台 Harness，停用所有工具，並只委派使用 Project 領域 Skill。宿主送件前先遮罩個資，收到結果後依 CA-3 schema 和查詢候選白名單驗證，再顯示回覆或依 `handoff` 轉真人客服。 [客服設定範例](../../examples/customer-assistant/README.md)

## 呼叫流程

每次請求都帶兩個標頭：`Authorization: Bearer <project_key>` 與 `X-Gateway-User-ID`（你的後端已驗證的終端使用者 ID）。同一任務的後續查詢、續行與取消必須使用同一使用者，否則回 `404`。

1. **探索**：`GET /v1/targets`，快取結果並記下 `publication_revision`；revision 改變時重新讀取。
2. **送件**：`POST /v1/tasks`，body 只能有 `target`、`input`、`idempotency_key` 三個欄位。`idempotency_key` 由你產生並與業務請求一對一（例如表單送出 ID）；網路逾時或 5xx 時用同一個鍵與同一內容重送，會拿回原 `task_id`，不會重複建立。
3. **追蹤**：輪詢 `GET /v1/tasks/{id}`，建議從 2 秒起逐步拉長到 30 秒。Group 目標的回應另含 `dispatch`，記錄實際選到的 Agent、Provider 與模型。
4. **取結果**：`status` 為 `succeeded` 後呼叫 `GET /v1/tasks/{id}/result`。回傳的是**結果參照**（`result_ref`），內容格式由 Agent 與宿主的業務契約決定；若 Agent 把結果寫回你的系統，以參照到你那邊讀取。
5. **補件／取消**：`waiting_input` 時以 `POST /v1/tasks/{id}/resume` 送出補充的 `input` 與新的 `idempotency_key`；不再需要時 `POST /v1/tasks/{id}/cancel`。

```http
POST /v1/tasks
Authorization: Bearer <project_key>
X-Gateway-User-ID: user-1
Content-Type: application/json

{"target":{"type":"agent","id":"notes-summary"},"input":{"text":"請摘要這則筆記。"},"idempotency_key":"notes-1"}
```

`input` 的結構由 Agent 決定，請向 Agent 負責人取得範例；Gateway 只要求它是 JSON。

## 任務狀態與處理

| `status` | 意義 | 消費端動作 |
| --- | --- | --- |
| `queued` | 已受理，等待派工 | 繼續輪詢；依 `reason_code` 判斷是否需要通知平台方（見下表）。 |
| `running` | 執行端已領件 | 繼續輪詢。 |
| `waiting_input` | Agent 需要補件 | 向使用者取得資料後 `resume`。 |
| `cancelling` | 取消中 | 等待轉為 `cancelled`。 |
| `succeeded` | 完成 | 讀取結果參照。 |
| `failed`／`cancelled` | 終態 | 依 `reason_code` 顯示訊息；要重試請用新的 `idempotency_key` 重新送件。 |

排隊原因（`queued` 時的 `reason_code`）：

| 原因 | 意義 | 建議 |
| --- | --- | --- |
| `capacity_exhausted`、`project_concurrency_exhausted`、`key_concurrency_exhausted` | 席位或併行上限已滿 | 正常尖峰，繼續等；長時間不退再通知平台方調整上限。 |
| `no_eligible_node` | 沒有符合資格的執行端在線 | 通知平台方確認節點。 |
| `model_not_ready` | 指定模型的供應端未就緒 | 通知平台方確認 Provider 連線。 |
| `resource_policy_host_not_ready` | 執行端尚未申報或未獲核准 Agent 資源政策要求的能力 | 通知平台方核對節點申報與部署核准。 |
| `model_budget_exhausted`、`model_cost_route_unavailable` | Project 模型額度用盡，或路由無法依成本預算計費 | 通知平台方調整預算或路由。 |

建議為 `queued` 設定業務上可接受的等待上限（例如 10 分鐘），逾時後提示使用者並附 `task_id` 回報平台方。

## 錯誤與重試

| HTTP／`error.code` | 處理 |
| --- | --- |
| `400 invalid_request` | 修正請求；常見原因是 body 多帶了欄位（如 `project_id`）。不要重試。 |
| `401 unauthenticated` | Key 無效、過期或撤銷。停止送件，改用平台方核發的有效 Key。 |
| `401 credential_suspended` | Key 被暫停。立即停止重試，恢復後以同一 Key、原使用者與原冪等鍵重送。 |
| `403 policy_denied` | 目標的模型或能力不符 Project 政策，請平台方處理。 |
| `403 project_suspended` | Project 暫停中，既有任務仍可查詢。 |
| `404 not_found` | 目標未發布或已停用，或任務不屬於這個使用者／Key 譜系。重新讀取 `/v1/targets`。 |
| `409 idempotency_conflict` | 同一鍵送了不同內容；換新鍵或改回原內容。 |
| `429 rate_limited` | 依 `Retry-After`（秒）等待後重送。 |
| `5xx`、網路逾時 | 以同一冪等鍵與內容指數退避重送。 |

遇到未列出的錯誤碼時依 HTTP 狀態處理。

## Key 期限與輪替

- 非正式環境 Key 預設最長 30 天（以平台治理設定為準），到期後所有請求回 `401`。上線前與平台方約定輪替負責人與提醒方式；平台方可訂閱 `key.expiring` 事件。
- 輪替時新舊 Key 在重疊期（預設 14 天）內都可使用，且屬同一譜系：新 Key 可查詢舊 Key 建立的任務，也可用原冪等鍵重送。分批切換部署，在舊 Key 的 `revoke_after` 前完成。
- 正式環境需要 `prod` Key，須走申請與另一位管理者核准，不能直接核發（`403 approval_required`）。

操作細節見[消費端 Key 治理操作](consumer-key-governance.md)與 [HTTP v1 Project Key 欄位與輪替](../../contracts/http-v1.md#project-key-欄位與輪替)。

## 可執行範例

- [自治內嵌範例](../../examples/embedded/README.md)：探索、送件、查詢、冪等重送與 Key 暫停後恢復的完整流程。
- [教室範例](../../examples/stem-demo/README.md)：網站後端以 Project Key 送題，外部 Manager 領件後把答案寫回網站。
- [Key 層級限流](../../examples/consumer-rate-limit/README.md)、[Key 成本](../../examples/consumer-costs/README.md)。
