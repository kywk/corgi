# 03b: 共用範圍過濾統一套用 Project 層撤銷

**對應需求：** ST-05

**What to build:** 共用 `scopeFilter`（與 `op.scopeFilterSQL`）目前只處理全域與 Workspace 層的權限撤銷；Project 層撤銷只在 12 的任務與稽核查詢套用。把 Project 層撤銷收進共用入口，所有集合查詢一致。

**Blocked by:** 無（03、04、12 已合併）

**Status:** done（2a2b7ca）

- [x] 共用範圍過濾依完整 `(workspace_id, project_id)` 套用 Project 層撤銷，12 的個別處理改用共用入口。
- [x] 每個使用共用過濾的集合查詢（Key、申請單、複核、成本、任務、稽核、發布、資源、Rudy）至少一個「Project 撤銷後列表不再出現」的測例。
- [x] 角色動作契約測試仍通過。
