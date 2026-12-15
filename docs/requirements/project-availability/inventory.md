# 契約與實作清冊

供[任務分工](tasks.md)與 AT-01 使用。下表列出開工前的實作入口，目標行為以[介面設計](interfaces.md)為準。Go 檔名未註明目錄時均指 `internal/gateway/`。

| 批次 | 現行入口 | 核對與修改範圍 |
| --- | --- | --- |
| B0 | [HTTP v1](../../../contracts/http-v1.md)、[OpenAPI](../../../contracts/openapi-v1.json)、[消費端授權](../../../contracts/agent-consumers.md)、[A2A](../../../contracts/a2a.md) | 逐一比對握手、授權、狀態、管理操作、Agent Card 與任務網址。盤點所有依全域別名或 Key 推導單一專案的測試資料 |
| B1 | [Flyway](../../../db/migrations/)、db/embed.go、internal/testdb | V1 的 Project、Key，V10 的消費端、發布與別名，以及 V11 起任務、產出物、回呼與工作流引用。可整併初始結構，驗證複合外鍵和唯一性 |
| B1 | [身分解析](../../../internal/gateway/consumer_identity.go)、consumer_identity_admin.go、key_format.go、key_requests.go、key_rotation.go、key_suspend.go、key_leaks.go | 由單一 Project 綁定改為 Workspace Key 與逐專案授權。同步核發、審核、輪替、停用、外洩通報與稽核 |
| B1～B2 | [專案狀態](../../../internal/gateway/project_status.go)、scopes.go、workbench_publications.go、publication_store.go、publication_alias_test.go | 封存單一專案不得撤銷其他專案共用的 Key。分離 Project、Agent、Group 開關與授權，收斂別名唯一範圍 |
| B2 | [協定路由](../../../internal/gateway/protocol_routes.go)、publication_directory.go、protocol_service.go、invocation.go、dispatch_remote.go | 現行目錄只列有效目標，空清單無法判斷停用原因。新增握手與狀態查詢，服務端逐次重驗。核對內嵌、遠端、工作流、工具及既有任務的授權 |
| B3 | [Go](../../../sdks/go/)、[Java](../../../sdks/java/)、[Node.js](../../../sdks/node/) | 從 client.go、CorgiClient.java、src/client.ts 及各自 admin 模組追查。覆蓋目錄、別名、名片與直接 HTTP 入口。保留通用 A2A，隔離 Corgi 身分與狀態 |
| B3 | [Key 管理](../../../ui/admin/src/keys/keys.tsx)、ui/admin/src/api.ts、ui/packages/design-system、ui/scripts | 取代單專案 Key 畫面，更新授權摘要、管理權限、專案與發布目標開關及雙瀏覽器案例 |
| B4 | [串接指南](../../../docs/guides/consumer-integration.md)、[範例](../../../examples/)、[整合](../../../integration/README.md) | 每批同步維護各語 README、embedded、customer-assistant、consumer-rate-limit 與 stem-demo。核對 workbench、A2、A4、governance、project_status_test.go、agent-gateway/interop 與打包資料 |
| B5 | [子專案決策](../../adr/0010-subproject-fork.md)、專案建立與發布、三語 SDK | 核對複製清單、單層關係、獨立發布身分、授權與冪等性，不開發預算功能 |

B0 先確認每項使用者、測試和文件去向。可從根目錄用 `git grep -nE '/v1/agents|/agents/|Project Key|project_key' -- contracts examples integration sdks ui/admin/src` 補查引用，逐項區分獨立通用協定與 Corgi 專屬入口。每次修改契約時重查，不等到 B4 才更新消費端。

## PA01 · AT-01 追查結果（cf24c94）

[儲存與管理附表](storage.md)追至 Flyway、核發與發布交易。[呼叫端附表](clients.md)追至三語與工作台。以下 P 為 `/v1/projects/{project}`。表內箭頭右側均為待實作設計，不能用來呼叫現行 Gateway。

