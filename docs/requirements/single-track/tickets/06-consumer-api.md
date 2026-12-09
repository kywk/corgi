# 06: 消費端呼叫面

**對應需求：** ST-04

**What to build:** Project Key 只有一條送件路徑：`GET /v1/targets` 探索已發布目標，`POST /v1/tasks` 以 `target` 送件。A2A、workflow-runs、資源租約、tool grants 改用 Key 所屬 Project 範圍。

**Blocked by:** [03](03-authorization.md)、[04](04-workspace-project-scope.md)

**另依：**[驗收紀錄](../acceptance.md)「Ticket 01 待決事項定案」第 9 項。

**Status:** done

- [x] `/v1/workbench/targets`、`/v1/workbench/tasks` 的行為搬到 `/v1/targets`、`/v1/tasks`；舊 `/v1/tasks` 的 `workspace_id`、`agent_id` 送件格式與 `/v1/agents` 刪除。
- [x] `workbench_dispatch*.go` 去除 `legacy` 範圍參數、`authorizeWorkbenchLegacyReplay`、舊工作區雜湊；冪等以 Project ＋ 譜系 ＋ 使用者計算。
- [x] A2A（`a2a_tasks.go`、`a2a_list.go`）、`workflows.go`、`workflow_views.go`、`resources.go`、tool grants 去除舊範圍與舊可見範圍規則；可見範圍固定為「Project ∧ 使用者 ∧ 譜系」。
- [x] 經 `/v1/tasks` 與 A2A 建立的任務互相可見；跨 Project 404；冪等重送沿用原任務。
- [x] 基線 schema 的「任務與派工」分區定稿。任務、資源租約與 workflow run 的 Key 譜系欄位為 `NOT NULL`。
