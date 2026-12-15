# 為 Web 後端提供三語消費端 SDK，兼顧服務品質與抽換後路

雖然 [ADR-0002](0002-portable-agent-contracts.md) 與 [ADR-0006](0006-web-service-consumers.md) 確立了 Web 後端可僅用標準 HTTP 函式庫對接 A2A 1.0，不強迫綁定 Corgi 專屬 SDK，但在多語言產品團隊（Java、Go、Node.js）導入時，若各團隊自行實作 Agent Card 同源驗證、固定 `messageId` 冪等重試、429 `Retry-After` 退避、SSE 串流解析、補件續行、大檔簽章下載、OAuth 權杖自動續期，以及管理面消費端登錄與 Key 輪替，容易出現安全缺口或行為分歧。

因此本專案在 `sdks/go`、`sdks/java`、`sdks/node` 提供官方維護的三語消費端 SDK，定位為「標準 A2A 1.0 HTTP+JSON 便利封裝＋必要的 Corgi 執行與治理能力」：

## 決策與邊界

- **服務品質優先，同時保留抽換後路**：執行面核心（`Client` / `AgentClient`）預設走標準 A2A 1.0 HTTP+JSON 與標準 `Authorization: Bearer`，不依賴 Corgi 專屬標頭；同時支援以 `fromCardURL` 或 `fromHTTPBaseURL` 直接綁定目標，讓呼叫端不需依賴 Corgi 的 `/v1/projects/{project}/agents` 目錄即可切換至其他 A2A 1.0 相容服務。
- **納入必要的 Corgi 執行能力**：統一處理 `/v1/projects/{project}/agents` 授權分頁目錄、`/artifacts/download` 受保護大檔下載、Gateway 前置錯誤格式 `{"error":{"code","message"}}`（含 `429 Retry-After`）與 A2A 錯誤回應。
- **嚴格隔離管理面與執行面**：消費端登錄（`PUT /v1/admin/.../consumers/{id}`）、Workspace API Key 管理（`api-keys`）與正式環境申請審核（`key-requests`）獨立放在各語言的 `admin` 子模組（`sdks/go/admin`、`com.whippet.corgi.sdk.admin`、`@whippet/corgi-sdk/admin`），不混入日常執行期呼叫路徑。
- **安全預設與極簡依賴**：三語 SDK 預設停用自動重導向、強制驗證同源與 HTTPS（測試環境可顯式開啟 loopback HTTP）、絕不對 `400/401/403/404/409/-32602` 重試，並優先採用各語言標準庫 HTTP 用戶端降低導入衝突。
