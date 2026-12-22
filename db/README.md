# 資料庫 schema

Schema 只由 Flyway 管理，版本檔放在 `db/migrations/`，設定見 `flyway.toml`。

```sh
set -eu
: "${FLYWAY_URL:?請注入 JDBC URL}" "${FLYWAY_USER:?請注入資料庫使用者}" "${FLYWAY_PASSWORD:?請注入密碼}"
scripts/flyway.sh migrate
scripts/flyway.sh validate
```

- 有本機 `flyway` CLI 就用它，否則 `scripts/flyway.sh` 以固定版本的 `flyway/flyway` 容器映像執行（容器內的 `127.0.0.1`／`localhost` 自動改為 `host.docker.internal`）。
- [V1](migrations/V1__baseline.sql) 是唯一初始結構，依外鍵相依順序分段。只適用於空庫，不轉移舊資料。站台若要保留資料，由站台自行準備[一次性轉換](../deploy/container/README.md#資料表有變更時)。
- Gateway 啟動時比對 `flyway_schema_history` 最新成功版本與 `db/migrations` 最大版本號，不一致拒絕啟動。
- 清空重建只限本地或測試資料庫：`FLYWAY_CLEAN_DISABLED=false scripts/flyway.sh clean`，再 `migrate`。
- Go 測試用 `internal/testdb`：以遷移內容雜湊命名範本資料庫，每個測試複製一份獨立資料庫；`GATEWAY_TEST_DATABASE_URL` 需具 `CREATEDB`。
- 若使用 Compose，請安排一次性 Flyway 作業並等待 migrate、validate 都成功後才啟動 Gateway。詳見[空庫部署與必要物件檢查](../deploy/README.md)。
