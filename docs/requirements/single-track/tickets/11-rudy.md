# 11: Rudy 改掛新範圍

**對應需求：** ST-02

**What to build:** Rudy 對話、交接、沙盒、模型診斷、Gateway 草稿改用 `(workspace_id, project_id)` 與 `/v1/admin/workspaces/{ws}/rudy/...`、`/v1/admin/rudy/...`；Workspace 建立改走 04 的 Workspace API。

**Blocked by:** [04](04-workspace-project-scope.md)、[08](08-agents-publication.md)

**另依：**[驗收紀錄](../acceptance.md)「Ticket 01 待決事項定案」第 6 項。

**Status:** todo

- [ ] `rudy_*.go` 去除 `LegacyProjectID`、對應表查詢與舊範圍轉換；`rudy_workspace.go` 不再直接 `INSERT` Workspace。
- [ ] `rudy/workspaces/preflights` 只保留檢查與套用 Project 內容的部分。
- [ ] `examples/rudy-*` 的 API 路徑由 14 更新；本 ticket 更新 `contracts/rudy-*.md`。
- [ ] 既有 Rudy PostgreSQL 測試改寫通過。
- [ ] 基線 schema 的「Rudy」分區定稿。
