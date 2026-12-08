# 消費端治理 Ticket

每張 ticket 是一段可單獨展示或驗證的垂直切片，從遷移、API、管理台到測試走完整一段。**Blocked by** 的 ticket 全部完成後才能開工。派工規則見[開工說明](../kickoff.md)，交接狀態見[交接文件](../../../handoff/consumer-governance.md)。

| Ticket | 標題 | Blocked by | 對應需求 |
| --- | --- | --- | --- |
| [01](01-contract-freeze.md) | 契約凍結與事前重構 | 無 | CG-01～CG-23（契約面） |
| [02](02-key-lineage-visibility.md) | Key 譜系與可見範圍（含過渡旗標） | 01 | CG-01、CG-02 |
| [03](03-rotation-overlap.md) | 輪替重疊期與自動撤銷 | 02 | CG-03 |
| [04](04-expiry-backfill.md) | 舊 Key 補期限與過期／撤銷語意 | 02 | CG-04、CG-05 |
| [05](05-key-metadata-settings.md) | Key 中繼資料與治理設定 | 03 | CG-06、CG-23 |
| [06](06-key-suspend.md) | Key 暫停與恢復 | 05 | CG-07 |
| [07](07-project-status.md) | Project 狀態 | 05 | CG-08 |
| [08](08-event-outlet.md) | 事件出口骨幹 | 01 | CG-19 |
| [09](09-prod-key-approval.md) | 正式環境申請單與雙人審核 | 05、08 | CG-09、CG-10 |
| [10](10-leak-report.md) | 外洩通報與新 token 格式 | 02、08 | CG-14、CG-15 |
| [11](11-offboarding-handover.md) | 離職交接 | 06、08 | CG-11 |
| [12](12-periodic-review.md) | 定期複核 | 06、08 | CG-12 |
| [13](13-idle-expiry-reminders.md) | 閒置處理與到期提醒 | 06、08 | CG-13 |
| [14](14-cost-by-lineage.md) | 成本依譜系 | 02 | CG-16 |
| [15](15-key-cost-alerts.md) | Key 軟性警示與預算事件 | 14、08 | CG-17、CG-20 |
| [16](16-key-rate-limit.md) | Key 流量限制 | 06 | CG-18、CG-22 |
| [17](17-integration-acceptance.md) | 整合驗收與舊版基線 | 02、03、04、05、06、07、08、09、10、11、12、13、14、15、16 | GA1～GA19 |

## 派工前沿

| 時點 | 可並行開工 |
| --- | --- |
| 立即 | 01 |
| 01 完成 | 02、08 |
| 02 完成 | 03、04、14；另需 08 者：10 |
| 03 完成 | 05 |
| 05 完成 | 06、07；另需 08 者：09 |
| 06 完成 | 16；另需 08 者：11、12、13 |
| 14、08 完成 | 15 |
| 02–16 全部完成 | 17 |

## 狀態

ticket 檔案的 **Status** 欄位與勾選框是唯一的進度來源。開工時改為 `in-progress（<分支>）`，合併後改為 `done（<提交>）`，並勾選已驗證的條件。
