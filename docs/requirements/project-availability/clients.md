# PA01 · AT-01 呼叫端清冊附表

[實作清冊](inventory.md) · [消費端指南](../../guides/consumer-integration.md) · [驗收證據](verification.md#逐項證據)

## 三語 SDK

| 主責 | 執行與管理入口 | 正式領取與負責人交接 |
| --- | --- | --- |
| PA31 [Go](../../../sdks/go/README.md) | `client.go`、`admin/workspace.go` | `IssueKeyRequest`、`ClaimKey` |
| PA32 [Java](../../../sdks/java/README.md) | `CorgiClient.java`、`admin/CorgiAdminClient.java`、`admin/ApiKey.java` | `issueKeyRequest`、`claimKey` |
| PA33 [Node.js](../../../sdks/node/README.md) | `src/client.ts`、`src/admin/client.ts`、`src/admin/types.ts` | `issueKeyRequest`、`claimKey` |

- Corgi 模式以 Workspace API Key 按專案並行握手，依 `index` 解析個別錯誤。成功後以正式 ID 取得快照，依[狀態機](sdk.md)決定是否送件。獨立 A2A 依受信任的完整名片或 HTTP 基底連線。
- `GET /v1/projects/{project}/agents` 只供有 discover 權限的 Key 使用。目錄為空不代表專案停用。僅具 invoke 時用 `availability?alias=` 查詢已知目標。
- 管理模組以具名會話操作。`issue` 用申請單 ID，成功只交付一次明文。`claim` 用譜系 ID，僅回傳 Key。唯讀清單的列號不可用於治理寫入。[管理契約](../../../contracts/http-v1.md#消費端治理管理路由)

## PA34 前端（ui/admin/src）

[Key 管理](../../../ui/admin/src/keys/keys.tsx)以 Workspace 載入，Project 只用來篩選。[申請](../../../ui/admin/src/keys/key-requests-api.ts)與[複核](../../../ui/admin/src/keys/key-review-api.ts)分別核對身分與範圍。[API](../../../ui/admin/src/api.ts)使用正式專案 ID，切換 Project、Agent 或 Group 時送目前 revision。409 重讀並保留焦點，不自動重送。[雙瀏覽器驗證](../../../ui/README.md#at-34-真實-gateway-驗證)

## PA41 範例與整合

| 入口 | 核對項目 |
| --- | --- |
| [內嵌](../../../examples/embedded/README.md)、[客服](../../../examples/customer-assistant/README.md) | 固定專案、主體與別名，送件後用原範圍查詢任務 |
| [流量限制](../../../examples/consumer-rate-limit/README.md)、[成本](../../../examples/consumer-costs/README.md) | 429、依專案與譜系查費用及警示 |
| [STEM](../../../examples/stem-demo/README.md) | 完整專案 URL、續行、串流與輪詢 |
| [三語接真實 Gateway](../../../integration/sdk_availability/README.md)、[標準協定互通](../../../integration/agent-gateway/interop/README.md) | 分別驗證 SDK 快照與直接呼叫時的 Gateway 即時授權 |
