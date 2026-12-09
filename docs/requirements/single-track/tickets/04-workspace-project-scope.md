# 04: Workspace／Project 範圍

**對應需求：** ST-01、ST-02

**What to build:** Workspace ⊃ Project 成為唯一範圍，可由管理 API 直接建立、更新、封存。刪除對應表與所有舊範圍轉換。

**Blocked by:** [02](02-flyway-baseline.md)

**Status:** done

- [x] 新增 `GET/POST /v1/admin/workspaces`、`GET/PATCH /v1/admin/workspaces/{ws}`、`PUT .../status`、`GET/POST .../projects`、`GET/PATCH .../projects/{p}`；舊 `/v1/admin/projects` 範圍路由刪除。
- [x] 刪除 `workbench_scope.go`、`workbench_backfill.go`、`workbench_reconciliation.go`、`cmd/workbench-backfill`，以及所有 JOIN `gateway_workbench_scope_mappings` 的查詢（授權、成本、派工、發布、Rudy、session、節點作業）；呼叫端改用新範圍。
- [x] 範圍解析提供單一入口（例如 `op.project(ws, p)`）給後續 ticket 使用，並在[分工任務](../delegation.md)的共用介面登記。
- [x] 跨 Workspace、同 Workspace 另一 Project 皆 404 的測試。
- [x] 基線 schema 的「範圍」分區定稿：`gateway_workspaces`、`gateway_projects` 與外鍵。
