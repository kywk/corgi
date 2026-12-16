# 開工說明

> B5／PA51 已由[子專案 Q1–Q41](../subproject/spec.md) 接手。實作與驗收依[新工作包](../subproject/kickoff.md)，本頁其餘批次維持原範圍。

先核對[開關規格](spec.md)、[分工](tasks.md)與[驗證入口](verification.md)。CR4 依[註冊交接](../../handoff/consumer-registration.md)確認進度。子專案另案處理。

## 進場

1. 讀[根目錄規範](../../../AGENTS.md)，執行 `git status -sb`，辨識分支、既有變更及共享檔案負責人。若建立 worktree，放在 `~/workspace/worktrees/corgi/`。僅在已有 `.codegraph/` 時優先使用 CodeGraph。
2. 讀[規格](spec.md)與[驗收矩陣](acceptance.md)對應批次，核對前置工作、現行程式及[清冊](inventory.md)。實際部署或驗測依私人環境入口，不在追蹤檔寫入環境資訊與憑證。
3. 先建立可重現的失敗案例，再實作及依[驗證方式](verification.md)重跑。跨界契約有改動，通知同批整合者及三語 SDK 主責，更新共用測試資料後再接續。

| 任務 | 補讀資料 |
| --- | --- |
| PA01、PA02 | [架構](architecture.md)、[介面](interfaces.md)、[既有消費端契約](../../../contracts/agent-consumers.md) |
| PA11–PA13 | [資料模型](data-model.md)、[Flyway](../../../db/README.md)、[消費端治理](../consumer-governance/spec.md) |
| PA21、PA22 | [架構](architecture.md)、[介面](interfaces.md)、[A2A 與 MCP](../../../contracts/a2a.md) |
| PA31–PA33 | [三語 SDK](../consumer-registration/sdk.md)、[心跳](../consumer-registration/heartbeat.md)、[多專案狀態](sdk.md)與各語言 README |
| PA34 | [後臺規格](admin.md)、[產品](../../../ui/admin/PRODUCT.md)、[設計](../../../ui/admin/DESIGN.md)、[可操作原型](../../design/agent-platform/index.html) |
| PA41、PA42 | [整合驗收入口](../../../integration/README.md)、[串接指南](../../guides/consumer-integration.md) |
| PA51 | [子專案決策](../../adr/0013-subproject-agent-approval.md) 及原領域文件 |

## 交付前

- 直接更新 Flyway 初始結構，於空白測試庫執行 `scripts/flyway.sh migrate`、`scripts/flyway.sh validate`。禁止 Go 執行 DDL，不做舊資料轉換、舊介面相容或升級重播。
- 核對同一變更的契約、授權、SDK、範例、測試、整合入口與操作說明。表單單選優先原生 select，同列控制項在 Chromium 與 WebKit 實測高度。
- 回報任務編號、改動路徑、測試指令與實際命中的案例、通過、失敗、略過、待環境驗證、下游相依及未解風險。提交前遵循根目錄規範與 smart-commit Skill。
