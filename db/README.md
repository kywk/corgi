# 資料庫 schema

Schema 只由 Flyway 管理，版本檔放在 `db/migrations/`，設定見 `flyway.toml`。

```sh
export FLYWAY_URL=jdbc:postgresql://<主機>:<埠>/<資料庫> FLYWAY_USER=<帳號> FLYWAY_PASSWORD=<密碼>
scripts/flyway.sh migrate
scripts/flyway.sh validate
```

- 有本機 `flyway` CLI 就用它，否則 `scripts/flyway.sh` 以固定版本的 `flyway/flyway` 容器映像執行（容器內的 `127.0.0.1`／`localhost` 自動改為 `host.docker.internal`）。
- `V1__baseline.sql` 以 `-- section: <領域>` 分區；每個領域另有 `-- section: <領域>/links`（外鍵、觸發器、檢視，放在所有表之後）。分區主責見[分工任務](../docs/requirements/single-track/delegation.md)。
- Gateway 啟動時比對 `flyway_schema_history` 最新成功版本與 `db/migrations` 最大版本號，不一致拒絕啟動。
- 清空重建只限本地或測試資料庫：`FLYWAY_CLEAN_DISABLED=false scripts/flyway.sh clean`，再 `migrate`。
- Go 測試用 `internal/testdb`：以遷移內容雜湊命名範本資料庫，每個測試複製一份獨立資料庫；`GATEWAY_TEST_DATABASE_URL` 需具 `CREATEDB`。
- compose 內由一次性 `flyway` 服務套用，Gateway 等它成功後才啟動。
