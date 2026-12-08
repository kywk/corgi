# 13: 閒置處理與到期提醒

**對應需求：** CG-13

**What to build:** 長期沒有使用的 Key 先通知、再自動暫停；即將到期的 Key 在到期前 30、7、1 天提醒。平台團隊可以先 dry-run，確認影響範圍後再啟用。

**Blocked by:** [06](06-key-suspend.md)、[08](08-event-outlet.md)

**Status:** ready-for-agent

- [ ] 閒置以最後使用時間計算，從未使用者以核發時間計；門檻依環境取自治理設定。
- [ ] 達通知門檻發出一次 `key.idle`；達暫停門檻暫停（原因碼 `idle`）；Key 再次使用後重置。
- [ ] 到期前 30、7、1 天各發出一次 `key.expiring`。
- [ ] dry-run 只列出將被通知或暫停的 Key，不寫入任何狀態。
- [ ] 管理台可篩選閒置與即將到期的 Key。
