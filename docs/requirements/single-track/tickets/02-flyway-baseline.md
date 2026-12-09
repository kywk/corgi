# 02: 導入 Flyway 與基線 schema

**對應需求：** ST-10、ST-12（遷移）

**What to build:** Schema 改由 Flyway 管理，只留一份 `db/migrations/V1__baseline.sql`。基線先以目前 059 後的結構為起點，去除所有資料轉換、`legacy_*` 欄位與舊軌專屬表，並依[介面設計](../interfaces.md)「資料模型」建立新的 Workspace／Project 骨幹。各領域表的最終定稿由後續 ticket 在自己的分區內修改。

**Blocked by:** [01](01-contract-freeze.md)

**Status:** todo

- [ ] 新增 `db/flyway.toml`、`db/migrations/V1__baseline.sql`、`scripts/flyway.sh`（本機 CLI 優先，否則固定版本容器映像）；`V1__baseline.sql` 以 `-- section: <領域>` 標註[分工任務](../delegation.md)的分區。
- [ ] 刪除 `internal/gateway/migrations/`、`gateway.go` 的內嵌遷移與 `migrate()`；Gateway 啟動時比對 `flyway_schema_history` 與嵌入的預期版本，不一致拒絕啟動，並有測試。
- [ ] Go 測試輔助改為 Flyway 範本資料庫加 `CREATE DATABASE ... TEMPLATE`；`gateway`、`integration`、`cmd/worker-mcp` 等所有 PostgreSQL 測試共用同一輔助。
- [ ] `integration/` 與 `deploy/` 的 compose 加入一次性 `flyway` 服務，Gateway 等待其成功。
- [ ] 刪除遷移重跑與升級測試。為讓整合分支保持可建置，本 ticket 只做機械性的查詢改名；舊軌邏輯由後續 ticket 刪除。
- [ ] 空資料庫 `scripts/flyway.sh migrate`、`validate` 成功；`go build ./...` 與 `go vet ./...` 通過；PostgreSQL 測試的失敗清單記入驗收紀錄並對應到負責 ticket。
