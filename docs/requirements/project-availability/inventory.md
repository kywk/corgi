# 契約與實作清冊

> B5／PA51 已由[子專案 Q1–Q41](../subproject/spec.md) 接手。實作與驗收依[新工作包](../subproject/kickoff.md)，本頁其餘批次維持原範圍。

供[任務分工](tasks.md)與 AT-01 使用。下表列出現行實作入口，行為以[介面設計](interfaces.md)為準。Go 檔名未註明目錄時均指 `internal/gateway/`。

| 批次 | 現行入口 | 核對與修改範圍 |
| --- | --- | --- |
| 契約 | [HTTP v1](../../../contracts/http-v1.md)、[OpenAPI](../../../contracts/openapi-v1.json)、[消費端授權](../../../contracts/agent-consumers.md)、[A2A](../../../contracts/a2a.md) | 逐一比對握手、授權、狀態、管理操作、Agent Card 與任務網址。盤點所有依全域別名或 Key 推導單一專案的測試資料 |
| B1 | [Flyway](../../../db/migrations/)、db/embed.go、internal/testdb | V1 的 Project、Key，V10 的消費端、發布與別名，以及 V11 起任務、產出物、回呼與工作流引用。可整併初始結構，驗證複合外鍵和唯一性 |
| B1 | [身分解析](../../../internal/gateway/consumer_identity.go)、consumer_identity_admin.go、key_format.go、key_requests.go、key_rotation.go、key_suspend.go、key_leaks.go | Workspace Key 與逐專案授權。同步核發、審核、輪替、停用、外洩通報與稽核 |
| B1～B2 | [專案狀態](../../../internal/gateway/project_status.go)、scopes.go、workbench_publications.go、publication_store.go、publication_alias_test.go | 封存單一專案不得撤銷其他專案共用的 Key。分離 Project、Agent、Group 開關與授權，收斂別名唯一範圍 |
| B2 | [協定路由](../../../internal/gateway/protocol_routes.go)、publication_directory.go、protocol_service.go、invocation.go、dispatch_remote.go | 目錄只列有效目標，空清單無法判斷停用原因。以 consumer_availability.go 和 consumer_availability_status.go 核對握手與狀態，服務端逐次重驗。核對內嵌、遠端、工作流、工具及既有任務的授權 |
| B3 | [Go](../../../sdks/go/)、[Java](../../../sdks/java/)、[Node.js](../../../sdks/node/) | 從 client.go、CorgiClient.java、src/client.ts 及各自 admin 模組追查。核對配給、固定版本送件與心跳。保留通用 A2A，隔離 Corgi 身分與狀態 |
| B3 | [Key 管理](../../../ui/admin/src/keys/keys.tsx)、ui/admin/src/api.ts、ui/packages/design-system、ui/scripts | 核對 Workspace Key 畫面、授權摘要、管理權限、專案與發布目標開關及雙瀏覽器案例 |
| B4 | [串接指南](../../../docs/guides/consumer-integration.md)、[範例](../../../examples/)、[整合](../../../integration/README.md) | 每批同步維護各語 README、embedded、customer-assistant、consumer-rate-limit 與 stem-demo。核對 workbench、A2、A4、governance、project_status_test.go、agent-gateway/interop 與打包資料 |
| B5（未開放） | [子專案決策](../../adr/0013-subproject-agent-approval.md)、專案建立與發布、三語 SDK | 核對需求繼承與配給隔離、單層關係、獨立發布身分、授權與冪等性，不開發預算功能 |

## PA01 · AT-01 追查入口

依[儲存與管理](storage.md)核對核發與發布交易，依[呼叫端](clients.md)核對三語 SDK、管理台與整合案例。PA02 採用[開關與配給樣本](../../../integration/testdata/availability/README.md)，狀態判定見[心跳規則](../consumer-registration/heartbeat.md)，執行方式見[驗證入口](verification.md)。
