# 17: 整合驗收與舊版基線

**對應需求：** GA1～GA19

**What to build:** 在兩個 Gateway 實例共用資料庫、加上本機 webhook 收端的隔離環境，重播所有驗收案例與舊版基線，確認整體可以上線，並把結果回填驗收紀錄。

**Blocked by:** [02](02-key-lineage-visibility.md)、[03](03-rotation-overlap.md)、[04](04-expiry-backfill.md)、[05](05-key-metadata-settings.md)、[06](06-key-suspend.md)、[07](07-project-status.md)、[08](08-event-outlet.md)、[09](09-prod-key-approval.md)、[10](10-leak-report.md)、[11](11-offboarding-handover.md)、[12](12-periodic-review.md)、[13](13-idle-expiry-reminders.md)、[14](14-cost-by-lineage.md)、[15](15-key-cost-alerts.md)、[16](16-key-rate-limit.md)

**Status:** ready-for-agent

- [ ] GA1～GA19 全數通過，或明確標示略過與尚待環境驗證的原因。
- [ ] PT 與 PW10 舊版基線重播通過；舊版客戶端不帶新欄位可完成送件與讀取。
- [ ] 退回演練：退回 G1 版本後舊行為恢復；退回 G2 前列出暫停中的 Key。
- [ ] Key 輪替、交接與 webhook 串接的操作指南完成，內容只用中性名稱與佔位值。
- [ ] 驗收紀錄的批次結果表填寫完成。
