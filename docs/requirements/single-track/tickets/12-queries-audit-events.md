# 12: 任務查詢、稽核、事件與成本報表

**對應需求：** ST-02、ST-09

**What to build:** 管理端任務、workflow、診斷、稽核、成本報表與事件出口都以新範圍篩選與輸出。

**Blocked by:** [05](05-project-keys-governance.md)、[06](06-consumer-api.md)、[07](07-models-costs.md)

**Status:** done

- [x] `/v1/admin/tasks`、`/v1/admin/workflow-runs`、`/v1/admin/costs`、`/v1/admin/audit` 的篩選與回應以 `workspace_id`、`project_id` 限域。
- [x] 事件主體依 `contracts/consumer-events-v1.md` 帶新範圍欄位。訂閱、投遞、重送與 outbox 測試通過。
- [x] `enterprise_diagnostics_*.go`、`admin_tasks.go`、`task_operations.go` 去除舊範圍與舊角色判斷。
- [x] audit 角色只能讀取被指派範圍。匯出、取頁與 ACK 各自驗證 `audit.export`。
