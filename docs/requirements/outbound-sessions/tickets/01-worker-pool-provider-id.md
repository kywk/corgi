# 01: 外部 Worker Pool 宣告帶 provider_id

**對應需求：** 單軌已知限制「外部同名模型席位」（[交接](../../../handoff/single-track.md#已知限制與後續票)）；定案「Agent 固定 Provider／Model」

**What to build:** 外部節點的 `worker_pools` 目前每筆只宣告 `model`。Gateway 用模型名稱比對群組和任務，比對點包括 `nodes_pools.go` 的 `declaresModel`、`freeWorkerSlots`、`freeWorkerModels`，以及 `nodes.go`、`nodes_session.go` 的領件與工作提示。同一 Project 有兩個外部 Provider 宣告同名模型時，Gateway 無法分辨該由哪個 Provider 的群組領件。

修改後，群組與任務一律以 `(provider_id, model)` 配對比對；attempt 也記錄實際領件群組的 Provider。

**Blocked by:** 無（單軌重建已合併回 `develop`）

**Status:** done（合併回 `develop`）

## 決策

- 宣告 `model` 的群組必須同時宣告 `provider_id`，缺少時 `register`／心跳回 `400 invalid_request`。不限模型的群組（`model` 省略）不帶 `provider_id`，維持「不限」語意。
- `provider_id` 必須是節點所屬範圍內，已授權的外部 MCP AI Manager Provider。
- 開發階段不保留只宣告 `model` 的舊格式，也不做相容或退回。
- Schema 變更新增 `db/migrations/V2__worker_pool_provider.sql`，不修改已凍結的 V1。`gateway_nodes.worker_pools` 是 jsonb，不需要改欄位；`gateway_attempts` 新增 `worker_provider_id`。

## 驗收條件

- [x] 契約：`contracts/node-sessions-v1.md`「群組宣告」與管理端投影加入 `provider_id`，`agent-nodes-v1.md`、`http-v1.md`、`openapi-v1.json` 的相關段落同步，版本紀錄新增一列；`TestOpenAPIV1MatchesRoutes` 仍通過。
- [x] Gateway：群組驗證、領件比對、空位計算、session 工作提示、企業診斷都改用 `(provider_id, model)` 配對；attempt 寫入 `worker_provider_id`，管理端 attempt 與節點投影帶出 Provider。
- [x] `cmd/worker-mcp`、`runtime`：群組設定與報到宣告帶 `provider_id`；stdio 單席群組同步。
- [x] PostgreSQL 測例：同一 Project 兩個外部 Provider 宣告同名模型，任務只由快照 Provider 的群組領件，另一群組回 `empty`；缺 `provider_id` 回 400；指向未授權 Provider 回 400；跨 Project 拒絕。
- [x] `examples/`（`worker-mcp`、`worker-adapter`、`stem-demo` 等節點設定）、`integration/`（manager-pools、A4 的 fixture）與 `contracts/fixtures/node-sessions/` 同步更新，並執行對應案例。
- [x] `go build ./...`、`go vet ./...` 通過。空資料庫以 `scripts/flyway.sh migrate` 套用 V1、V2 成功。
- [x] `go test -count=1 -p 1 ./...` 通過（OpenCode 以 Go 1.27.5 跑 `-race` 全 repo 與 `integration/run.sh all` 通過）。
- [x] 交接文件的已知限制改為已解決。

## 寫入範圍

`contracts/`（上列文件與 fixture）、`db/migrations/V2__*.sql`、`internal/gateway` 的 `nodes*.go`、`enterprise_diagnostics_tasks.go`、`admin_tasks.go` 及其測試、`cmd/worker-mcp`、`runtime/`、`examples/`、`integration/` 受影響的案例。
