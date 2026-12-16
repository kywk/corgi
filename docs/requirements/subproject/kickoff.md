# Subproject 開工入口

[SP4 交接摘要](../../handoff/subproject.md) · [下一位 PM Agent 指令](pm-prompt.md)。從 SP51 接手，每批驗收通過後提交並推送 main，確認遠端已收錄再接續下一批。

[互動架構圖（離線 HTML）](architecture.html) · 切換建立、啟用、移轉、重配與移回五個階段。

**SP4 已放行，下一批 SP5 從 SP51 開始。** 先讀[驗證與限制](verification.md)、[操作矩陣](../../../contracts/subproject-sp0.md)與[資料約束](data-model.md)。 本包承接 PA51。先讀 [Q1–Q41](spec.md)、[流程圖](architecture.md)、[現況差異](inventory.md)，再按[批次](plan.md)領取[任務](tasks.md)。設計依據為 [ADR-0013](../../adr/0013-subproject-agent-approval.md) 與 [ADR-0014](../../adr/0014-subproject-parent-key.md)。

| 工作 | 先讀 | 首項交付 |
| --- | --- | --- |
| 整合與契約 | [介面](interfaces.md)、[現行 HTTP](../../../contracts/http-v1.md)、[PM 指令](pm-prompt.md) | SP01 建立共用正反例及操作清單 |
| 資料與權限 | [交易](data-model.md)、[治理](governance.md)、[Flyway](../../../db/README.md) | SP02 核對投影、授權與歷史 FK |
| 執行與連線 | [SDK](sdk.md)、[註冊](../consumer-registration/spec.md)、[心跳](../consumer-registration/heartbeat.md) | 核對母案需求版本來源與各入口的拒絕條件 |
| 工作台 | [操作](admin.md)、[產品角色](../../../ui/admin/PRODUCT.md)、[設計](../../../ui/admin/DESIGN.md) | 核對具名操作權、空狀態與失權情境 |
| 驗收 | [矩陣](acceptance.md)、[執行與紀錄](verification.md) | 建立隔離資料、可控時鐘、資源計數與稽核證據 |

開工前讀 [AGENTS.md](../../../AGENTS.md)，核對分支、工作樹及各路徑所有權。SP01 與 SP02 已確認[來源身分與歷史查詢方案](inventory.md)。SP11 已建立歸屬與區間約束。SP21–23 已完成同工作區單案核准與執行。SP31、SP32 已通過 AC10–13。實機入口與紀錄依專案規則留在私人目錄。

## SP5 進場條件

[AC01–16 已通過隔離環境驗收](verification.md)。HTTP v1、兩份 OpenAPI 3.1.0、握手 1.0 與 Flyway V18 維持原版本。測試庫須依本版初始結構重建。

- SP41 完成雙方同意、單一歸屬區間與當地映射。來源 Key 不換區。移回仍須重新配置，見[延續矩陣](governance.md)。
- SP42 以接受交易固定歸屬與費率。歷史任務、附件、費用及收據留在各期，查閱須具原身分及現行讀權。
- SP43 完成兩端後臺及三語原連線更新。SP51 依賴 SP43，負責 AC17 與 AC01–16 回歸。在正式部署環境驗證具名身分及撤權、節點連線、實際供應商、附件儲存與收據。Go、Java、Node.js 各以單一服務設定完成建立、等待配置、部分啟用、呼叫、移轉、目標重配、恢復執行及封存。
- SP52 依賴 SP51，整理可重現範例、指南、證據與交接。SP61 依賴 SP52。母子共用預算、跨案彙總報表尚未開放。
