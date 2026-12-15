# 02: 導入 Flyway 與基線 schema

**對應需求：** ST-10、ST-12（遷移）

**What to build:** 以 Flyway 建立 Workspace／Project 初始結構，移除資料轉換與舊軌專屬表。V1 是此工作包建立的第一份遷移，現行資料庫使用[全部版本](../../../../db/README.md)。

**Blocked by:** [01](01-contract-freeze.md)

**Status:** done

- [x] 新增 `db/flyway.toml`、`db/migrations/V1__baseline.sql`、`scripts/flyway.sh`（本機 CLI 優先，否則固定版本容器映像）；`V1__baseline.sql` 以 `-- section: <領域>` 標註[分工任務](../delegation.md)的分區。
- [x] 刪除 `internal/gateway/migrations/`、`gateway.go` 的內嵌遷移與 `migrate()`；Gateway 啟動時比對 `flyway_schema_history` 與嵌入的預期版本，不一致拒絕啟動，並有測試。
- [x] Go 測試輔助改為 Flyway 範本資料庫加 `CREATE DATABASE ... TEMPLATE`；`gateway`、`integration`、`cmd/worker-mcp` 等所有 PostgreSQL 測試共用同一輔助。
- [x] `integration/` 與 `deploy/` 的 compose 加入一次性 `flyway` 服務，Gateway 等待其成功。
- [x] 刪除遷移重跑與升級測試。為讓整合分支保持可建置，本 ticket 只做機械性的查詢改名；舊軌邏輯由後續 ticket 刪除。
- [x] 空資料庫 `scripts/flyway.sh migrate`、`validate` 成功；`go build ./...` 與 `go vet ./...` 通過；PostgreSQL 測試的失敗清單記入驗收紀錄並對應到負責 ticket。
