# 05: Key 中繼資料與治理設定

**對應需求：** CG-06、CG-23

**What to build:** 每支 Key 都能回答「誰負責、哪個團隊、哪個環境、做什麼用」。既有 Key 標示為未指定並逐步補齊；平台管理者可調整治理相關的天數與門檻。

**Blocked by:** [03](03-rotation-overlap.md)

**Status:** ready-for-agent

- [ ] 核發與修改 Key 可帶負責人、所屬團隊、環境（`prod`／`non_prod`）、說明；回應含 `metadata_complete`。
- [ ] 既有 Key 顯示為未指定；管理台醒目標示並可篩選。
- [ ] v1 核發缺欄位時成功並帶 `Deprecation` 與 `Warning` 標頭；治理設定的強制日期之後回 400。
- [ ] `metadata_complete:false` 的 Key 輪替回 409 `metadata_required`。
- [ ] `non_prod` Key 期限超過上限回 400，省略時取上限。
- [ ] 治理設定可讀寫，權限 `governance.settings.write`，變更寫入稽核；各欄位預設值同介面設計。
- [ ] 管理台核發表單強制填寫，並提供治理設定頁。
