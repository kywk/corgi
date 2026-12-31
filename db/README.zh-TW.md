# 資料庫 schema

[English](README.md) | 繁體中文

Schema 只由 Flyway 管理，版本檔放在 `db/migrations/`，設定見 `flyway.toml`。

```sh
set -eu
: "${FLYWAY_URL:?請注入 JDBC URL}" "${FLYWAY_USER:?請注入資料庫使用者}" "${FLYWAY_PASSWORD:?請注入密碼}"
scripts/flyway.sh migrate
scripts/flyway.sh validate
```

- 有本機 `flyway` CLI 就用它，否則 `scripts/flyway.sh` 以固定版本的 `flyway/flyway` 容器映像執行（容器內的 `127.0.0.1`／`localhost` 自動改為 `host.docker.internal`）。
- [V1](migrations/V1__baseline.sql) 是初始結構，依外鍵相依順序分段，自 `1.0.0-rc.1` 起凍結。V2 至 V5 依序加入監控事件、事實、容量與彙總。後續調整新增下一個版本檔，同步更新 [SchemaVersion](../internal/platform/database/database.go)。已發布版本檔的摘要列在 [migrations.sha256](../contracts/baseline/migrations.sha256)，內容有變動時測試會失敗。
- 新的版本檔要讓上一版 Gateway 照常運作，因此可以先 `migrate` 再逐一換版，也能直接退回舊映像。
- Gateway 啟動時檢查 `flyway_schema_history`。資料庫版本比程式舊，或有失敗的遷移，就拒絕啟動。比程式新時記錄警告並繼續。
- `1.0.0-rc.1` 之前建立的資料庫，V1 校驗碼不同，需要重建或[一次性轉換](../deploy/container/README.zh-TW.md#rc1-之前建立的站台)。
- 清空重建只限本地或測試資料庫：`FLYWAY_CLEAN_DISABLED=false scripts/flyway.sh clean`，再 `migrate`。
- Go 測試用 `internal/testdb`：以遷移內容雜湊命名範本資料庫，每個測試複製一份獨立資料庫；`GATEWAY_TEST_DATABASE_URL` 需具 `CREATEDB`。
- 若使用 Compose，請安排一次性 Flyway 作業並等待 migrate、validate 都成功後才啟動 Gateway。詳見[空庫部署與必要物件檢查](../deploy/README.zh-TW.md)。
