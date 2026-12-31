# 部署 Corgi 與接入消費端

[English](README.md) | 繁體中文

[新專案設定](../docs/guides/new-project.md) · [資料庫](../db/README.zh-TW.md) · [節點與連線](../docs/guides/outbound-sessions-deploy.md) · [故障驗收](../docs/architecture/execution.md)

**先決定資料範圍。** 新環境使用獨立空庫、成果儲存、加密金鑰、簽章種子、入口與節點身分。既有站台更新程式時，先以此次發布的遷移檔執行 `migrate`、`validate`，再更換 Gateway。V1 的校驗碼不符，代表資料庫早於 `1.0.0-rc.1`，須另建空庫，或做[一次性轉換](container/README.zh-TW.md#rc1-之前建立的站台)。

已用 Docker Compose 執行單一 Gateway 的站台，請用[容器站台更新腳本](container/README.zh-TW.md)換版。雙實例故障轉移驗收請見[本機 HA 部署](ha/README.zh-TW.md)。

## 本機試用

只需要 Docker Compose v2，在專案根目錄執行。[quickstart](quickstart/docker-compose.yml) 啟動一個 Gateway、PostgreSQL 與 Redis，只開放本機連線。加密金鑰、簽章種子與登入權杖在第一次啟動時產生並保留在資料卷，成果存於本機資料卷，不需要 S3。

```sh
docker compose -f deploy/quickstart/docker-compose.yml up -d --build --wait
docker compose -f deploy/quickstart/docker-compose.yml exec gateway corgi-gateway create-admin --user admin --workspace main
docker compose -f deploy/quickstart/docker-compose.yml exec gateway cat /keys/admin-token
```

以最後一個指令顯示的權杖登入 <http://localhost:8080/admin/>。請使用 `localhost`，改用其他主機名稱會因來源不符而無法登入。埠號被占用時，以 `CORGI_PORT` 指定其他埠號，每個指令都要帶上。

以 `docker compose -f deploy/quickstart/docker-compose.yml down` 停止並保留資料，加上 `-v` 會一併刪除資料與金鑰。

## 從原始碼啟動單一 Gateway

適合開發與試用。準備 Go（版本見 [go.mod](../go.mod)）、Flyway CLI 或 Docker、PostgreSQL 16、Redis，以及 S3 相容儲存。`1.0.0-rc.1` 之前建立的資料庫需要重建，或做[一次性轉換](container/README.zh-TW.md#rc1-之前建立的站台)。

1. 以秘密管理工具注入資料庫連線。設定 `GATEWAY_DATABASE_HOST` 等分項變數時，Flyway 與 Gateway 會共用。也可以分別設定 Flyway 的 `FLYWAY_URL`（JDBC）、`FLYWAY_USER`、`FLYWAY_PASSWORD`，以及 Gateway 的 `GATEWAY_DATABASE_URL`，兩者指向同一個資料庫。
2. 設定 `GATEWAY_REDIS_ADDRS`（逗號分隔的 `host:port`）與 `GATEWAY_PUBLIC_URL`（對外網址含部署前綴，省略 `/v1`）。
3. 注入 `GATEWAY_ENCRYPTION_KEY` 與 `GATEWAY_SIGNING_SEED`，各為 32 位元組的標準 Base64。需要輪替時改用 `GATEWAY_ENCRYPTION_KEYS`，格式為 `<版本>:<base64>`，以逗號分隔。要連到內網的直連 Agent 時，另設 `GATEWAY_UPSTREAM_ALLOWLIST`（CIDR 或主機名稱）。
4. 設定 `GATEWAY_S3_ENDPOINT`（必須是 `https`）、`GATEWAY_S3_REGION`、`GATEWAY_S3_BUCKET` 與 AWS SDK 可讀取的憑證，並確認 bucket 可讀寫。單機也可改用 `GATEWAY_ARTIFACT_DIR` 指定本機目錄，並將 `GATEWAY_DEVELOPMENT` 設為 `true`。
5. 要使用管理台時，先依[前端說明](../ui/README.zh-TW.md)建置，再將 `GATEWAY_ADMIN_DIR` 指向 `ui/admin/dist` 的絕對路徑，入口為 `/admin/`。

全部設定見 [gateway.env.example](gateway.env.example)。

```sh
scripts/flyway.sh migrate
scripts/flyway.sh validate
go run ./cmd/corgi-gateway --mode=all
```

`/readyz` 回 200 後，[建立第一位管理者](#3-啟動-gateway)。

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

**分別記錄 Gateway、UI、節點、SDK 與兩端服務的版本和實際產物摘要。** 預設同版。若只修 Gateway，先確認三語 SDK、契約、節點依賴及 SQL 無差異，通過相應整合測試才保留原消費端及節點。SDK 有變時須重建受影響的服務，核對 Java 包內唯一 SDK 或 Go 內附來源，勿只憑檔名或版本號判定。

### 在目標端離線預檢

在任何資料庫操作前，以服務帳號進入已驗明來源、唯讀且獨立的版本目錄。從可信管道取得完整提交與建置端 `shasum -a 256 SHA256SUMS` 的第一欄，分別注入下列變數。不要從待驗目錄自行產生預期值。先驗證發布來源，因為接下來會執行套件中的腳本和 Gateway。

依 [設定範本](gateway.env.example) 注入實際服務環境。至少提供 PostgreSQL URL 或主機、庫名與帳號，Redis 位址、加密金鑰或金鑰組及簽章種子。機密檔使用版本目錄外的絕對路徑，僅授權服務帳號讀取。明確設定 `GATEWAY_MODE`，啟動時沿用，不再用命令列覆寫。正式環境另核對 HTTPS、受信代理、Redis ACL、管理登入與共用成果儲存。不要載入部署帳號。

```sh
set -eu
: "${CORGI_REVISION:?}" "${CORGI_MANIFEST_SHA256:?}"
deploy/release.sh preflight
```

需要 Bash、shasum、Python 3 與目標平台可執行的 Gateway。預檢核對清單摘要、檔案集合、校驗碼、版本與基線，拒絕符號連結，再以 `bin/corgi-gateway check-config` 解析設定與機密檔。未識別的服務變數會使預檢失敗。失敗即停止，核對範本、檔案權限及版本來源後再試。勿把日誌、機密或額外 SQL 放進版本目錄。

預檢不寫檔、不連線、不遷移、不啟動服務。它無法確認連線字串可用、憑證有效、物件權限或入口路由。容器更新的 `check` 與 `status` 會經 SSH 在遠端寫入檢查腳本，不適合作離線預檢。

## 2. 準備資料庫

以下從版本目錄執行 [release.sh](release.sh)。在另一台主機須由發布管道設定完整 CORGI_REVISION。使用 PostgreSQL 16、psql、Flyway CLI 或 Docker。腳本適用於單一 DNS 名稱或 IPv4 及簡單庫名，以 `GATEWAY_DATABASE_SCHEMA` 指定 public 以外的 schema，以 `PGSSLMODE` 指定 TLS。更複雜的連線依[資料庫指南](../db/README.zh-TW.md)分別設定 JDBC 及 psql，核對同一實例、庫、schema 後操作。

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

服務管理器使用獨立執行帳號與同一版本目錄。執行帳號需要讀取版本目錄及寫入成果儲存的權限。移除部署帳號及 Flyway 變數。

以 [gateway.env.example](gateway.env.example) 為範本準備環境變數，另設 `CORGI_REVISION` 為完整提交。機密由受限的服務設定或 `_FILE` 檔案注入，勿寫入公開腳本、映像、瀏覽器或日誌。重啟與同環境多實例保留原本的金鑰。

以 `deploy/release.sh start` 作為前景服務命令，用 `GATEWAY_MODE` 選擇 `all`、`control-plane`、`data-plane` 或 `worker`。腳本驗證版本、設定管理 UI 目錄並 exec Gateway。服務管理器負責重啟策略。其他變數見[Gateway 設定](../cmd/corgi-gateway/README.zh-TW.md)。

**建立第一位管理者。** 以與 Gateway 相同的環境變數執行一次。帳號省略時使用 `GATEWAY_ADMIN_USER`。以 LDAP 登入時另加 `--directory-subject` 指定目錄中的 DN。已有可登入的 `superadmin` 時命令會拒絕執行，之後的管理者與成員都在管理台新增。

```sh
bin/corgi-gateway create-admin --user admin --workspace main --workspace-name '主要工作區'
```

**健康檢查。** 四種模式都在 `GATEWAY_LISTEN` 提供兩個不需憑證的端點。負載平衡器與啟動檢查使用 `/readyz`，存活檢查使用 `/healthz`，以免相依服務中斷時重啟正常的程序。同一主機執行多個模式時，各自指定不同的 `GATEWAY_LISTEN`。

| 端點 | 200 | 503 |
| --- | --- | --- |
| `/healthz` | 程序可回應 | |
| `/readyz` | PostgreSQL 與 Redis 都可用 | 任一不可用，內容列出是哪一個 |

**登入限制。** 登入失敗次數依帳號與來源位址計算，所有執行個體共用。經反向代理時設定 `GATEWAY_TRUSTED_PROXIES`，並由代理覆寫 `X-Forwarded-For`，否則所有人會共用代理的來源額度。

反向代理保留完整來源、查詢參數、Authorization、A2A-Version、A2A-Extensions 及 SSE，覆寫 `X-Forwarded-Proto` 並停用串流緩衝。若入口帶有路徑前綴，確認送往 Gateway 的 API 路徑以 `/v1` 開頭，管理台依 `GATEWAY_ADMIN_BASE_PATH` 掛載。各 JVM、容器、工作站與瀏覽器均須信任正確 TLS 憑證。

設定 `GATEWAY_PUBLIC_URL` 後執行 `deploy/release.sh probe`（curl、Python 3，私人信任錨可用 CURL_CA_BUNDLE）。腳本檢查 JWKS 的 JSON 及管理 UI 入口 HTML。再以新瀏覽器驗證實際資產、具名登入、重載、登出後 401 及來源限制。

## 4. 驗收

1. 依[新專案設定](../docs/guides/new-project.md)配置身分、節點與發布目標。整合測試使用[獨立測試庫](../integration/README.zh-TW.md)。
2. 將探索、JWKS、子案與節點請求送控制面，Card、A2A 與 MCP 送資料面。以[三語 SDK](../docs/guides/consumer-integration.md#三語-sdk-串流)測試 SSE，調整用戶端與代理逾時，確認事件逐筆抵達。
3. 依 [OpenAPI 3.1](../contracts/openapi-v1.json) 核對 Outbound 連線與任務執行，跨副本查回任務並[離線驗簽](../contracts/a2a.md#離線驗證執行回條)。
4. 需要子案時設定 `GATEWAY_SUBPROJECT_CREATORS`（以逗號分隔 Access Client ID），以建立用 Key [驗證跨案拒絕](../examples/subproject-provisioning/README.zh-TW.md)。驗收後移除臨時授權，紀錄存於版本控制外。

## 5. 切流與回復

換版前保留上一版完整目錄、摘要、服務設定及金鑰版本。停止新受理，排空任務與事件投遞，記錄未結案件及冪等鍵。先完成資料庫與成果物的一致備份，在隔離環境演練還原及舊版啟動，再核准遷移。新舊版分開存放。用服務管理器執行新版的 `deploy/release.sh start`，先保持入口隔離。

對每個實例指定內部根網址 `INSTANCE_URL`，確認兩項皆為 200。再對控制面入口設定 `GATEWAY_PUBLIC_URL` 和管理台路徑，執行最後一行。

```sh
set -eu
for path in healthz readyz; do
  code=$(curl -q -sS --max-time 5 -o /dev/null -w '%{http_code}' "${INSTANCE_URL:?}/$path")
  test "$code" = 200
done
deploy/release.sh probe
```

確認合成任務的授權、完成回條與帳務一致，檢查錯誤率、等待時間及積壓後逐步放量。就緒持續失敗、拒絕規則失效或對帳不符時立即撤流，停止新認領，保留稽核及故障時間。

1. 結構相容時停止新版，恢復上一版目錄、設定與預期摘要。依舊版能力執行 `verify` 或 `preflight`，由部署帳號執行舊版 `check-db`，通過才交由服務帳號重新啟動。
2. 結構不相容或驗證失敗時維持停寫。由資料庫管理者使用演練過的反向轉換，或將備份還原至隔離新庫，搭配同一時間點的成果及可解密的金鑰。核對備份後新增的任務、回條、事件與扣款，再切換連線。不得直接覆蓋原庫或重送未確認的工作。
3. 單機 Compose 依[容器回復流程](container/README.zh-TW.md)使用 `deploy/container/update-site.sh "$site" rollback`。外部入口探測失敗時先核對目前映像與最後一次成功換版紀錄，外部探測不會觸發自動回復。
4. 重跑健康、入口及合成驗收，按原冪等鍵查回未結案件，確認無漏件或重複扣款才恢復流量。

## 6. 本機 CI

在原始碼根目錄使用已備妥 Go 相依套件的隔離環境，將 `TMPDIR` 指向既有專用暫存目錄，Go 快取也放在隔離環境。執行 `bash deploy/test-preflight.sh`。測試編譯 Gateway，搭配合成版本目錄驗證成功與拒絕案例，結束後清除測試套件。CI 只測試，不發布。

## 7. 部署改善待辦與放行條件

依 [2026-12-26 審查時的需求索引](../docs/requirements/README.zh-TW.md)，RC1 尚未發布，W6 僅部分通過。**維持正式流量未放行**，先在隔離環境驗收。同一候選版的證據須附提交、產物摘要、測試條件與結果。W6 進度沿用[既有任務表](../docs/requirements/ai-performance/tasks.md)的 G60、G61。

### P0　正式切流或不相容遷移前

- **正式切流前補齊故障與效能證據。** [W6 演練](../docs/requirements/ai-performance/w6.md)的單次復原時間無法推算正式環境 P95。切換共用儲存後，跨副本以原冪等鍵核對任務、事件、成果、回條與帳務，確認無漏件、重複扣款或重複外部操作。依[驗收矩陣](../docs/requirements/ai-performance/acceptance.md)通過 E1–E3 的重開、撤權與斷線續查，完成 L1 各負載至少 100 個合格樣本的量測。取得額度授權後，再驗收實模品質 A1 與隔離 A2。
- **不相容遷移前證明資料可共同復原。** [轉換流程](container/README.zh-TW.md#rc1-之前建立的站台)的備份目錄與列數檢查無法證明舊版可讀。先訂可容忍的資料損失量與復原時間，再依第 5 節於空白隔離環境還原同一時間點的資料庫、成果物與對應金鑰。以舊版讀取、解密及驗簽，核對備份後增量，記錄實際資料缺口與耗時，兩者達標才可遷移。

### P1　依接入、換版與換鑰時機處理

- **Direct 取消。** [Gateway 的取消實作](../cmd/corgi-gateway/control.go)直接回傳成功，上游可能繼續執行並計費。暫緩接入必須中止的工作。以合成上游觀察實際停工、取消逾時與遲到結果，核對最終狀態及費用，明訂無法中止時的回應與對帳責任。
- **入口探測失敗。** [容器換版](container/README.zh-TW.md)完成後才探測入口，失敗時新版可能仍在執行。演練代理故障與新版故障，確認告警送達、值班人員接手並維持撤流。比對映像與最後成功紀錄，分別修復代理或人工回復版本，通過第 5 節複驗才恢復流量。
- **換鑰與最小權限。** [事件與帳務](../cmd/corgi-gateway/main.go)使用單一現行金鑰，換鑰可能使歷史資料無法解密。受控保留舊鑰，演練換鑰與回復，兩階段都須能解密歷史事件並核對帳務。以允許及拒絕案例逐項驗證[資料庫角色](../db/README.zh-TW.md)、Redis ACL、私有成果物與備份存取範圍。

### P2　補測管理操作的錯誤回應

[系統規格](../SPEC.md)已區分兩種情況：授權遭拒回 403，授權通過但缺少處理器回 503。依[控制面組裝說明](../internal/controlplane/README.zh-TW.md)補上兩者的測試。

### 審查證據界線

當次通過離線預檢（實際 Gateway 搭配替身）、契約、設定、加密與跨專案事件機密隔離測試。尚未以乾淨候選版完成打包、託管 CI、管理台、全量 race 或三語整合。未實測資料庫遷移、Redis、物件儲存、SSH、容器、TLS、登入、外部入口、切流、備份還原、叢集切換、負載及實模。放行前須另以合成交易走完佇列、上游與成果讀回，入口探測僅涵蓋 JWKS 與管理台 HTML。
