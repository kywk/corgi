# 09: Agent 資源政策單軌

**對應需求：** ST-07

**What to build:** 所有 Project 固定為政策強制模式，只接受 v2 資源清單；刪除 legacy 模式與政策轉移。

**Blocked by:** [08](08-agents-publication.md)

**另依：**[驗收紀錄](../acceptance.md)「Ticket 01 待決事項定案」第 10 項。

**Status:** done

- [x] 刪除 `agent_resource_policy_project_legacy.go`、`agent_resource_policy_project_migration.go`、`agent_resource_policy_project_diff.go` 與 `agent-resource-policy-migration/*` 路由。
- [x] `agent_resource_policy_resolution.go` 去除 `legacy` 判斷與 `legacyPreview`；`gateway_agent_resource_policy_project_modes`、`migration_previews`、`legacy_resource` 欄位刪除。
- [x] 有效資源路由改為 `.../projects/{p}/effective-agent-resources/...`。
- [x] `contracts/agent-resources-v1.md` 若只描述 v1 清單則刪除，引用改指 v2。
- [x] 基線 schema 的「Agent 資源」分區定稿。
