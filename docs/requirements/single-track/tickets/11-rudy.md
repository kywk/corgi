# 11: Rudy 改掛新範圍

**對應需求：** ST-02

**What to build:** Rudy 對話、交接、沙盒、模型診斷與 Gateway 草稿改掛新範圍。對話及診斷路由使用 `/v1/admin/workspaces/{ws}/rudy/...`，沙盒沿用完整 Workspace／Project 的資源路徑，平台入口使用 `/v1/admin/rudy/...`。Workspace 配額預檢保留確認收據，確認時使用票 04 Workspace API 的同一建立邏輯。

**Blocked by:** [04](04-workspace-project-scope.md)、[08](08-agents-publication.md)

**另依：**[驗收紀錄](../acceptance.md)中的 Rudy Workspace 套用裁決與 Provider 模型 fixture 裁決。

**Status:** done（10 項資源整合測試於 09 與 W3-fix 合併後通過）

- [x] Rudy 查詢、稽核及證據使用實際的 Workspace／Project。沙盒模型與任務診斷使用 Provider／Model 配對。
- [x] `rudy/workspaces/preflights` 保留配額預檢與確認收據，沿用 Workspace API 的授權、建立驗證及稽核。
- [x] 更新 `contracts/rudy-*.md`。`examples/rudy-*` 由票 14 對接。
- [x] 改寫可獨立驗證的 Rudy PostgreSQL 測試。
- [x] 定稿 Flyway 基線的 Rudy 分區及外鍵。
- [ ] 票 09 合併後重跑 Project 資源草稿引用、沙盒及發布證據的 PostgreSQL 測試。
