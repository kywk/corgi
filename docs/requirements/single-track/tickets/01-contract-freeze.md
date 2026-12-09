# 01: 單軌契約凍結

**對應需求：** ST-03、ST-04、ST-05（契約面）

**What to build:** 依[介面設計](../interfaces.md)把 `contracts/` 改寫成單軌產品契約，作為後續 ticket 的唯一依據。只改契約、fixture 與契約測試，不改 Gateway 實作。

**Blocked by:** 無

**Status:** done

- [x] `contracts/http-v1.md` 只描述單軌：範圍、角色、管理端與消費端路由、錯誤碼；刪除「升級與回復」及所有相容、舊版段落。
- [x] `contracts/openapi-v1.json` 的 `paths` 依新路由表產出；刪除 `x-corgi-planned-paths` 與其測試邏輯。`TestOpenAPIV1MatchesRoutes` 在本 ticket 允許暫時以「契約先行」標記跳過，ticket 16 恢復為嚴格比對。
- [x] `contracts/consumer-events-v1.md`、`project-workbench-publication.md`、`workbench-*.md`、`rudy-*.md`、`agent-resource*.md`、`node-sessions-v1.md` 改用 `workspace_id`、`project_id` 與新路徑；`workbench-` 檔名在語意不再是過渡時改名並更新引用。（本 ticket 未改名：引用散在 `contracts/` 之外，見 pm-report。）
- [x] 刪除 `contracts/fixtures/agent-resources-legacy` 與所有舊範圍 fixture；新增單軌 fixture（Workspace、Project、Key、目標、任務）供 13 使用。
- [x] 角色 × 動作 × 範圍的契約測試表（`project_workbench_rbac_test.go` 改名為 `rbac_test.go`）只含新角色。
- [x] `go test ./contracts/...` 通過。
