# Gateway 跨元件驗收

從專案根目錄執行 `bash integration/run.sh`。需要 Go、Docker、OpenSSL 和 Bash。腳本建立一次性 PostgreSQL 17 與 Redis 7，僅對本機開放隨機連接埠，結束時回收容器。

1. 透過 `scripts/flyway.sh migrate validate` 從空庫建立 V1 範本。
2. 執行 `go test -race -count=1 ./internal/... ./cmd/... ./runtime/...`。[Gateway 測試](../cmd/corgi-gateway/main_test.go)從範本複製隔離資料庫，驗證專案授權、發布與 A2A 名片、任務歸屬、子專案冪等與修訂衝突。
3. 建置 Gateway 並分別啟動四種模式，檢查 SIGINT 或 SIGTERM 後的結束狀態。

單獨執行 Go 測試時，未設定 `GATEWAY_TEST_DATABASE_URL` 會略過 PostgreSQL 案例。這組測試不涵蓋 Redis Sentinel 或 Cluster 故障切換、實體 S3、外部 LDAP、遠端模型與公開 Webhook 服務。
