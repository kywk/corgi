# Corgi 文件

[English](README.md) | 繁體中文

英文版的指南、規格與契約說明放在 [docs/en](en)，路徑與中文版相同。各目錄的 README 則以 `README.md` 為英文，`README.zh-TW.md` 為中文。

## 使用與串接

| 文件 | 內容 |
| --- | --- |
| [串接指南](guides/consumer-integration.md) | 探索、送件、串流、重送與驗證 |
| [Go](../sdks/go/README.zh-TW.md)、[Java](../sdks/java/README.zh-TW.md)、[Node.js](../sdks/node/README.zh-TW.md) SDK | 安裝、方法與錯誤處理 |
| [消費端 CLI](../cmd/corgi/README.zh-TW.md) | 從終端機探索、送件與驗證回條 |
| [A2A 送件範例](../examples/consumer-a2a/README.zh-TW.md)、[MCP 範例](../examples/consumer-mcp/README.zh-TW.md) | 可執行的程式 |
| [子專案佈建](guides/subproject-consumer.md)、[租戶隔離範例](../examples/subproject-provisioning/README.zh-TW.md) | 為每個租戶分開任務 |

## 管理專案與 Agent

| 文件 | 內容 |
| --- | --- |
| [新專案設定](guides/new-project.md) | 從工作區到可呼叫的 Agent |
| [發布 Agent 或 Group](guides/agent-publication.md) | 送審、核准與停用 |
| [Skill 與 Harness](guides/agent-resources.md) | 掛載、確認與撤銷 |
| [Access Client](guides/consumer-registration.md)、[API Key 生命週期](guides/consumer-key-governance.md) | 建立身分、輪替與撤銷金鑰 |
| [執行監控](requirements/agent-monitoring/spec.md) | 即時負載、效能比較與任務歷程 |

## 接入 Agent

| 文件 | 內容 |
| --- | --- |
| [上游整合指南](guides/upstream-agent-integration.md) | 連線方式、`corgi-bridge` 與工頭派工 |
| [外連 Agent 的網路設定](guides/outbound-sessions-deploy.md) | 代理、重連與多副本 |
| [OpenCode](../examples/upstream-opencode/README.zh-TW.md)、[Pi](../examples/upstream-pi/README.zh-TW.md)、[Hermes](../examples/upstream-hermes/README.zh-TW.md)、[Freehand](../examples/upstream-freehand/README.zh-TW.md) | 框架範例 |
| [單件宿主](../examples/upstream-structured/README.zh-TW.md) | 每件工作使用獨立程序 |

## 部署與維運

| 文件 | 內容 |
| --- | --- |
| [部署指南](../deploy/README.zh-TW.md) | 本機試用、建置、資料庫、啟動、驗收與回復 |
| [Gateway 設定](../cmd/corgi-gateway/README.zh-TW.md) | 執行模式、必填設定與分流 |
| [更新容器站台](../deploy/container/README.zh-TW.md) | 單機 Compose 換版與退回 |
| [本機 HA](../deploy/ha/README.zh-TW.md) | 雙實例驗收與本機叢集 |
| [資料庫 schema](../db/README.zh-TW.md) | Flyway 遷移 |
| [執行架構與故障驗收](architecture/execution.md) | 分流、租約、復原與疑難情境 |

## 規格與契約

| 文件 | 內容 |
| --- | --- |
| [系統規格](../SPEC.md)、[詞彙表](../GLOSSARY.md) | 行為、狀態與用語 |
| [OpenAPI](../contracts/openapi-v1.json) | 唯一的 REST 契約 |
| [A2A 與 MCP](../contracts/a2a.md) | 介面、擴充與回條驗證 |
| [事件通知](../contracts/consumer-events-v1.md) | Webhook 信封、簽章與重試 |
| [直連 Agent](../contracts/remote-agents.md) | 註冊、Card 比對與網路限制 |

## 參與開發

| 文件 | 內容 |
| --- | --- |
| [開發與驗證](guides/development.md) | 相容規則、程式規模與測試 |
| [前端](../ui/README.zh-TW.md)、[共用元件](../ui/packages/design-system/README.zh-TW.md) | 管理台與 UI 套件 |
| [控制面 HTTP](../internal/controlplane/README.zh-TW.md) | 處理程式的組裝 |
| [整合驗證](../integration/README.zh-TW.md)、[跨語言互通](../integration/agent-gateway/interop/README.zh-TW.md)、[離線量測](../integration/performance/README.zh-TW.md) | 測試入口 |
| [設計](../DESIGN.md)、[需求與計畫](requirements/README.zh-TW.md)、[架構決策](adr) | 中文文件 |
