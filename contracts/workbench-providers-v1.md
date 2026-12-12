# Provider、模型與 Workspace 授權

Provider ID 為全域識別碼。模型以 `provider_id` 和 `model_id` 的組合識別，例如 Atlas 與 Boreal 各自有 `summary-v1`。Workspace 授權以 Workspace ID 為單位，涵蓋該 Workspace 所屬 Projects。模型可用須同時滿足 Provider 啟用、模型啟用、模型出現在最近成功清冊、連線可用及 Workspace 目前獲准。

| 方法與路徑 | 動作 | 請求與回應 |
| --- | --- | --- |
| `GET /v1/admin/providers` | `provider.read` | `200 {"providers":[…]}` |
| `PUT /v1/admin/providers/{provider_id}` | `provider.settings.write` | 設定 `kind`、`name`、`endpoint`、`enabled`、`expected_version` 與選用 `credential`，回 `200 Provider` |
| `GET /v1/admin/providers/{provider_id}/models` | `provider.read` | `200 {"models":[…]}`，含 `enabled` 與 `present` |
| `PUT /v1/admin/providers/{provider_id}/models/{model_id}` | `provider.settings.write` | `{"enabled":false}`，回 `200 Model` |
| `POST /v1/admin/providers/{provider_id}/sync` | `provider.settings.write` | 空本文或 `{}`，回 `200 Provider`，以上游同步狀態反映結果 |
| `GET /v1/admin/workspaces/{workspace_id}/provider-grants` | `provider.grant.write` | `200 {"grants":[…]}`，每筆含 `workspace_id`、`provider_id`、`enabled` |
| `PUT /v1/admin/workspaces/{workspace_id}/provider-grants/{provider_id}` | `provider.grant.write` | `{"enabled":true}` 授權，`{"enabled":false}` 撤權，回 `200 Grant` |
| `GET /v1/admin/workspaces/{workspace_id}/models` | `agent.write` | `200 {"models":[{"provider_id":"atlas","model_id":"summary-v1"}]}` |

未驗證回 `401 unauthenticated`，沒有動作權限回 `403 forbidden`，目標超出範圍或不存在回 `404 not_found`。建立 Provider 傳 `expected_version:0`，後續更新傳目前版本。已變更的版本或 Provider 種類回 `409 version_conflict`。管理者寫入時可設定 Bearer 憑證，傳空字串清除。端點變更時清除舊憑證，允許同時提交新憑證。所有回應只提供 `credential_configured`。Grant 寫入以 Workspace、Provider、操作者與 `granted`／`revoked` 留下稽核。

Provider 路由透過 Gateway session 逐次核對動作與 Workspace 範圍。AI manager 可讀全域清冊並在獲准範圍變更 grant。Workspace 的 Agent 管理者可讀取該 Workspace 的可選模型。

Rudy 首次接入由獨立草稿持有端點與憑證，具名啟用後才在本目錄建立 `openai_compatible` Provider。客服模型綁定與平台驗證配額見 [Rudy Gateway v1](rudy-gateway-v1.md)。

## 探索與同步

- `openai_compatible` 接受 API 基底 URL，例如 `https://models.example.com/v1`。探索使用 `GET /models`，讀取 `data[].id`。相容端若回 `has_more:true`，Gateway 以 `last_id` 或當頁末項的 ID 作為同端點的 `after`，直到讀完。受管模型送到該基底的 `/chat/completions`。
- `mcp_manager` 使用獨立的 Manager MCP 契約，見下節。Gateway 定期刷新，目錄成功後 Manager 可用期限為 90 秒。失敗的刷新立即使 Manager 停止接受新調度。重新連線後，成功讀完相同或更新的 revision 便恢復可用。
- Provider 或模型全域停用，以及撤回 Workspace grant，即時影響授權。首次發現的模型預設啟用，之後同步保留人工設定。清冊消失的項目改為 `present:false`，再出現時沿用原啟停設定。
- 探索限時 10 秒，最多 32 頁、每頁 1 MiB、合計 4,096 筆。完整且驗證通過的清冊才更新。失敗保留最近成功清冊與 `last_sync_success_at`，並記錄 `sync_status:failed`、嘗試時間及固定的 `sync_error_code`。OpenAI 相容端遇到暫時性探索失敗時，仍可使用已驗證的最近成功清冊。憑證遭拒、端點或憑證變更後，須有新一次成功同步才可用。較舊的並行同步無法覆蓋較新的嘗試或設定版本。

