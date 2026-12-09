# 08: Agent 分配、發布與評估

**對應需求：** ST-02、ST-03

**What to build:** 公司 Agent 分配到 Project；Project 的草稿、版本、評估、發布清冊與有效資源都在 `/v1/admin/workspaces/{ws}/projects/{p}/...` 之下。

**Blocked by:** [03](03-authorization.md)、[04](04-workspace-project-scope.md)

**另依：**[驗收紀錄](../acceptance.md)「Ticket 01 待決事項定案」第 7 項。

**Status:** todo

- [ ] `/v1/admin/projects/{p}/workspaces/{w}/agents/...` 改為 `.../projects/{p}/agents/...`；`gateway_workspace_agents` 改為 `gateway_project_agents`。
- [ ] `workbench_publications.go`、`workbench_publication_preflight.go`、`evaluation*.go`、`releases.go` 去除 `workbenchLegacyScope` 與對應表查詢。
- [ ] 發布、覆核、還原、評估的既有測試以新範圍改寫通過；同 Workspace 另一 Project 404。
- [ ] 基線 schema 的「Agent 與發布」分區定稿。
