# 部署 Corgi 與接入消費端

[新專案設定](../docs/guides/new-project.md) · [資料庫](../db/README.md) · [節點與連線](../docs/guides/outbound-sessions-deploy.md) · [驗收矩陣](../docs/requirements/subproject/sp8/acceptance.md)

**先決定資料範圍。** 新環境使用獨立空庫、成果目錄、加密金鑰、入口與節點身分。既有站台若只更新程式，先用同一版 SQL 驗證既有庫。版本號同為 V18 仍可能有不同的初始結構或校驗碼。驗證不符就停止，另外建庫，不在舊庫 clean、repair、回填或重跑初始化。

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

帶走整個版本目錄，保留執行權限。目錄含 Gateway、管理 UI、corgi-node、worker-mcp、消費端 CLI、Flyway 設定及 SQL。首次下載相依套件需要連線。目錄已存在或建置失敗時，保留失敗輸出另建新目錄。切勿啟動不完整版本。由可信發布管道另交付預期 SHA 和 SHA256SUMS 的摘要，先驗來源再在目標端執行 verify。套件內校驗碼只能檢查完整性。

**分別記錄 Gateway、UI、節點、SDK 與兩端服務的版本和實際產物摘要。** 預設同版。若只修 Gateway，先確認三語 SDK、契約、節點依賴及 SQL 無差異，通過相應整合測試才保留原消費端及節點。SDK 有變時須重建受影響的服務，核對 Java 包內唯一 SDK 或 Go 內附來源，勿以 SNAPSHOT 名稱判定。

## 2. 準備資料庫

以下從版本目錄執行 [release.sh](release.sh)。在另一台主機須由發布管道設定完整 CORGI_REVISION。使用 PostgreSQL 17、psql、Flyway CLI 或 Docker。腳本適用於單一 DNS 名稱或 IPv4、public schema 及簡單庫名。複雜連線、其他 schema 或另有 TLS 參數時依[資料庫指南](../db/README.md)分別設定 JDBC 及 psql，核對同一實例、庫、schema 後操作。

```sh
cd "$release"
deploy/release.sh verify
# 只示範欄位。由部署程序另注入 FLYWAY_PASSWORD。
export PGHOST=db.example.invalid PGPORT=5432 PGDATABASE=corgi_isolated PGUSER=corgi_deploy
# 只在首次佈建時執行，核對 DBA 交付的空庫後手動填寫確認值。
CONFIRM_EMPTY_DB=db.example.invalid:5432/corgi_isolated deploy/release.sh init-db
```

日常換版只執行 `deploy/release.sh check-db`。兩個命令都從上述欄位產生 JDBC URL，使用同一部署帳號。init-db 額外確認目標及無使用者關聯後才 migrate。接著 validate，核對最高版本與[必要資料表及檢視](check-subproject.sql)。保留 Flyway 輸出。僅用乾淨的部署環境，勿帶入其他 Flyway 設定或測試範本變數。容器版 Flyway 需能解析同一 DB，特別注意 localhost 與主機網路。

## 3. 啟動 Gateway

服務管理器使用獨立執行帳號、同一版本目錄與以下設定。移除部署帳號及 Flyway 變數。執行帳號需要讀取版本目錄及寫入成果儲存的權限。機密由受限服務設定注入，勿寫入公開腳本、映像、瀏覽器或日誌。

| 設定 | 核對方式 |
| --- | --- |
| CORGI_REVISION、GATEWAY_DATABASE_URL | 完整提交及指向已驗庫的 PostgreSQL 服務連線。Gateway 不執行 DDL |
| GATEWAY_ENCRYPTION_KEY、GATEWAY_BOOTSTRAP_TOKEN | 首次產生 32 bytes 的 base64 金鑰及獨立初始管理憑證。重啟與同環境多實例保留原金鑰 |
| GATEWAY_ADMIN_CONFIG | [管理登入 JSON](../contracts/http-v1.md#ldap-登入設定)，含目錄設定、base_path 與[節點核准](../docs/guides/agent-resource-policy.md)。保留原欄位，所有實例一致 |
| GATEWAY_PUBLIC_BASE_URL、GATEWAY_ADMIN_ORIGIN | 例如 `https://gateway.example.invalid/corgi` 與 `https://gateway.example.invalid`。前者含前綴，後者只有來源 |
| GATEWAY_ARTIFACT_DIR 或 GATEWAY_ARTIFACT_BUCKET | 前者為已建立的持久可寫絕對目錄。多實例用共用儲存，S3 另設 AWS_REGION 及必要的端點與權限 |
| GATEWAY_ADDR | 預設只聽本機。容器內依私網設定，避免直接公開後端連接埠 |

以 `deploy/release.sh start` 作為前景服務命令。它驗證版本、設定管理 UI 目錄並 exec Gateway。服務管理器負責重啟策略。其他變數見[獨立服務](../README.md#啟動獨立服務)。

反向代理保留完整來源、查詢參數、Authorization、串流及 WebSocket Upgrade，停用串流緩衝。使用前綴時讓 Gateway 依 base_path 移除一次，確認 Cookie Path、靜態資產、下載及重新導向都留在預期範圍。根路徑補尾斜線。隔離測試入口另限制來源，CP、惠比特與管理台分開 Cookie、儲存鍵、憑證及後端。各 JVM、容器、工作站與瀏覽器均須信任正確 TLS 憑證。

用只有 GATEWAY_PUBLIC_BASE_URL 的用戶端執行 `deploy/release.sh probe`（curl、Python 3，私人信任錨可用 CURL_CA_BUNDLE）。只查 HTTPS healthz 的 JSON 與入口 HTML，不跟隨轉址。再以新瀏覽器驗證實際資產、具名登入、重載、登出後 401 及來源限制。健康回應無法證明節點可派工。

## 4. 配置並切換

1. 依[新專案設定](../docs/guides/new-project.md)核發身分、啟用節點與配給。在隔離入口先驗兩端正反權限、真實送件、重啟查回、取消與費用。管理試跑和測試替身不能取代實際消費端。整合測試使用[另一套測試庫](../integration/README.md)。
2. 暫停舊入口新件、背景排程與重試，等待在途工作完成。逐案核對未結任務、待回寫、租約、保留款及未對帳費用，未知結果先查原件。停止舊寫入程序，保留無關服務。備份資料庫、成果、消費端資料與快取期限、設定、映像、路由及節點狀態，核對摘要並在隔離位置還原。
3. 先開 Gateway，驗管理會話、兩輪心跳、Provider、授權與舊帳。再逐端換後端與 Web，確認實際映像、前綴、WebSocket 重連、舊入口停收及無雙寫。重建容器後若代理仍指向舊位址，先驗設定再平順重載。
4. 兩端各以新工作階段讀回，再各送一筆合成業務，核對原身分、輸出、模型、attempt、費用及跨案拒絕。確認舊帳未變、無待件或重扣，再恢復預定流量。保存版本、時間、結果及未驗項，移除一次性測試授權。

**復原**　發現錯庫、異常授權、重扣或無法對帳，立即封鎖新收件。保存新系統狀態，排空並停止新寫入者。按備份清單恢復舊庫連線、成果、原身分與相符的 Gateway、節點及消費端，內部驗證健康、權限及帳目後才回切路由。保留新庫查核，禁止兩端同時消費或跨環境重送。個別切換與復原動作由部署環境的操作手冊管理。
