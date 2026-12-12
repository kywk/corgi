# 契約與實作清冊

供 AT-01、02、26 核對。從入口追到呼叫端、測試資料及打包內容，放行條件見[驗收矩陣](acceptance.md)。

| 邊界 | 現行實作與核對範圍 |
| --- | --- |
| 公開入口 | [路由](../../../internal/gateway/protocol_routes.go)依公開基底掛載選用目錄、別名名片、兩種 A2A 綁定及共用 MCP。核對[標準操作](../../../contracts/a2a.md)、部署前綴、管理靜態頁、獨立與內嵌設定。 |
| 身分 | [消費端契約](../../../contracts/agent-consumers.md)、internal/identity、consumer_identity_admin.go、auth.go。檢查 Key 譜系、OAuth 主體、撤權及跨範圍拒絕。 |
| 目錄與發布 | remote_agents.go、remote_sync.go、workbench_publications.go、publication_contract.go、publication_store.go。核對公司核准版、Workspace 授權、Project 分配、成員契約及[發布審查](../../../contracts/project-workbench-publication.md)。 |
| 執行與管理 | protocol_service.go、invocation.go、dispatch_remote.go、tasks.go、workflows.go、linear_definitions.go。保留管理追查、父子任務、報告、核准、資源租約與工具授權。對照 [HTTP v1](../../../contracts/http-v1.md)、[OpenAPI](../../../contracts/openapi-v1.json) 與 fixtures。 |
| 連線與工具 | internal/connector、cmd/connector、runtime、cmd/worker-mcp。分別驗證 [Worker 領件](../../../contracts/worker-mcp-v1.md)、[上游工具](../../../contracts/mcp.md)、消費端工具與隔離目的地。 |
| 持久化與治理 | [遷移](../../../db/migrations/)、db/embed.go、internal/testdb、artifact、event、governance、telemetry。核對空庫版本、成果期限、事件、預留、對帳與遮蔽。 |
| 產品與工作台 | examples/embedded、stem-demo、customer-assistant、流程與治理範例，ui/admin/src、ui/scripts。核對發布網址、範例輸入、使用者隔離、斷線、取消與工作追查。 |
| 整合與發布 | [分批入口](../../../integration/agent-gateway/README.md)、[全域整合](../../../integration/README.md)、三語用戶端、根導覽、docs/guides、deploy、CI 與容器。比較追蹤檔、未追蹤新增檔及實際封裝，排除私人部署資料。 |

固定根名片、單一根 RPC、私有通用任務及獨立結果取件、自填使用者身分均已退出消費端契約。核銷時檢查動態路徑、範例、產生碼及部署設定，不提供別名轉址。管理端任務讀取、別名基底下的標準相對路徑、內部儲存參照及已合併遷移各有獨立用途。
