# Corgi 規格入口

[消費端註冊與握手](docs/requirements/consumer-registration/spec.md) 定義 Access Client、配給、版本治理、心跳與 SDK 的最新目標。涉及此範圍時優先採用本規格，依[開工說明](docs/requirements/consumer-registration/kickoff.md)分批實作。

[企業級 Agent Gateway](docs/requirements/agent-gateway/spec.md) 定義上下游互通、發布與抽換驗收的目標架構。其他 Agent 接入及呼叫行為依此設計。

[維運工作台與引導式設定](docs/requirements/operations-workbench/spec.md) 延伸專案工作台，涵蓋總覽、AI 接入、專案精靈、Rudy 與視覺化配置。依[開工說明](docs/requirements/operations-workbench/kickoff.md)、[批次計畫](docs/requirements/operations-workbench/plan.md)、[分工](docs/requirements/operations-workbench/tasks.md)及[驗收](docs/requirements/operations-workbench/acceptance.md)推進。

新版開發與驗收以[專案工作台規格](docs/requirements/project-workbench/SPEC.md)為準。[功能對接矩陣](docs/requirements/project-workbench/integration.md)列出正式能力與待補的契約；[開工計畫](docs/requirements/project-workbench/plan.md)及[分工任務](docs/requirements/project-workbench/tasks.md)界定交付順序。

現行 HTTP 介面見 [HTTP v1](contracts/http-v1.md) 與 [OpenAPI](contracts/openapi-v1.json)。

各宿主的驗證對象與隔離案例見[消費端交接](docs/handoff/project-workbench-consumers.md)。

[Rudy（魯迪）後台助理與 Sandbox 規格](docs/requirements/rudy-assistant/spec.md)定義線上客服、草稿協作、隔離試跑及正式套用的驗收條件。
