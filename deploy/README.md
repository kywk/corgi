# 從空庫部署 Corgi 與驗收子專案

適用於 SP7 完成後的實驗環境。先確定要部署的 Git 提交，讓 Gateway、UI、節點、SQL 與下游 SDK 都來自同一份原始碼。這次重構直接改寫初始結構，**即使現有資料庫也顯示 V18，仍要建立另一個專用空庫**。保留原庫、原設定和原入口，切勿清庫、回填、修改歷史校驗碼或讓新舊服務共寫。

## 1. 建置與記錄版本

從乾淨的儲存庫根目錄執行。依 go.mod 使用 Go 1.27.5，UI 需要 Node.js 22.12 以上及 npm。下列指令建置目前平台的執行檔。異平台請在目標平台建置或使用對應的映像建置流程。

```sh
set -eu
git status -sb
test -z "$(git status --porcelain)"
git rev-parse HEAD
mkdir -p bin
go build -o bin/gateway ./cmd/gateway
go build -o bin/corgi-node ./cmd/node
npm ci --prefix ui
npm run build --prefix ui
test -s ui/admin/dist/index.html
go version -m bin/gateway
```

記下完整 SHA，核對執行檔的 vcs.revision 或映像的 org.opencontainers.image.revision。交付 Gateway、ui/admin/dist、節點執行檔及同版的 db/migrations、db/flyway.toml、scripts/flyway.sh。保留原相對路徑，勿把私人設定、憑證、測試資料或成果目錄打包進去。

## 2. 建立及核對資料庫

由資料庫管理者提供專用空白 PostgreSQL 與部署帳號，本機驗證使用 PostgreSQL 17。設定 [Flyway](../db/README.md) 的 JDBC URL、帳號及密碼。Gateway 的 GATEWAY_DATABASE_URL 使用 PostgreSQL 連線字串，需指向同一主機、資料庫與 schema。不要使用測試範本的連線。

```sh
set -eu
scripts/flyway.sh info
scripts/flyway.sh migrate
scripts/flyway.sh validate
scripts/flyway.sh info
```

執行前先確認目的庫為空。核對本版 V1–V18 全部成功且無待套用項目。validate 必須使用同版 SQL，尤其 V12 與 V18。Gateway 啟動只檢查最高版本。另用與 Gateway 相同的資料庫及搜尋路徑執行以下唯讀查詢，預期零列。

在 psql 用戶端設定 PGHOST、PGPORT、PGDATABASE、PGUSER 及安全的認證來源後，從根目錄執行[必要資料表與檢視檢查](check-subproject.sql)。

```sh
set -eu
missing=$(psql -XAtq -v ON_ERROR_STOP=1 -f deploy/check-subproject.sql)
if [ -n "$missing" ]; then
  printf '缺少資料表或檢視\n%s\n' "$missing" >&2
  exit 1
fi
```

驗證失敗或缺表時停止啟動，核對目標庫、搜尋路徑、SQL 來源及校驗碼。不要用 repair 或手動建表跳過差異。

## 3. 啟動與連線

1. 依[環境變數清單](../README.md#啟動獨立服務)透過機密管理工具注入資料庫連線、初始管理權杖、32 bytes 的 base64 加密金鑰與 [LDAP 設定](../contracts/http-v1.md#ldap-登入設定)。同一套新環境的所有實例及後續重啟要使用同一把加密金鑰。
2. GATEWAY_PUBLIC_BASE_URL 設為對外 HTTPS 基底，含部署前綴。GATEWAY_ADMIN_ORIGIN 只含外部協定、主機與必要的埠。使用子路徑時同步核對管理設定的 base_path。設定可持久寫入的成果目錄或共用 S3，兩者擇一。設定反向代理保留授權標頭、下載查詢字串及串流，依[常駐連線指南](../docs/guides/outbound-sessions-deploy.md)檢查 WebSocket 與長輪詢。
3. 從根目錄執行 `GATEWAY_ADMIN_DIR="$PWD/ui/admin/dist" ./bin/gateway`，或在服務管理器設定等效的絕對路徑。從內部監聽位址檢查 GET /healthz 回 200，再從外部 HTTPS 基底驗證管理頁及 API。不要停用 TLS 驗證。健康檢查本身無法證明授權、資料結構與派工皆正常。
4. 透過初始管理會話建立第一位管理員，再設定具名角色與 Workspace 指派。驗證兩名管理員分開登入、登出及跨區拒絕。建立 A、B 工作區、來源母案及兩端的資源授權。依 [Manager](nodes/manager.md)、[Worker](nodes/worker.md) 與[發布流程](../docs/guides/agent-publication.md)重新核發節點身分、連接 Provider、同步模型、核准能力與發布。核對節點心跳、Provider 連線及模型可用性。
5. 建立來源 Access Client，設定母案動作、目標上限與個別 Key 權限。依[註冊指南](../docs/guides/consumer-registration.md)在母案核准需求。另在母案子專案頁開放建立權。子案仍需逐案配置及啟用。若設定[任務成功費預算](../contracts/http-v1.md#任務成功費預算與彙總)，請核對幣別、費率、模式與上限。未設定為 none，hard 零額度會拒絕正費用。

## 4. 交給下游前的檢查

- 使用[下游改接清單](../docs/guides/subproject-consumer.md)交付版本、入口、身分及測試資料。全新資料庫重新核發 ID 與 Key，請勿沿用舊設定中的配給、任務或憑證。
- 先以[單案範例](../examples/subproject/README.md)建立及查回專用測試案，再由管理員啟用 writer。用實際下游服務送件，逐案核對一次派工、結果、附件下載、收據及預留轉結算。跨區移轉、封存及明拒只對可拋棄的測試案操作。
- 若入口檢查失敗，停止導入流量，保留新庫及紀錄供查核。需要恢復時以原服務、原設定及原庫成套恢復。切換後已有新業務寫入時，先核對兩邊資料與未結任務，避免重送。
- [隔離測試指令](../integration/README.md)會使用測試範本與測試身分，只能指向另外的隔離測試庫。環境驗收與本機回歸分開記錄。真實位址、憑證及實際驗收紀錄只存於 Git 忽略的私人目錄。
