# 14: 成本依譜系

**對應需求：** CG-16

**What to build:** 財務人員可以依 Key 譜系查詢與彙總成本，把同一 Project 的費用分攤給各應用。

**Blocked by:** [02](02-key-lineage-visibility.md)

**Status:** ready-for-agent

- [ ] 新的成本明細記錄 Key ID 與譜系；遷移前明細為 `null`。
- [ ] 成本 API 可依譜系篩選，並可依譜系分組彙總；各譜系加總等於 Project 總額（扣除譜系為 `null` 的部分）。
- [ ] 權限沿用成本讀取的範圍規則；跨範圍回 404。
- [ ] 管理台成本頁可依 Key 篩選與分組。
