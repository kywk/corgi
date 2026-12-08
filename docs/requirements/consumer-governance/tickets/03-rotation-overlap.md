# 03: 輪替重疊期與自動撤銷

**對應需求：** CG-03

**What to build:** 輪替 Key 時可以指定新舊 Key 並存的重疊期；重疊期一到，舊 Key 自動撤銷，不再依賴人工記得撤銷。

**Blocked by:** [02](02-key-lineage-visibility.md)

**Status:** ready-for-agent

- [ ] 輪替可帶重疊天數，預設 14 天、上限 90 天，超過上限回 400。
- [ ] 重疊期內新舊 Key 都可送件；到期後舊 Key 回 401，稽核原因碼 `rotation_completed`，執行中任務依撤銷語意取消。
- [ ] 對已有後繼者的 Key 再輪替回 409，譜系不分岔。
- [ ] 多個 Gateway 實例同時執行背景工作時，舊 Key 只被撤銷一次。
- [ ] 管理台輪替對話框可輸入重疊期，並顯示舊 Key 的預定撤銷時間。