## 模型別名和後端重查

`superadmin` 可使用 `PUT /v1/admin/providers/{provider_id}/models/{model_id}` 登錄模型，例如：

```json
{
  "name": "公司摘要模型",
  "enabled": true,
  "provider_model": {"provider_id":"atlas","model_id":"summary-v1"}
}
```

別名固定指向指定的 Provider／Model，使用 `gateway` 出口。更新別名時須送同一組 `provider_model`。模型沿用 Project 的政策、節點就緒條件、模型額度、費率與收據。

Workspace Agent 的分配、送件、領件與上游送出都重查目前的 Provider 和 grant。撤權後送件回 `403 policy_denied`，未領件工作停止派出，執行中的工作進入現有的取消／回收流程。送出許可與撤權共用交易鎖。撤權前已取得許可的模型呼叫可能已在途，保留原收據及對帳狀態。其他 Workspace 的 grant 各自生效。

Agent／Group 在相同 Gateway 交易中呼叫 `op.requireProviderModel(scope, ref)`。呼叫端提供已驗證的 Workspace／Project 及 Agent 固定的 `ProviderModelRef`，在寫入綁定、選擇每次 attempt 與放行送出時重查。該函式以 `404` 隱藏不存在或父子範圍不符的 Project，以 `403 policy_denied` 拒絕不可用的模型。授權查詢與 PW05 的 grant 異動共用 Gateway 交易鎖。

## MCP Manager 協定

