# 07: Project 狀態

**對應需求：** CG-08

**What to build:** 平台管理者可以暫停整個 Project 停止接新任務，或在專案結束時封存，撤銷全部 Key。

**Blocked by:** [05](05-key-metadata-settings.md)

**Status:** ready-for-agent

- [ ] Project 狀態為 `active`、`suspended`、`archived`，只有平台管理者可變更，需填原因並寫入稽核。
- [ ] 暫停後建立任務或租約回 403 `project_suspended`，讀取既有任務照常。
- [ ] 封存後所有 Key 撤銷（原因碼 `project_archived`）、執行中任務取消；封存不可回復，再變更回 409。
- [ ] 管理台 Project 頁顯示狀態並提供操作，封存前二次確認。
