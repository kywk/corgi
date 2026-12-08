# 08: 事件出口骨幹

**對應需求：** CG-19

**What to build:** 平台管理者可以訂閱 webhook，收到經簽章、至少一次投遞的治理事件，並在管理台查看投遞紀錄與重送。本張以現有的 `key.revoked` 打通全程，後續 ticket 只需新增事件類型。

**Blocked by:** [01](01-contract-freeze.md)

**Status:** ready-for-agent

- [ ] 事件與造成它的狀態變更在同一交易寫入 outbox；交易回滾時不會有事件。
- [ ] 訂閱可設定 URL、事件類型與 Project 篩選；secret 只在建立與輪替時顯示一次；輪替後 24 小時內新舊 secret 皆可驗章。
- [ ] 投遞帶事件 ID、時間戳與 HMAC 簽章；竄改 body 驗章失敗。
- [ ] 非 2xx 或逾時以指數退避重試，累計 24 小時後標為 `dead`；可手動重送。
- [ ] 兩個 Gateway 實例同時投遞時，同一事件不會重複送出。
- [ ] 撤銷 Key 時收到 `key.revoked`。
- [ ] 管理台提供訂閱與投遞紀錄頁；examples 提供收端驗章範例。
- [ ] 新增事件積壓與投遞結果指標。
