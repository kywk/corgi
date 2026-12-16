# Subproject 開工入口

[互動架構圖（離線 HTML）](architecture.html) · 切換建立、啟用、移轉與重配四個階段。

**SP3 已放行，下一批 SP4 從 SP41 開始。** 先讀[驗證與限制](verification.md)、[操作矩陣](../../../contracts/subproject-sp0.md)與[資料約束](data-model.md)。 本包承接 PA51。先讀 [Q1–Q41](spec.md)、[流程圖](architecture.md)、[現況差異](inventory.md)，再按[批次](plan.md)領取[任務](tasks.md)。設計依據為 [ADR-0013](../../adr/0013-subproject-agent-approval.md) 與 [ADR-0014](../../adr/0014-subproject-parent-key.md)。

| 工作 | 先讀 | 首項交付 |
| --- | --- | --- |
| 整合與契約 | [介面](interfaces.md)、[現行 HTTP](../../../contracts/http-v1.md)、[PM 指令](pm-prompt.md) | SP01 建立共用正反例及操作清單 |
| 資料與權限 | [交易](data-model.md)、[治理](governance.md)、[Flyway](../../../db/README.md) | SP02 核對投影、授權與歷史 FK |
| 執行與連線 | [SDK](sdk.md)、[註冊](../consumer-registration/spec.md)、[心跳](../consumer-registration/heartbeat.md) | 核對母案需求版本來源與各入口的拒絕條件 |
| 工作台 | [操作](admin.md)、[產品角色](../../../ui/admin/PRODUCT.md)、[設計](../../../ui/admin/DESIGN.md) | 核對具名操作權、空狀態與失權情境 |
| 驗收 | [矩陣](acceptance.md)、[執行與紀錄](verification.md) | 建立隔離資料、可控時鐘、資源計數與稽核證據 |

開工前讀 [AGENTS.md](../../../AGENTS.md)，核對分支、工作樹及各路徑所有權。SP01 與 SP02 已確認[來源身分與歷史查詢方案](inventory.md)。SP11 已建立歸屬與區間約束。SP21–23 已完成同工作區單案核准與執行。SP31、SP32 已通過 AC10–13。實機入口與紀錄依專案規則留在私人目錄。

## SP4 進場條件

- SP41 依賴已放行的 SP32。從同工作區的完整來源身分、Key lineage、逐 Key 限制、獨立授權與優先明拒開始。先定義兩端管理權與同意紀錄，禁止依同名 Access Client 重新綁定。在同一交易重驗雙方權限、歸屬和修訂，切換歸屬區間與當地映射，停用舊配置，目標端重新核准。移轉時更名與封存權重設為關閉。
- SP42 依賴 SP41。以接受交易為界，交錯兩個 Gateway 的送件和移轉。舊任務、對話、附件、預留、費用與收據留在原歸屬。查詢重驗原主體及現有讀權，目標端不得取得舊資料。
- SP43 依賴 SP41，正式串接 SP42。後臺驗雙方同意、拒絕及取消。三語沿用原 Key 與連線，清除失效映射與快照，丟棄遲到回應，重新驗權及取得目標端配給後才可送件。AC14–16 尚待實際跨區驗證。
