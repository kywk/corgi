# Corgi v2 需求

- [AI 任務效能與高可用性規格](ai-performance/spec.md)（[架構流程圖](ai-performance/architecture.md)｜[分批計畫](ai-performance/plan.md)｜[任務表](ai-performance/tasks.md)｜[驗收手冊](ai-performance/acceptance.md)｜[共同決策](consumer-performance.md)）

- [上游 Agent 標準化與純粹 Agent Gateway](upstream-a2a-standardization/spec.md)（[架構流程圖](upstream-a2a-standardization/architecture.md)｜[分批實作計畫](upstream-a2a-standardization/plan.md)）：移除 LLM Provider／Proxy，將上游外部 Agent 收斂為標準 A2A v1.0 + 上游 Extensions + `corgi-bridge`（MCP／Skill）並重整管理台 UI。
- [v2 重構計畫](v2-refactor/plan.md)：記錄消費端 Data Plane 收斂至 A2A/MCP 與純地端 HA 底座決策。

開發前以[系統規格](../../SPEC.md)、[領域詞彙表](../../GLOSSARY.md)、[REST 契約](../../contracts/openapi-v1.json)與對應測試核對實作進度。部署與範例從[首頁](../../README.md)進入。