| 主責 | 現行路徑與限制 | 交接契約與回歸入口 |
| --- | --- | --- |
| PA12 → PA21 | `auth.go` 的 gateConsumer → `resolveConsumer(token)` 一次取出 Project 與 principal。OpenAPI 有 GET /v1/agents，無握手、專案選擇及可用性 | 拆為驗 Key 譜系 → Workspace 內解析 ID 或 Slug → 重查授權與 principal。POST /v1/handshake 每項按 index 回應，GET /v1/projects 與 GET P 僅列可見範圍。OAuth 保留獨立協定綁定。改 agent-consumers.md、consumer_identity_test.go、openapi_test.go，AT-13/21/25 |
| PA21 | `protocol_routes.go` 僅在 publicBase 非空時註冊目錄與協定。`publishedAgents` → `effectivePublications` 已限 Workspace、Project、有效發布，再按 discover 過濾，回 items[].alias、card_url 與 next_cursor | GET P/agents 保留分頁並重綁游標。GET P/availability 另查完整授權快照，保留停用項目。無 discover 時 targets=[]，invoke 精確查詢只更新該別名。AT-21～23，workbench_fixture_test.go、interop |
| PA13 → PA21/22 | `publication_store.go` 跨專案查 alias 衝突。`publication_directory.go` 組 agents/{alias}，`internal/protocol/a2a/handler.go` 同樣固定根路徑。網址缺專案，並非目錄 SQL 無範圍 | 唯一性與名片同步改。P/agents/{alias}/ 下保留 .well-known/agent-card.json、http、a2a，supportedInterfaces、串流及任務連結保留部署前綴與正式 ID。同步 metrics.go 路徑歸類、publication_alias_test.go、a2a/handler_test.go、contracts/a2a.md、AT-14/24 |
| PA22 | `protocolRequest` → `protocolService.run/Send` → `invokePublished/invocationTarget` → `invocationMember`。共用 /mcp、OAuth metadata 與 challenge 也依賴隱含專案 | A2A 與 MCP tools/list、call、Tasks 均重驗路徑專案。invoke、resume 在受理交易查獨立開關與合格成員，內嵌、工作流、遠端不得改送。核對 invocation_postgres_test.go、dispatch_remote_test.go、workflows_postgres_test.go、mcp/handler_test.go、contracts/mcp.md、AT-23/24 |
| PA22 | `protocolTaskFrom` 已綁專案、consumer、principal，另檢查 p.enabled。`cancelPublished` 也經有效發布。`artifact_delivery.go` 慢讀後以 token 再解身分。`push_config.go`、`push_delivery.go` 另驗訂閱 | 讀取、Watch、取消、下載與推播均帶原專案及歸屬，重驗 read/cancel 等動作。營運停用只阻止新工作，不能破壞既有任務或讓撤權者繼續取件。artifact_delivery_test.go、push_test.go、AT-14/25 |
| PA01/42、PA41 | 正式 HTTP、OpenAPI、A2A 與消費端授權分散維護，協定路徑不全在 OpenAPI | PA01 統一寫 contracts/、串接指南、protocol_routes.go、http.go、gateway.go，PA22 負責 protocol_service.go 與協定 adapter。PA41 逐批同步 examples/、integration/（含 a2、a4、governance、project_status、agent-gateway/interop 與包裝清單），PA42 查核 AT-41/42 |

### PA02 使用的判定表

| 輸入或回應 | 可見範圍與本機結果 | 新送件 |
| --- | --- | --- |
| 各送一項 projects，尚未回覆 | HANDSHAKING，等待逾時只結束等待者 | 本機擋下 |
| 200 projects 命中 index | 綁 workspace.id、正式 id、permissions，立即 GET P/availability。收到有效快照才 AVAILABLE | 僅限可用且具 invoke 的目標 |
| 200 errors[].code=project_inaccessible 或後續 404 同碼 | 該項 UNAUTHORIZED，隱藏 ID、名稱及目標。401 無效 Key 則全部 UNAUTHORIZED | 本機擋下 |
| 403 target_disabled 或 project_suspended | 前者只失效該目標，後者整個專案 SUSPENDED。enabled 保留自身設定，available 依上層重算 | 舊快取可抵達 Gateway，執行零次。已知拒絕後本機擋下 |
| 快照達 90 秒、恢復、舊版晚到 | UNAVAILABLE，收到新有效快照才恢復。依專案排除舊版，先通知專案再通知變動目標 | 不重播，恢復後只允許新請求 |

其餘錯誤、版本與角色依[介面](interfaces.md)、[狀態機](sdk.md)和[管理權限](admin.md)。MCP 的專案選擇在原設計未指定，B0 建議採 P/mcp，PA21/22 串接前同步確認 OAuth 資源中繼資料位置與 challenge。獨立通用 A2A 及 Worker MCP 不套用 Corgi 握手。
