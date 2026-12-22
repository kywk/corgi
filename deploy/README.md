# 部署 Corgi 與接入消費端

[新專案設定](../docs/guides/new-project.md) · [資料庫](../db/README.md) · [節點與連線](../docs/guides/outbound-sessions-deploy.md) · [故障驗收](../docs/architecture/execution.md)

**先決定資料範圍。** 新環境使用獨立空庫、成果儲存、加密金鑰、簽章種子、入口與節點身分。既有站台若更新同一 V1 結構的程式，先以此次發布的 Flyway 遷移檔驗證既有庫。若版本或校驗碼不符，須另建空庫，或依[保留資料的做法](container/README.md#資料表有變更時)轉換。

已用 Docker Compose 執行單一 Gateway 的站台，請用[容器站台更新腳本](container/README.md)換版。雙實例故障轉移驗收請見[本機 HA 部署](ha/README.md)。

## 1. 鎖定版本並建置

從乾淨的 Git checkout 執行 [build.sh](build.sh)。需要 Bash、Git、tar、shasum、Go（依 go.mod 選用 1.27.5）、Node.js 22.12 以上與 npm。輸出目錄放在工作樹外，使用目標 OS 與 CPU 建置。節點若在另一平台，從同一提交另建一包。建置環境不應注入執行期機密。

```sh
set -eu
export CORGI_REVISION="$(git rev-parse HEAD)"
release="$HOME/corgi-releases/$CORGI_REVISION"
mkdir -p "$HOME/corgi-releases"
deploy/build.sh "$release"
"$release/deploy/release.sh" verify
```

帶走整個版本目錄，保留執行權限。目錄含 `corgi-gateway`、`corgi`、管理 UI、Flyway 設定及 SQL。首次下載相依套件需要連線。目錄已存在或建置失敗時，保留失敗輸出另建新目錄。切勿啟動不完整版本。由可信發布管道另交付預期 SHA 和 SHA256SUMS 的摘要，先驗來源再在目標端執行 verify。套件內校驗碼只能檢查完整性。

**分別記錄 Gateway、UI、節點、SDK 與兩端服務的版本和實際產物摘要。** 預設同版。若只修 Gateway，先確認三語 SDK、契約、節點依賴及 SQL 無差異，通過相應整合測試才保留原消費端及節點。SDK 有變時須重建受影響的服務，核對 Java 包內唯一 SDK 或 Go 內附來源，勿以 SNAPSHOT 名稱判定。

## 2. 準備資料庫

以下從版本目錄執行 [release.sh](release.sh)。在另一台主機須由發布管道設定完整 CORGI_REVISION。使用 PostgreSQL 16、psql、Flyway CLI 或 Docker。腳本適用於單一 DNS 名稱或 IPv4、public schema 及簡單庫名。複雜連線、其他 schema 或另有 TLS 參數時依[資料庫指南](../db/README.md)分別設定 JDBC 及 psql，核對同一實例、庫、schema 後操作。

```sh
cd "$release"
deploy/release.sh verify
# 只示範欄位。由部署程序另注入 FLYWAY_PASSWORD。
export PGHOST=db.example.invalid PGPORT=5432 PGDATABASE=corgi_isolated PGUSER=corgi_deploy
# 只在首次佈建時執行，核對 DBA 交付的空庫後手動填寫確認值。
CONFIRM_EMPTY_DB=db.example.invalid:5432/corgi_isolated deploy/release.sh init-db
```

既有資料庫執行 `deploy/release.sh check-db`。兩個命令都從上述欄位產生 JDBC URL，使用同一部署帳號。`init-db` 確認目標及無使用者關聯後才執行 migrate，再執行 validate。`check-db` 直接執行嚴格 Flyway validate，檢查此次發布的遷移版本及校驗碼。保留 Flyway 輸出。容器版 Flyway 需能解析同一 DB，特別注意 localhost 與主機網路。

## 3. 啟動 Gateway

服務管理器使用獨立執行帳號、同一版本目錄與以下設定。移除部署帳號及 Flyway 變數。執行帳號需要讀取版本目錄及寫入成果儲存的權限。機密由受限服務設定注入，勿寫入公開腳本、映像、瀏覽器或日誌。

| 設定 | 核對方式 |
| --- | --- |
| CORGI_REVISION、GATEWAY_DATABASE_URL | 完整提交及指向已驗庫的 PostgreSQL 服務連線。Gateway 不執行 DDL |
| GATEWAY_REDIS_ADDRS、GATEWAY_REDIS_PASSWORD | 共用 Redis 位址及密碼，依單機、Sentinel 或 Cluster 設定 |
| GATEWAY_ENCRYPTION_KEY、GATEWAY_SIGNING_SEED | 分別產生標準 Base64 編碼的 32 bytes 隨機值。重啟與同環境多實例保留原設定 |
| GATEWAY_ADMIN_TOKEN、GATEWAY_ADMIN_USER | 選用管理登入設定。使用已有 Workspace 成員資格的管理者 ID，或設定 LDAP |
| GATEWAY_PUBLIC_URL、GATEWAY_ADMIN_BASE_PATH | 例如 `https://gateway.example.invalid` 與 `/admin` |
| GATEWAY_S3_BUCKET、GATEWAY_S3_REGION、GATEWAY_S3_ENDPOINT | 多實例使用私有 S3／MinIO bucket 及 AWS SDK 憑證鏈，自訂端點使用 HTTPS。單機開發可依 Gateway 設定啟用本機成果目錄 |
| GATEWAY_LISTEN | 預設 `:8080`。依私有網路設定監聽位址 |

以 `deploy/release.sh start --mode=all` 作為前景服務命令，亦可指定 `control-plane`、`data-plane` 或 `worker`。腳本驗證版本、設定管理 UI 目錄並 exec Gateway。服務管理器負責重啟策略。其他變數見[Gateway 設定](../cmd/corgi-gateway/README.md)。

反向代理保留完整來源、查詢參數、Authorization、A2A-Version、A2A-Extensions 及 SSE，覆寫 `X-Forwarded-Proto` 並停用串流緩衝。若入口帶有路徑前綴，確認送往 Gateway 的 API 路徑以 `/v1` 開頭，管理台依 `GATEWAY_ADMIN_BASE_PATH` 掛載。各 JVM、容器、工作站與瀏覽器均須信任正確 TLS 憑證。

設定 `GATEWAY_PUBLIC_URL` 後執行 `deploy/release.sh probe`（curl、Python 3，私人信任錨可用 CURL_CA_BUNDLE）。腳本檢查 JWKS 的 JSON 及管理 UI 入口 HTML。再以新瀏覽器驗證實際資產、具名登入、重載、登出後 401 及來源限制。

## 4. 驗收

1. 依[新專案設定](../docs/guides/new-project.md)配置身分、節點與發布目標。整合測試使用[獨立測試庫](../integration/README.md)。
2. 將探索、JWKS、子案與節點請求送控制面，Card、A2A 與 MCP 送資料面。以[三語 SDK](../docs/guides/consumer-integration.md#三語-sdk-串流)測試 SSE，調整用戶端與代理逾時，確認事件逐筆抵達。
3. 依 [OpenAPI 3.1](../contracts/openapi-v1.json) 核對 Outbound 連線與任務執行，跨副本查回任務並[離線驗簽](../contracts/a2a.md#離線驗證執行回條)。
4. 需要子案時設定 `GATEWAY_SUBPROJECT_CREATORS`（以空白分隔 Access Client ID），以建立用 Key [驗證跨案拒絕](../examples/subproject-provisioning/README.md)。驗收後移除臨時授權，紀錄存於版本控制外。