使用 MCP `2026-07-28` 的 Streamable HTTP。Gateway 只連線到設定的 MCP URL，使用該 Provider 專用 Bearer 憑證。HTTP 重新導向會被拒絕。Manager ID 必須等於 Provider ID。`server/discover` 的 `capabilities.extensions["com.github.whippet.corgi/model-provider"]` 須宣告 `{"version":1,"manager_id":"boreal"}`，並在 `supportedVersions` 包含 `2026-07-28`。Gateway 在每次請求的 `_meta` 宣告同一 extension 與 `version:1`。節點報到與既有 MCP 工具服務各自沿用原憑證及契約。 [MCP 伺服器探索](https://modelcontextprotocol.io/specification/2026-07-28/server/discover)

| JSON-RPC method | Params | 同步結果 |
| --- | --- | --- |
| `corgi/models/list` | `manager_id`，續頁帶 `cursor` | `{"resultType":"complete","manager_id":"boreal","revision":2,"models":["summary-v1"]}`，有下一頁時附 `nextCursor` |
| `corgi/models/chat` | `manager_id`、已確認的 `revision`、Chat Completions `request` 物件 | `resultType:"complete"`、相同 `manager_id` 和 `revision`、Chat Completions `response` 物件，含可取得的 `usage` |

清冊可一併回傳整數 `max_workers` 與 `busy_workers`，代表整個 Manager 程序的並行推論上限及取樣時正在處理的數量。兩欄須成對，上限為正數，忙碌數介於零與上限。Gateway 在成功同步時更新 Provider 的同名欄位，取樣時間可參照 `last_sync_success_at`。容量變動沿用原清冊 revision。

所有清冊頁的 Manager ID 與正整數 revision 須相同。同 revision 重送相同模型集合會更新成功時間，較舊 revision 或同 revision 異內容會留下 `manager_revision_conflict`。Manager 應在送出模型請求前核對身分、revision 與模型，並執行一次非串流 Chat Completions。Gateway 為 request 設定綁定的模型 ID，使用既有模型帳本決定用量上界與記錄結果。已放行的 MCP 呼叫若逾時、連線中斷或回覆無法驗證，保留 `unknown` 供對帳。

## `outbound` 連線模式

`mcp_manager` Provider 可設定 `connection_mode: "outbound"`（預設 `inbound`，即上節行為）。`outbound` 的 `endpoint` 須省略，Gateway 不做背景同步，也不連出；推論供應服務以管理端核發的 Bearer token 主動開 session（`/v1/model-providers/{provider_id}/sessions`），帶清冊與 `max_workers`／`busy_workers`，並以心跳維持可用（最後一次心跳後 60 秒內可用）。推論採「提供、接受」兩段式：`state` 的 `offers` 只含 `call_id` 與期限，服務以 `accept` 取得推論正文，再以 `result` 提交結果。未被接受前的失敗為 `not_sent`，接受後逾時或斷線為 `unknown`；服務可回報 `not_sent`、`upstream_failed`、`unknown`，分別對應 `not_sent`、`failed`、`unknown` 收據。憑證以 `POST …/credentials`、`…/rotate`、`DELETE …/credentials/{credential_id}` 核發、輪替與撤銷，Gateway 只保存雜湊，`mtls` 為保留值。Provider 回應新增 `connection_mode`、`connection_state`、`transport`、`last_seen_at`、`session_epoch`。細節見 [節點 session v1](node-sessions-v1.md#推論供應反向呼叫)。

## 重跑驗收

- `go test ./contracts ./runtime ./internal/gateway`
- 專用 PostgreSQL 設定 `GATEWAY_TEST_DATABASE_URL` 後執行 `go test -race -count=1 ./internal/gateway -run 'TestPostgresProvider'`。
- 使用 Atlas、Boreal、兩個 Workspace 和撤權案例。對照兩類來源的同名模型、人工停用、成功後同步失敗、跨 Workspace 隔離與新綁定／派工拒絕。 [調度 fixture](fixtures/single-track/dispatch.json) · [RBAC fixture](fixtures/project-workbench/rbac/workbench.json)

## 模型批次啟停（I2）

兩個端點都要求具名 human 與全域 `provider.read`，apply 另需全域 `provider.settings.write`。每批同一 Provider，1 至 100 個不重複的模型，結果按輸入順序。兩者皆不呼叫上游、不核發憑證、不改 Workspace 授權。

`POST /v1/admin/providers/{provider_id}/model-changes/preview`

```json
{"items":[{"model_id":"summary-v1","enabled":false}]}
```

200 回應範例

```json
{"preview_id":"preview-1","expires_at":"2026-12-12T00:10:00Z","items":[{"model_id":"summary-v1","enabled":false,"current_enabled":true,"present":true,"observed_version":3,"impact_complete":true,"can_apply":true,"dependencies":[{"kind":"agent","agent_id":"a"},{"kind":"assignment","workspace_id":"w","project_id":"p","agent_id":"a"},{"kind":"user","workspace_id":"w","project_id":"p","user_id":"u"},{"kind":"grant","workspace_id":"w"},{"kind":"rudy"}]}]}
```

依賴為公司 Agent（`platform.policy.write`）、專案分配（`agent.write`）、未結案模型任務的使用者（`settings.read`）、有效 Workspace grant（`provider.grant.write`）與現行 Rudy 客服綁定（`provider.settings.write`）。只列可見識別碼。缺少完整讀權時一律回 `impact_complete:false`，未知部分不提供數量，禁止套用。預檢有效 10 分鐘，綁定操作者、來源、模型與目標值。`observed_version` 是模型啟停、清冊存在狀態或配置變動時遞增的獨立版本，與 Provider 的 expected_version、模型費率使用的 version 分開。

`POST /v1/admin/providers/{provider_id}/model-changes/apply`

```json
{"preview_id":"preview-1","items":[{"model_id":"summary-v1","enabled":false,"observed_version":3,"idempotency_key":"change-1"}]}
```

200 回應範例

```json
{"items":[{"model_id":"summary-v1","status":"succeeded","version":4,"replayed":false}]}
```

每項獨立交易與稽核。成功的 version 為異動後的 observed_version。每位操作者每項使用不同 Identifier 作為冪等鍵。逾時以同鍵同內容重送取回已提交結果（replayed 為 true），已完成項不再執行。只選未完成項重試。非成功項附 reason_code。

- `conflict` 的 `preview_expired`、`version_conflict`、`impact_changed` 需重新預檢並使用新鍵。鍵與原內容不同回 `idempotency_conflict`。
- `failed` 的 `model_unavailable` 表示啟用時來源或清冊不可用，修復後重試。純 node_direct 不依賴上游清冊。
- `not_executed` 的 `not_found` 表示找不到本人的對應預檢項，`forbidden` 表示影響無法完整取得或權限不足。

無效本文、重複模型或鍵回 400，未登入 401，缺動作或非具名 403，預檢來源或模型不存在 404。批次中途失去身分或權限、伺服器錯誤時，先前提交仍有效，重新驗權後用原鍵查回。

更換 inbound MCP 端點會清除原 Manager revision，保留上次成功時間並等待重新同步。outbound 重連後由新 session 回報 transport，回報前為 null。

手動 sync 僅適用已啟用的 inbound（停用回 403，outbound 回 409）。outbound 建立後另行核發憑證，等候 session 宣告。連線與清冊狀態不代表實測成功。實測僅沿用有驗證額度與確認的 Rudy 流程。
