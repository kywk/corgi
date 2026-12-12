# 17 治理整合驗收

**對應需求：** GA1～GA18

以兩個 Gateway 實例共用隔離資料庫，搭配測試 webhook 收端執行[治理案例](../acceptance.md#驗收案例)。

**Blocked by:** [02](02-key-lineage-visibility.md)、[03](03-rotation-overlap.md)、[04](04-expiry-backfill.md)、[05](05-key-metadata-settings.md)、[06](06-key-suspend.md)、[07](07-project-status.md)、[08](08-event-outlet.md)、[09](09-prod-key-approval.md)、[10](10-leak-report.md)、[11](11-offboarding-handover.md)、[12](12-periodic-review.md)、[13](13-idle-expiry-reminders.md)、[14](14-cost-by-lineage.md)、[15](15-key-cost-alerts.md)、[16](16-key-rate-limit.md)


- 分列通過、略過及待環境驗證的案例。
- Key 輪替、交接與 webhook 串接的操作指南完成，內容只用中性名稱與佔位值。
- 驗收紀錄的批次結果表填寫完成。
