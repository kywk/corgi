# 16: Key 流量限制

**對應需求：** CG-18、CG-22

**What to build:** Workspace 管理者可以為吵鬧的應用設定每秒請求數與並行上限，保護同一 Project 的其他應用；超過時宿主收到 429 並退避。

**Blocked by:** [06](06-key-suspend.md)

**Status:** ready-for-agent

- [ ] Key 可設每秒請求數與並行上限，預設不限；高於 Project 上限回 400。
- [ ] 超過每秒請求數回 429 `rate_limited` 並帶 `Retry-After`；以實例數平分上限，屬近似值。
- [ ] 同譜系並行額滿時，新任務排隊，原因為 `key_concurrency_exhausted`。
- [ ] 新增 429 次數與暫停 Key 數指標，只帶 `project` 標籤，沒有 `key_id`。
- [ ] 管理台可設定兩個上限；examples 示範宿主處理 429。
- [ ] 兩實例負載測試結果記入驗收紀錄。
