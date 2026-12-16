# Subproject 開工入口

[互動架構圖（離線 HTML）](architecture.html) · 切換建立、啟用、移轉與重配四個階段。

**SP2 已放行，下一批 SP3 從 SP31 開始。** 先讀[驗證與限制](verification.md)、[操作矩陣](../../../contracts/subproject-sp0.md)與[資料約束](data-model.md)。 本包承接 PA51。先讀 [Q1–Q41](spec.md)、[流程圖](architecture.md)、[現況差異](inventory.md)，再按[批次](plan.md)領取[任務](tasks.md)。設計依據為 [ADR-0013](../../adr/0013-subproject-agent-approval.md) 與 [ADR-0014](../../adr/0014-subproject-parent-key.md)。

| 工作 | 先讀 | 首項交付 |
| --- | --- | --- |
| 整合與契約 | [介面](interfaces.md)、[現行 HTTP](../../../contracts/http-v1.md)、[PM 指令](pm-prompt.md) | SP01 建立共用正反例及操作清單 |
| 資料與權限 | [交易](data-model.md)、[治理](governance.md)、[Flyway](../../../db/README.md) | SP02 核對投影、授權與歷史 FK |
| 執行與連線 | [SDK](sdk.md)、[註冊](../consumer-registration/spec.md)、[心跳](../consumer-registration/heartbeat.md) | 核對母案需求版本來源與各入口的拒絕條件 |
| 工作台 | [操作](admin.md)、[產品角色](../../../ui/admin/PRODUCT.md)、[設計](../../../ui/admin/DESIGN.md) | 核對具名操作權、空狀態與失權情境 |
| 驗收 | [矩陣](acceptance.md)、[執行與紀錄](verification.md) | 建立隔離資料、可控時鐘、資源計數與稽核證據 |

開工前讀 [AGENTS.md](../../../AGENTS.md)，核對分支、工作樹及各路徑所有權。SP01 與 SP02 已確認[來源身分與歷史查詢方案](inventory.md)。SP11 已建立歸屬與區間約束。SP21–23 已完成同工作區單案核准與執行。SP31 先核對建立者衍生存取、明拒、配給修訂及歷史歸屬，再實作獨立授權、批查、更名、封存與批次 API。SP32 依定稿契約串接後臺及三語，驗 AC10–13。實機入口與紀錄依專案規則留在私人目錄。
