# 契約與實作清冊

供[任務分工](tasks.md)與 AT-01 使用。下表列出現行實作入口，行為以[介面設計](interfaces.md)為準。Go 檔名未註明目錄時均指 `internal/gateway/`。

| 批次 | 現行入口 | 核對與修改範圍 |
| --- | --- | --- |
| B0 | [HTTP v1](../../../contracts/http-v1.md)、[OpenAPI](../../../contracts/openapi-v1.json)、[消費端授權](../../../contracts/agent-consumers.md)、[A2A](../../../contracts/a2a.md) | 逐一比對握手、授權、狀態、管理操作、Agent Card 與任務網址。盤點所有依全域別名或 Key 推導單一專案的測試資料 |
| B1 | [Flyway](../../../db/migrations/)、db/embed.go、internal/testdb | V1 的 Project、Key，V10 的消費端、發布與別名，以及 V11 起任務、產出物、回呼與工作流引用。可整併初始結構，驗證複合外鍵和唯一性 |
| B1 | [身分解析](../../../internal/gateway/consumer_identity.go)、consumer_identity_admin.go、key_format.go、key_requests.go、key_rotation.go、key_suspend.go、key_leaks.go | Workspace Key 與逐專案授權。同步核發、審核、輪替、停用、外洩通報與稽核 |
| B1～B2 | [專案狀態](../../../internal/gateway/project_status.go)、scopes.go、workbench_publications.go、publication_store.go、publication_alias_test.go | 封存單一專案不得撤銷其他專案共用的 Key。分離 Project、Agent、Group 開關與授權，收斂別名唯一範圍 |
| B2 | [協定路由](../../../internal/gateway/protocol_routes.go)、publication_directory.go、protocol_service.go、invocation.go、dispatch_remote.go | 目錄只列有效目標，空清單無法判斷停用原因。以 consumer_availability.go 和 consumer_availability_status.go 核對握手與狀態，服務端逐次重驗。核對內嵌、遠端、工作流、工具及既有任務的授權 |
| B3 | [Go](../../../sdks/go/)、[Java](../../../sdks/java/)、[Node.js](../../../sdks/node/) | 從 client.go、CorgiClient.java、src/client.ts 及各自 admin 模組追查。覆蓋目錄、別名、名片與直接 HTTP 入口。保留通用 A2A，隔離 Corgi 身分與狀態 |
| B3 | [Key 管理](../../../ui/admin/src/keys/keys.tsx)、ui/admin/src/api.ts、ui/packages/design-system、ui/scripts | 核對 Workspace Key 畫面、授權摘要、管理權限、專案與發布目標開關及雙瀏覽器案例 |
| B4 | [串接指南](../../../docs/guides/consumer-integration.md)、[範例](../../../examples/)、[整合](../../../integration/README.md) | 每批同步維護各語 README、embedded、customer-assistant、consumer-rate-limit 與 stem-demo。核對 workbench、A2、A4、governance、project_status_test.go、agent-gateway/interop 與打包資料 |
| B5（未開放） | [子專案決策](../../adr/0010-subproject-fork.md)、專案建立與發布、三語 SDK | 核對複製清單、單層關係、獨立發布身分、授權與冪等性，不開發預算功能 |

## PA01 · AT-01 追查結果

`cf24c94` 的差異盤點已由 B1～B4 實作取代。依[儲存與管理](storage.md)核對資料庫、核發與發布交易，依[呼叫端](clients.md)核對三語 SDK、管理台與整合案例。測試名稱、工具版本與結果見[逐項證據](verification.md#逐項證據)。

以下 P 代表 `/v1/projects/{project}`。Corgi 專案資料與目錄須使用 Workspace API Key。獨立 A2A 可經核准的完整網址直接連線。

### PA02 使用的判定表

| 輸入或回應 | 可見範圍與本機結果 | 新送件 |
| --- | --- | --- |
| 各送一項 projects，尚未回覆 | HANDSHAKING，等待逾時只結束等待者 | 本機擋下 |
| 200 projects 命中 index | 綁 workspace.id、正式 id、permissions，立即 GET P/availability。收到有效快照才 AVAILABLE | 僅限可用且具 invoke 的目標 |
| 200 errors[].code=project_inaccessible 或後續 404 同碼 | 該項 UNAUTHORIZED，隱藏 ID、名稱及目標。401 無效 Key 則全部 UNAUTHORIZED | 本機擋下 |
| 403 target_disabled 或 project_suspended | 前者只失效該目標，後者整個專案 SUSPENDED。enabled 保留自身設定，available 依上層重算 | 舊快取可抵達 Gateway，執行零次。已知拒絕後本機擋下 |
| 快照達 90 秒、恢復、舊版晚到 | UNAVAILABLE，收到新有效快照才恢復。依專案排除舊版，先通知專案再通知變動目標 | 不重播，恢復後只允許新請求 |

其餘錯誤、版本與角色依[介面](interfaces.md)、[狀態機](sdk.md)和[管理權限](admin.md)。消費端使用 `P/mcp`。啟用 OAuth 時依 [MCP 契約](../../../contracts/mcp.md)核對專案資源中繼資料。Worker MCP 使用節點身分。
