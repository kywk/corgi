# internal/gateway 模組導覽

本套件實作 Corgi Gateway 的核心 HTTP 路由、業務操作、排程與資料存取（Schema 由 `db/migrations/` 透過 Flyway 管理，本套件不含 DDL）。

核心結構以 `Gateway`（HTTP 入口與元件組裝，見 `gateway.go`）與 `operation`（請求上下文、授權檢查與交易操作）為中心，依業務領域以前綴分群：

| 檔名前綴 | 負責領域 |
| --- | --- |
| `gateway*` / `http*` / `protocol_service.go` | Gateway 初始化、HTTP 路由註冊、A2A / MCP 協議橋接 |
| `agent_*` | 公司 Agent 生命週期、資源庫（Agent Resources）、資源政策（Policy）與發布預檢 |
| `rudy_*` | Rudy 後台助理對話、私人歷程、隔離試跑（Sandbox）、模型診斷與套用預覽 |
| `workbench_*` | 專案工作台（Workspace ⊃ Project）、Provider 清冊、調度與發布演練 |
| `key_*` / `consumer_*` | 消費端 Key 核發申請、輪替、暫停、離職交接、外洩通報、費率與流量限制、事件出口 |
| `enterprise_*` / `admin_*` | 企業總覽、統計報表、審核待辦（Inbox）、稽核匯出、LDAP / OIDC 管理員授權 |
| `nodes*` / `session*` / `push*` | 節點就緒、對外常駐連線（WebSocket / 長輪詢）、Manager 席位與任務領件 |
| `remote_*` / `connector*` | 遠端 A2A Agent 登錄、名片檢核與上游連線器 |
| `linear_*` / `task*` / `artifact*` / `evaluation*` | 線性工作流、任務追蹤、產物儲存與品質評估 |
