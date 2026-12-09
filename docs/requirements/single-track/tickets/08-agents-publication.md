# 08: Agent 分配、發布與評估

**對應需求：** ST-02、ST-03

**What to build:** 公司 Agent 分配到 Project；Project 的草稿、版本、評估、發布清冊與有效資源都在 `/v1/admin/workspaces/{ws}/projects/{p}/...` 之下。

**Blocked by:** [03](03-authorization.md)、[04](04-workspace-project-scope.md)

**另依：**[驗收紀錄](../acceptance.md)「Ticket 01 待決事項定案」第 7 項，以及公司發布範圍與 Agent Provider／Model 的後續裁決。

**Status:** done

- [x] Agent 分配移至 `/v1/admin/workspaces/{ws}/projects/{p}/agents/...`，並使用 `gateway_project_agents`。
- [x] 發布與評估直接以 Workspace／Project 查詢。分配草稿與清冊草稿各自版本化，Project 評估使用 `publication/agents/{a}/evaluation`。
- [x] 新範圍的發布、覆核、還原、評估與演練測試通過，同 Workspace 的其他 Project 查詢回 404。
- [x] 基線 schema 的 Agent 與發布分區定稿，公司發布以 SQL `NULL` 表示公司層。
- [x] 公司 Agent、分配與執行快照固定 `provider_id` 與 `model_id`，並驗證外部 MCP AI Manager 宣告的模型。
