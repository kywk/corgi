# 06b: 消費端調度支援全部模型路由

**對應需求：** ST-04、ST-06

**What to build:** 依 `contracts/http-v1.md`「公司 Agent」與「Provider 模型備援」章節，消費端調度（`/v1/tasks`）支援公司 Agent 快照的 `gateway`、`node_direct`、`external` 三種 `model_route`，以及 Provider 模型已設定的備援。目前 `workbench_dispatch.go` 只接受 `gateway` 路由，`workbench_dispatch_integration.go` 也只接受單一 `gateway` 且無備援的模型綁定，導致發布預檢通過的 `node_direct`／`external` 目標在送件時回 `403 policy_denied`（13、14 回報）。

**Blocked by:** 無（06、07、10c 已合併）

**Status:** done（caf1e98）

- [x] 調度依 Agent 快照的 `model_route` 選路：`gateway` 與 `node_direct` 使用 Provider 模型設定的出口及備援，`external` 交由宿主持有模型（MCP AI Manager Provider）。
- [x] 發布預檢與送件使用同一套可用性判定：預檢通過的目標可以送件；不可送件的目標在預檢就被拒絕。
- [x] 三種路由與含備援的綁定各至少一個 PostgreSQL 端對端測例（送件 → 領件或代理 → 結算／成本記錄），另含跨 Project 拒絕。
- [x] 契約差異已記入回報交 16 對齊。
- [x] A2、A4 與 manager-pools 透過 `/v1/targets` 探索、以 `/v1/tasks` 送件並通過整合驗收。
