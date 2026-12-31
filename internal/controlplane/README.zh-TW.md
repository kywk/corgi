# Control Plane HTTP

[English](README.md) | 繁體中文

以 `controlplane.New(controlplane.Config{...})` 建立 `http.Handler`。路由、JSON 請求與管理端回應 schema 來自 `contracts/openapi-v1.json`。契約更新後在專案根目錄執行 `go generate ./internal/controlplane` 和 `go test -race ./internal/controlplane/...`。

- `Directory` 可直接使用 `catalog.Store`。`PublicURL` 使用對外網址。`Consumer` 需以憑證解析 Workspace 及正式專案 ID，核對操作權限。API Key 可用 `KeyConsumer` 組合身分、Workspace 解析與權限服務。佈建限 Workspace API Key。
- `Subprojects` 必須由領域服務提供建立者權限、冪等與修訂檢查。單獨的 `catalog.Store` 缺少這些保證，亦無清單與改名介面。
- `Admin.Sessions` 使用 `identity.Admin`。反向代理須覆寫外部傳入的 `X-Forwarded-Proto`。登入由 `Login` 交換已建立的 session 和不透明 cookie 值。後續寫入需帶相同 Origin 及登入回應的 `X-CSRF-Token`。只支援部署 token 與 LDAP，沒有本地密碼。
- `Admin.Authorize` 必須核對 actor、操作、路徑、查詢及 body 中的範圍。依 operationId 將領域操作註冊至 `Admin.Operations`。可使用 `CatalogOperations`、`ReviewDecision`、`AuditEvents`、`SubscriptionOperations`。領域服務須回傳契約 DTO。未綁定的操作回 503。Key 寫入先核對修訂、譜系與細部授權，再用 `Command.ReplaceProjects` 同步專案權限。
- 管理操作與消費端子專案操作執行前，會在 context 放入稽核記錄器。領域儲存層在寫入交易的最後呼叫 `audit.Record`，內容不得含憑證。新增寫入操作時一併在 `TestEveryAdminWriteIsAudited` 加入呼叫。
- 執行端以 WebSocket 或長輪詢連入，處理程式在 `internal/scheduler/outbound`。
- 要給使用者看的拒絕原因以 `explain.New` 建立。代碼與原文集中在 [messages.go](../platform/explain/messages.go)。新增時同步契約的 `x-messages` 與管理台各語言的 `server.json`，測試會核對。`params` 只放原文已寫出的值，登入錯誤不得區分帳號是否存在。
- 未預期的錯誤回 500，並以 `operation` 與 `error` 寫入結構化日誌。回應不符契約時，日誌只記欄位位置，不含內容。
- 管理端的 JSON 回應在用戶端支援時以 gzip 傳送。靜態資產有預先壓縮的檔案時直接使用。
- `AdminDir` 只放公開靜態資產。`AdminBasePath` 設為 `/admin` 時只在該路徑提供 SPA。

## 執行入口

[程序組裝](../../cmd/corgi-gateway/control.go)綁定 API Key 探索、子專案、管理 token 及 LDAP 登入、工作區、專案、Agent 與群組、發布覆核、預算、稽核查詢、事件訂閱與投遞、節點認證、排程、成員與管理者帳號、Skill 與 Harness。管理操作以角色及操作範圍檢查，未授權操作會被拒絕。`TestConsoleActionsAreServed` 檢查契約的每個管理操作都有實作。
