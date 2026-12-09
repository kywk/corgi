# Gateway 跨元件驗收

這套驗收以真實 Gateway 和 PostgreSQL 重播 A2 節點直連、A4 外部 Worker 及 PT 三產品租戶案例。A2、A4 使用內建 Worker 與外部 Worker MCP 轉接器。PT 使用合成宿主、Worker 及資料授權。平台管理者在 fixture 中建立並分配公司 Agent，消費端以 Workspace 的 Project key 及原使用者送件。所有識別與憑證皆在測試環境中建立或設定。 [A2 節點直連](../contracts/agent-nodes-v1.md#舊節點升級與契約案例) · [A4 外部 Worker](../contracts/worker-mcp-v1.md#錯誤與驗收範例) · [PT 租戶驗收](../docs/guides/product-tenant-acceptance.md)

## 執行

需已合併 Gateway 核心、runtime 與 `cmd/worker-mcp`，並備妥可用的 Docker Engine 與 Docker Compose。首次建置會取得 Go 與 PostgreSQL 等映像及 Go 相依套件。從儲存庫根目錄執行以下指令。

```sh
./integration/run.sh
./integration/run.sh A2
./integration/run.sh A4
./integration/run.sh PT
```

每次執行都建立獨立的 Compose project 和 PostgreSQL，結束時清除容器與 volumes。成功時退出碼為 `0`，驗收失敗會輸出失敗案例並傳回非零退出碼。預設重跑 A2、A4 和 PT。合併後的驗收紀錄可保留提交 SHA、執行指令及各案例的測試輸出。

以下指令可從儲存庫根目錄檢查 Go 編譯與 Compose 設定。

```sh
go test ./integration/...
docker compose -f integration/compose.yml config --quiet
bash -n integration/run.sh
```

一般 `go test` 會驗證 PT 合成配置並跳過需隔離環境的案例，`run.sh` 會在 Compose 內啟用它們。

## 消費端治理整合驗收

從儲存庫根目錄執行。`consumer-events.sh all` 使用同一個隔離 Compose project，重播 GA5、GA7–GA17 的跨元件案例。需要共同狀態的案例會啟動兩個 Gateway，透過 PostgreSQL socket 使用同一個測試 schema，並在 loopback 啟動 webhook 收端。每次結束後清除本次的容器與 volumes。

```sh
./integration/consumer-events.sh all
./integration/run.sh PT
./integration/pw10.sh upgrade
./integration/pw10.sh governance-rollback
```

逐案指令與結果，以及管理台重跑方式，見[消費端治理驗收紀錄](../docs/requirements/consumer-governance/acceptance.md#ticket-17-整合驗收)。日常操作見[消費端 Key 治理指南](../docs/guides/consumer-key-governance.md)。

### 退回演練與暫停 Key 清單

`governance-rollback` 以 G0 的 `4d3c80d` 啟動舊 Gateway，再讓目前的 Gateway 在同一份合成資料上執行 G1 至 G3 的遷移。用舊版送件格式，核對有無譜系隔離時的讀取與重送，以及不同使用者仍受隔離。切回 G1 上線前的 Gateway 後，驗證補上的期限仍有效。演練也會在切回前，以唯讀交易核對 G2 暫停盤點，再確認舊 Gateway 會把仍有效的暫停 Key 視為可用。

實際退回 G2 前，從部署環境的私人設定載入唯讀連線 `REPORT_DATABASE_URL`。將清單保存於該環境的 `local/` 私人目錄，交由對應的憑證管理者決定是否先撤銷，再依實作計畫切回。

```sh
report_dir='local/example-environment'
(
  umask 077
  mkdir -p "$report_dir" &&
    psql -X -q --csv --single-transaction --set=ON_ERROR_STOP=1 \
      --dbname="$REPORT_DATABASE_URL" -c 'SET TRANSACTION READ ONLY' \
      -f integration/consumer-governance-suspended-keys.sql > "$report_dir/suspended-keys.csv"
)
```

## 消費端 Key 閒置與到期提醒（GA13）

設定 `GATEWAY_TEST_DATABASE_URL` 指向隔離 PostgreSQL。Gateway 的 GA13 案例以注入時鐘核對不同環境、再次使用、30／7／1 天、多實例去重、交易回滾與遷移 059 重跑。跨元件案例重播唯讀指令、兩個 Gateway 排程與本機收端，使用凍結事件信封與訂閱範例。

```sh
go test -race -count=1 ./internal/gateway -run '^TestPostgresKeyLifecycleGA13'
go test -race -count=1 ./integration -run '^TestGA13KeyLifecycleSweep$'
```

瀏覽器使用同一個隔離 PostgreSQL 與實際管理台，驗證鍵盤選擇與清除閒置、即將到期篩選，並在 390px 核對焦點、觸控目標與頁面寬度。

```sh
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
GATEWAY_TEST_KEY_LIFECYCLE_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
  go test -race -count=1 ./integration -run '^TestGA13KeyLifecycleBrowser$'
```

若使用已安裝的相容 Chromium，可設定 `GATEWAY_TEST_BROWSER_EXECUTABLE`。 [唯讀報表與訂閱範例](../examples/event-receiver/README.md#試跑閒置處理與到期提醒)

## 消費端 Key 外洩通報（GA9）

設定 `GATEWAY_TEST_DATABASE_URL` 指向隔離測試資料庫。Gateway 測試驗證權限、撤銷與執行中工作的取消流程，並掃描儲存資料及日誌。整合案例讓兩個 Gateway 實例共用資料庫，由本機收端驗證 `key.leaked` 簽章及 v1 信封。

```sh
go test -race -count=1 ./internal/gateway/... ./contracts/...
go test -count=1 -v ./integration -run '^TestGA9KeyLeakDelivery$'
python3 examples/key-scanner/verify.py --fixture contracts/fixtures/consumer-governance/key-format.json
```

管理台驗收沿用同一份合成 Project 設定，由 Playwright 以鍵盤開啟通報頁、完成命中與不符案例，並在 390px 檢查焦點、觸控目標與頁面寬度。建置管理台並準備 Playwright Chromium 後，從儲存庫根目錄執行下列指令。

```sh
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
GATEWAY_TEST_LEAK_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
  go test -count=1 -v ./integration -run '^TestGA9KeyLeakBrowser$'
```

若使用已安裝的相容 Chromium，可設定 `GATEWAY_TEST_BROWSER_EXECUTABLE`。格式規則與合成向量的使用方式見 [掃描器範例](../examples/key-scanner/README.md)。

## 消費端治理事件（GA10）

```sh
./integration/consumer-events.sh
```

此案例在隔離 Compose 中讓兩個 Gateway 實例共用 PostgreSQL，撤銷合成 Project 的 Key，再由 [Go 驗章範例](../examples/event-receiver/README.md)接收。以第二個 Gateway 重送，核對事件 ID 沿用且收端只保留一筆已處理紀錄。兩個 Gateway 與收端都由驗收程序啟動，連線限同一網路命名空間的 loopback 與 PostgreSQL socket。

事件類型篩選在事件寫入時決定匹配的訂閱。調整類型會作用於新的事件，停用訂閱會暫停投遞，縮小到單一 Project 後只顯示與投遞該 Project 的紀錄。

退避、輪替邊界、交易回滾和持鎖期間第二實例取件，由 `./internal/gateway` 的 `TestPostgresEventOutlet` 與 `TestPostgresEventDeliveryBackoff` 以可注入時鐘驗證。需先設定 `GATEWAY_TEST_DATABASE_URL` 指向專用測試資料庫。

重跑管理台鍵盤與 390px 驗收時，先建置管理台並準備 Playwright Chromium。利用下列指令開啟真實 Gateway 與本機收端，沿用同一份合成 Project fixture。

```sh
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
GATEWAY_TEST_EVENT_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
  go test -count=1 -v ./integration -run '^TestGA10EventOutletBrowser$'
```

已安裝相容 Chromium 時可設定 `GATEWAY_TEST_BROWSER_EXECUTABLE`；否則使用 Playwright 安裝的瀏覽器。可用 `GATEWAY_TEST_EVENT_SCREENSHOTS` 指定既有的本機目錄，保存投遞紀錄的 390px 和 1440px 畫面。

### 消費端 Key 譜系

`./integration/run.sh PT` 同次重播三產品租戶基線與 `TestPTConsumerKeyLineage`。譜系案例驗證同 Project、同使用者、不同譜系的 Key 讀取回 404，相同冪等鍵分別建立任務，輪替後重送仍取得原任務。

GA1、GA2、D7 與遷移 045 重跑使用設定了 `GATEWAY_TEST_DATABASE_URL` 的專用 PostgreSQL。測試透過正式過渡旗標路由核對權限與期限，並用注入的時鐘驗證到期。

```sh
go test -race -count=1 ./internal/gateway/... ./contracts/...
```

### 消費端 Key 輪替（GA3）

設定 `GATEWAY_TEST_DATABASE_URL` 指向專用 PostgreSQL 後，上述指令也會執行 GA3、輪替輸入驗證與遷移 047 重跑。GA3 用兩個 Gateway 共用同一 schema，注入時鐘核對重疊期內新舊 Key 均可送件、到期舊 Key 回 `401`、執行中任務進入 `cancelling`／`policy_revoked`，以及單次撤銷、稽核與事件。輸入驗證使用消費端治理 HTTP fixture 核對預設、上限、`400 invalid_request`、`409 invalid_state` 與跨 Project 拒絕。

瀏覽器以內嵌範例的重疊期設定操作正式管理台，在 390px 用鍵盤完成取消與輪替，並比對清單中的預定撤銷時間。 [內嵌範例請求](../examples/embedded/key-rotation.json)

```sh
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
GATEWAY_TEST_ROTATION_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
  go test -count=1 -v ./integration -run '^TestGA3KeyRotationBrowser$'
```

準備 Playwright Chromium，或用 `GATEWAY_TEST_BROWSER_EXECUTABLE` 指定已安裝的相容 Chromium。

## 消費端成本歸屬（GA14）

在 `GATEWAY_TEST_DATABASE_URL` 指定的專用 PostgreSQL 上建立獨立 schema。此案例用兩支不同譜系的 Key 及內嵌宿主身分送件、領取與完成任務，再依譜系查詢及對帳。查詢用法見[成本範例](../examples/consumer-costs/README.md)。

```sh
go test -race -count=1 ./integration -run '^TestGA14CostLineage$'
```

主案例會回收 schema。若未提供瀏覽器與建置目錄設定，會略過瀏覽器子案例。以下指令在同一 Gateway 驗證管理台的鍵盤分組、篩選與 390px 版面。先安裝 UI 依賴與 Playwright Chromium。

```sh
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
GATEWAY_TEST_COST_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
  go test -race -count=1 -v ./integration -run '^TestGA14CostLineage$'
```

可用 `GATEWAY_TEST_BROWSER_EXECUTABLE` 指向已安裝的相容 Chromium。遷移 049 重跑、四種成本來源、分頁彙總與跨 Project／Workspace 的 404 由 `TestPostgresCostLineageMigration049` 使用凍結的 `http.json` 驗證。

### 舊 Key 補期限與取消（GA4、GA5）

設定 `GATEWAY_TEST_DATABASE_URL` 指向專用 PostgreSQL。GA4 驗證[部署前唯讀清單](../docs/requirements/consumer-governance/implementation.md#部署順序)、048 的預設及自訂期限、每支 Key 的稽核，以及以不同天數重跑仍保留原期限與稽核。

GA5 讓合成 Key 在 Worker 領件後到期，驗證新請求回 401 而原租約仍可提交結果。撤銷案例驗證 Worker 收到 `policy_revoked`、遲到結果回 409，確認回收後任務為 `cancelled`。管理台案例以鍵盤在 390px 寬度讀取 UTC 到期時間並確認撤銷。

```sh
go test -race -count=1 -v ./cmd/consumer-key-expiry-report ./integration \
  -run '^(TestPostgresLegacyKeyExpiryGA4|TestGA5ConsumerKeyLifecycle)$'

npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
GATEWAY_TEST_EXPIRY_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
  go test -count=1 -v ./integration -run '^TestGA5ConsumerKeyAdminBrowser$'
```

瀏覽器案例沿用上方 GA10 的 Playwright Chromium 設定。

### Key 中繼資料與治理設定（GA6）

設定 `GATEWAY_TEST_DATABASE_URL` 指向專用 PostgreSQL。Gateway 案例使用消費端治理 HTTP fixture，核對 v1 警示、強制日期、補登作用域與稽核、輪替繼承、非正式環境期限、治理設定授權及遷移 051 重跑。管理台案例用鍵盤在 390px 完成必填核發、未指定篩選與補登、治理設定儲存。 [核發與補登範例](../examples/embedded/README.md#輪替-project-key)

```sh
go test -race -count=1 ./internal/gateway/... ./contracts/...

npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
GATEWAY_TEST_KEY_METADATA_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
  go test -count=1 -v ./integration -run '^TestGA6ConsumerKeyAdminBrowser$'
```

PT 譜系案例沿用舊版核發請求，並在輪替前補齊中繼資料。

### Key 暫停與恢復（GA7）

設定 `GATEWAY_TEST_DATABASE_URL` 指向隔離的 PostgreSQL。Gateway 案例驗證暫停原因、恢復原因、稽核、跨 Workspace 拒絕、053 遷移重跑，以及持有租約的 Worker 在暫停後仍可提交結果。跨元件案例啟動共享資料庫的兩個 Gateway 與本機收端，確認暫停、恢復事件與重複暫停的處理。

```sh
go test -race -count=1 ./internal/gateway -run 'TestPostgres(KeySuspension|PW03WorkbenchRBAC)'
go test ./examples/embedded -run TestHostSuspendedSubmission
```

先建置管理台並安裝 Chromium。設定 `GATEWAY_TEST_KEY_SUSPEND_ADMIN_DIR` 與 `GATEWAY_TEST_BROWSER_PYTHON` 後，整合測試會加跑 1280px 與 390px 的鍵盤操作，檢查原因必填、取消、焦點返回、暫停原因與恢復狀態。

```sh
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
npm --prefix ui run e2e:install
GATEWAY_TEST_KEY_SUSPEND_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
  go test -count=1 ./integration -run '^TestGA7ConsumerKeySuspension'
```

### Project 狀態（GA7）

設定 `GATEWAY_TEST_DATABASE_URL` 指向專用 PostgreSQL。Project 案例用兩個 Gateway 核對平台管理者權限、暫停期間的任務與租約、封存後的 Key 撤銷、任務取消及狀態不可回復。遷移案例驗證既有 Project 的 `active` 預設值與 054 重跑。瀏覽器以[內嵌範例的請求](../examples/embedded/project-status.json)操作正式管理台，在 390px 用鍵盤完成暫停、恢復、取消封存與二次確認封存。

```sh
go test -race -count=1 ./internal/gateway -run '^(TestPostgresGA7ProjectStatus|TestPostgresProjectStatusMigration054)$'

npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
GATEWAY_TEST_PROJECT_STATUS_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
  go test -count=1 -v ./integration -run '^TestGA7ProjectStatusBrowser$'
```

瀏覽器案例沿用 GA10 的 Playwright Chromium 設定。

### 正式環境 Key 申請與審核（GA8）

設定 `GATEWAY_TEST_DATABASE_URL` 指向專用 PostgreSQL。Gateway 案例涵蓋分級核發、雙人審核、Workspace 作用域、並行領取、兩段期限與遷移 055 重跑。整合案例將[申請範例](../examples/embedded/prod-key-request.json)送到兩個共用資料庫的 Gateway，用本機接收端驗證待審與審核結果事件的簽章和 v1 信封。

GA8 也重播 Project 管理憑證送件後由原有效憑證領取的流程，驗證同 Project 的另一支管理憑證回 404、暫停中的原憑證回 401，以及原憑證重複領取回 409。

```sh
go test -race -count=1 ./internal/gateway -run '^TestPostgresKeyRequest'
go test -race -count=1 -v ./integration -run '^TestGA8KeyRequestDelivery$'
```

先依 GA6 建置管理台並備妥 Playwright Chromium。瀏覽器案例使用兩個管理身分，在 390px 以鍵盤完成申請、查詢待審、核准與一次性領取，並驗證返回佇列的焦點、重開與重新整理後的顯示。

```sh
GATEWAY_TEST_KEY_REQUEST_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
  go test -count=1 -v ./integration -run '^TestGA8KeyRequestBrowser$'
```

## 離職交接（GA11）

設定 `GATEWAY_TEST_DATABASE_URL` 指向隔離的 PostgreSQL。Gateway 案例核對會話、個人及群組指派撤銷、跨 Project／Workspace 404、重送筆數、接手稽核與遷移 057 重跑。以注入時鐘推進暫停及撤銷設定，核對暫停後接手前恢復回 409、接手後可恢復，以及逾期撤銷的任務取消。跨元件案例使用兩個 Gateway 與本機事件收端，核對待交接事件和原結果重送。 [離職與接手範例](../examples/embedded/key-handover.json)

```sh
go test -race -count=1 ./internal/gateway -run '^TestPostgresGA11'
go test -count=1 ./integration -run '^TestGA11ConsumerKeyHandoverEvent$'
```

建置管理台並安裝 Chromium 後，可執行 1280px 與 390px 的鍵盤案例。檢查待交接篩選、開啟與取消確認、焦點回復、接手結果和窄版溢出。

```sh
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
npm --prefix ui run e2e:install
GATEWAY_TEST_KEY_HANDOVER_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
  go test -count=1 -v ./integration -run '^TestGA11ConsumerKeyHandoverBrowser$'
```

## Key 定期複核（GA12）

設定 `GATEWAY_TEST_DATABASE_URL` 指向隔離的 PostgreSQL。Gateway 案例用注入時鐘核對環境週期、通知邊界、寬限期、輪替中的譜系撤銷、跨範圍 404、稽核匯出與 058 遷移重跑。跨元件案例讓兩個 Gateway 共用資料庫，核對本機收端收到 `review.due` 和 `review.overdue`，另一個 Gateway 也能讀到同一筆複核。 [凍結事件 fixture](../contracts/fixtures/consumer-governance/events.json)

```sh
go test -race -count=1 ./internal/gateway -run '^(TestPostgresGA12KeyReview|TestPostgresKeyReviewMigration058)'
go test -race -count=1 ./integration -run '^TestGA12PeriodicKeyReview$'
```

設定管理台目錄與 Playwright 後，同一案例會檢查 1280px 清單，並在 390px 用鍵盤操作到期、逾期、已完成三種清單，驗證備註必填、Esc 取消、焦點返回及[保留與撤銷範例](../examples/embedded/key-review.json)。可用 `GATEWAY_TEST_KEY_REVIEW_SCREENSHOTS` 指定已有的本機目錄保存畫面。

```sh
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
npm --prefix ui run e2e:install
GATEWAY_TEST_KEY_REVIEW_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
  go test -race -count=1 -v ./integration -run '^TestGA12PeriodicKeyReview$'
```

## 消費端成本警示（GA15）

設定 `GATEWAY_TEST_DATABASE_URL` 指向專用 PostgreSQL。案例在獨立 schema 啟動兩個 Gateway 與本機 webhook 收端。先用原 Key 入帳至門檻，再輪替並送件，用兩個實例同時提交結算。核對跨過門檻後任務仍成功，收端驗章後收到單次的 Key 警示、Project 預算警示與硬上限事件。 [門檻請求範例](../examples/consumer-costs/key-cost-alert.json) · [事件 fixture](../contracts/fixtures/consumer-governance/events.json)

```sh
go test -race -count=1 ./integration -run '^TestGA15CostAlerts$'
```

管理台以實際 Gateway 驗證 1440px 與 390px 的鍵盤操作、欄位驗證、儲存、移除及返回焦點。沿用 GA14 的管理台建置與 Chromium 環境設定，再執行同一案例。

遷移 052 重跑、交易回滾、UTC 週期換日、幣別隔離、移除再建立與 Shadow 模式由 PostgreSQL 案例驗證。

```sh
go test -race -count=1 ./internal/gateway -run '^(TestPostgresKeyCostAlertMigration052|TestPostgresBudgetAlertModeChange)$'
```

## 消費端 Key 流量與指標（GA16、GA17）

設定 `GATEWAY_TEST_DATABASE_URL` 指向隔離 PostgreSQL。雙實例案例以總上限每秒 1 次，同時向各 Gateway 發出 24 筆請求。確認各實例按比例補充額度、超限回 429 `rate_limited` 並帶 `Retry-After`，並用指標 fixture 核對標籤及數量。Gateway 套件另驗證遷移 056 重跑、同譜系派工搶佔、並行額滿原因及其他譜系繼續領件。 [宿主重送範例](../examples/consumer-rate-limit/README.md) · [指標 fixture](../contracts/fixtures/consumer-governance/metrics.prom)

```sh
go test -race -count=1 ./internal/gateway/... ./contracts/...
go test -race -count=1 -v ./integration -run '^TestGA16KeyRateLimitsTwoInstances$'
go test -count=1 ./examples/consumer-rate-limit
```

以正式管理台搭配同一測試資料庫完成平台上限、Key 兩個上限、超界欄位驗證、焦點返回及 390px 版面驗收。瀏覽器沿用上方的 Playwright Chromium 設定。

```sh
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
GATEWAY_TEST_RATE_LIMIT_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
  go test -race -count=1 -v ./integration -run '^TestGA16KeyRateLimitsBrowser$'
```

## Rudy 正式三旅程

在儲存庫根目錄準備 Go 1.23 以上及其 race detector 所需的 C 工具鏈、Node.js 22.12 以上、Python 3.10 以上和專用 PostgreSQL。將 `GATEWAY_TEST_DATABASE_URL` 設為該資料庫的連線字串，帳號須可建立及刪除自己的測試 schema。測試會啟動真實 Gateway、建立合成資料與本機上游，並用正式管理台建置產物重播各旅程。 [工作台操作指南](../docs/guides/rudy-assistant.md)

```sh
npm --prefix ui ci
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
npm --prefix ui run e2e:install
```

重跑入口使用 `ui/admin/dist`，預設使用 `ui/.venv/bin/python` 與 `ui/.venv/browsers` 內的瀏覽器。沿用既有安裝時，可將 `GATEWAY_TEST_BROWSER_PYTHON` 設為已安裝 Playwright 的 Python 絕對路徑，以 `PLAYWRIGHT_BROWSERS_PATH` 指向該安裝的瀏覽器目錄或以 `GATEWAY_TEST_BROWSER_EXECUTABLE` 指定相容的 Chromium。若需要截圖，先建立暫存目錄，再按案例設定 `RUDY_BROWSER_SCREENSHOTS`、`GATEWAY_RUDY_CHAT_SCREENSHOTS` 或 `GATEWAY_RUDY_SANDBOX_SCREENSHOTS`。

```sh
./integration/rudy.sh all
./integration/rudy.sh RUDY-01
./integration/rudy.sh RUDY-02
./integration/rudy.sh RUDY-03
```

擇一執行 `all` 或指定旅程。驗收記錄保留候選提交、指令、各旅程的 `PASS`、`FAIL`、`SKIP` 與必要畫面。入口缺少資料庫設定、正式前台或 Playwright 時以 `2` 結束。直接用 `go test` 時，前置環境未配置可能造成測試略過。可獨立執行以下契約檢查。

```sh
go test -count=1 ./contracts -run '^(TestOpenAPIV1MatchesRoutes|TestAgentResourceOpenAPIReferences)$'
```

### RUDY-01 模型排錯

`TestPostgresRudyModelDiagnosis` 與 `TestPostgresRudyBrowser` 分別核對 Gateway 公開 HTTP 和正式工作台。上游已就緒但 Workspace 缺少 grant 時，具授權管理權的身分可前往設定，唯讀者的寫入遭拒。授權、撤權、停用與跨 Workspace／Project 查詢均以當下權限判定。瀏覽器核對 OIDC 登入、全站與頁內入口、原工作及引用、切換範圍、撤權後清除頁面、1440／1280／390px 及鍵盤操作。 [模型排錯契約](../contracts/rudy-model-diagnosis-v1.md) · [操作範例](../examples/rudy-model-diagnosis/README.md)

### Rudy 首次接入

RUDY-02 的 `TestPostgresRudyGatewayFirstConnection`、`TestPostgresRudyGatewayQuotaAndReplay`、`TestPostgresRudyGatewayBrowser` 從零客服模型重播草稿、憑證、探索、指定模型 A 逾時、重開原工作及具名確認啟用。核對回應模型識別、用量、硬上限、重送、連線版本及稽核，瀏覽器以 390px 檢查流程及密鑰未回顯。`TestPostgresRudyChat` 與 `TestPostgresRudyChatBrowser` 另以已配置的客服備援重播故障解說，核對原 A 工作仍為失敗，並檢查備援前重新驗權。 [接入契約](../contracts/rudy-gateway-v1.md) · [操作範例](../examples/rudy-gateway/README.md)

入口也重播 Gateway、Harness 與 Skill 的草稿問答。 [草稿頁面引用驗收](#rudy-草稿頁面引用)

### RUDY-03 首版草稿試跑

`TestPostgresRudySandbox`、`TestPostgresRudySandboxTimeout` 與 `TestPostgresRudySandboxBrowser` 使用未發布的純文字 Skill、具名測試身分、兩個 Worker 和本機模型端點。瀏覽器從草稿預檢、確認費用、重開原網址及 390px 結果頁核對掛載摘要、指定與實際 Worker、費用及替身斷言。API 另驗指定 A 離線或忙碌時維持尚未驗證、跨範圍拒絕、重送、硬上限、逾時回收及晚到回報。替身案例的外部結果維持 `not_verified`。 [Sandbox 契約](../contracts/rudy-sandbox-v1.md) · [案例與部署範例](../examples/rudy-sandbox/README.md) · [工單與發布證據](#rudy-工單與發布證據交會)

`TestPostgresRudySandboxRouting` 及瀏覽器的自動選路步驟驗證混合指定與自動目標、預檢鎖定的 Worker／模型、派送與用量、資格改變及缺少候選時的阻擋。 [選路契約](../contracts/rudy-sandbox-v1.md#指定與自動選路) · [自動選路本文](../examples/rudy-sandbox/auto-case.json)

正式 IdP 與撤權傳播、部署環境的 Worker 外連隔離、實際供應商和測試站的用量、寫入及清理行為，須在各站點驗證。

## Rudy 補充驗收

直接以 Go 重跑 Rudy API 與瀏覽器案例時，沿用三旅程的資料庫、前台及 Playwright，從儲存庫根目錄匯出下列設定。已有 Playwright 的環境可代入自己的 Python 及瀏覽器位置。若使用自備的 Chromium，模型排錯腳本讀取 `RUDY_CHROMIUM_EXECUTABLE`，其餘 Rudy 案例讀取 `GATEWAY_TEST_BROWSER_EXECUTABLE`。

```sh
export GATEWAY_TEST_RUDY_ADMIN_DIR="$PWD/ui/admin/dist"
export GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python"
export RUDY_BROWSER_PYTHON="$GATEWAY_TEST_BROWSER_PYTHON"
export GATEWAY_RUDY_SANDBOX_PLAYWRIGHT="$GATEWAY_TEST_BROWSER_PYTHON"
export GATEWAY_RUDY_HISTORY_PLAYWRIGHT="$GATEWAY_TEST_BROWSER_PYTHON"
export PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers"
```

### Rudy 線上客服與備援

HTTP 案例檢查原受測模型逾時、客服備援的實際回覆、備援前撤回 Workspace grant、跨範圍與擁有權拒絕、重送、配額硬上限、憑證輪替及私人本文清除後的正式稽核。瀏覽器另核對登入、固定引導、客服順序、客服用量、重新整理及切換 Workspace。 [客服契約](../contracts/rudy-chat-v1.md) · [操作範例](../examples/rudy-chat/README.md)

```sh
go test -race -count=1 -v ./internal/gateway -run '^TestPostgresRudyChat(Browser)?$'
```

### Rudy 草稿頁面引用

API 測試核對全平台 Gateway、公司 Harness 與 Project Skill 草稿的識別、原版號、跨範圍拒絕及撤權後的讀取。舊版草稿送出前會被阻擋，已完成的回覆保留當時版號。上游收到草稿的種類、識別與版號，憑證、端點及正文留在 Gateway。瀏覽器從草稿頁就地開啟 Rudy，核對送出的引用與顯示內容。 [草稿引用契約](../contracts/rudy-chat-v1.md#草稿頁面引用) · [操作範例](../examples/rudy-chat/README.md#從草稿就地提問)

```sh
go test -race -count=1 -v ./internal/gateway -run '^TestPostgresRudyChatDraft(Contexts|Browser)$'
```

### Rudy 受管上游推論

客服實測與問答及 Sandbox 的 Project 模型別名可使用已授權的 Provider，包括 inbound OpenAI 相容、inbound MCP Manager 及 outbound MCP Manager Provider session。Sandbox 也可使用已定價的 Project 直接 HTTP 模型。Worker pool 提供任務派工，Sandbox Worker 依隔離核准與節點資格領件。 [Provider 契約](../contracts/workbench-providers-v1.md#mcp-manager-協定) · [Sandbox 模型上游](../contracts/rudy-sandbox-v1.md#模型上游)

以下 API 測試以本機 MCP Manager 和 Provider session fixture 各重播一次。核對客服實測與問答的憑證及 grant、實際模型、重送與客服配額。Sandbox 核對 Project 模型別名和費率、指定 Worker、逐輪收據，以及 outbound 已接受後逾時的預留與清理。 [客服操作](../examples/rudy-chat/README.md) · [Sandbox 操作](../examples/rudy-sandbox/README.md)

```sh
go test -race -count=1 -v ./internal/gateway -run '^TestPostgresRudy(Chat|Sandbox)ManagerTransport$'
```

### RUDY-04 依證據套用草稿

Fixture 使用具名管理身分、合成案例、已定價的本機模型及指定 Worker，並在測試 schema 套用 migration `043.sql`。 [契約](../contracts/rudy-apply-v1.md) · [可重播案例](../examples/rudy-apply/required-cases.json)

```sh
go test -race -count=1 -v ./internal/gateway -run '^TestPostgresRudyApply(Workspace|ModelVersions|ResourceEvidence|Browser)$'
```

API 核對空 Workspace、跨人員讀取拒絕、重送與套用時配額重驗。模型案例核對改名沿用、舊連線結果無法啟用，以及只重跑指定模型。資源案例核對目前發布與候選版、逐案重驗、替身無法證明外部結果、憑證輪替使舊證據失效、具名覆核與發布紀錄。

瀏覽器使用兩個管理身分確認預檢、比較、重驗與覆核，在 390px 檢查試跑比較頁。以 `GATEWAY_RUDY_APPLY_SCREENSHOTS` 指定既有目錄可保存畫面。

### Rudy 外部測試站與工單

驗收使用同一 Sandbox 路徑、真實 Worker runtime、合成模型及本機 HTTPS 工單站。Fixture 自動套用 `042.sql`。 [工單契約](../contracts/rudy-sandbox-v1.md#測試站轉接服務) · [站點配置與送件範例](../examples/rudy-sandbox/README.md#在核准測試站建立工單)

```sh
go test -race -count=1 -v ./internal/gateway -run '^Test(PostgresRudySandbox(TestSite(ToolPolicy)?|TicketBrowser)|RudySandboxTestSite(Configuration|RedirectAndReceipt))$'
```

驗收確認目的地揭露、具名確認、未配置站點與越界請求拒絕、舊 Worker 能力限制，以及省略工具或傳入額外參數時的零外部寫入。站點可在已建單後延遲回應及查詢可見性。核對並行或遺失回應時只建立一張工單，原工作逾時回收後仍可補齊工單編號。瀏覽器使用原網址重開、查詢原工單並明示清理，檢查 390px 下的狀態與工單編號。清理失敗和成功各留稽核，成功重送沿用原狀態。部署環境仍須驗證對指定測試站的限縮外連、專用憑證權限及站點冪等與清理行為。

### Rudy 工單與發布證據交會

使用本次驗收專用的 PostgreSQL。案例同時套用 migration `042.sql` 與 `043.sql`，透過真實 Worker 和本機 HTTPS 工單站重播。核對同一必要方案內的替身與真實工單、原寫入確認、同鍵重送、待確認阻擋、原工作對帳，以及單一工單案例因標題異動須重驗。發布版本保留站點工單編號與具名覆核，原試跑保留清理結果。

```sh
go test -race -count=1 -v ./internal/gateway -run '^TestPostgresRudy(Apply(TicketEvidence|ResourceEvidence|Browser)|Sandbox(TestSite(ToolPolicy)?|TicketBrowser))$'
```

### RUDY-06 私人歷程與交接

測試套用 `044.sql`。公開 API 核對 Workspace 與擁有者隔離、客服回應寫入所選會話、問答加密及冪等、證據更新時重新預覽、接手者權限與撤權。刪除會話時同步清除問答與客服重播密文，晚到結果仍會結算收據及具名稽核。Sandbox 案例另核對指定 Worker 逾時與晚到回收。 [歷程契約](../contracts/rudy-history-v1.md) · [操作範例](../examples/rudy-history/README.md)

```sh
go test -race -count=1 -v ./internal/gateway -run '^TestPostgresRudy(History(Handoff|GatewayAudit|Sandbox)|ChatHistory(Integration|Browser))$'
```

瀏覽器透過 OIDC fixture 登入，送出第一則問題、重新載入並續問，再預覽及開啟交接、驗證手機版與鍵盤刪除。以 `GATEWAY_RUDY_HISTORY_SCREENSHOTS` 指定既有目錄可保存畫面。

## PW10 升級回歸準備

從儲存庫根目錄執行。`offline` 為預設模式。`gateway` 重跑既有 v1 Gateway 基線。`upgrade` 在隔離 PostgreSQL 重播舊版升級、回填及回切，需要 Docker 和可取得舊提交的 Git 歷史。 [PW10 分工與依賴](../docs/requirements/project-workbench/tasks.md) · [新舊能力對接矩陣](../docs/requirements/project-workbench/integration.md)

```sh
./integration/pw10.sh offline
./integration/pw10.sh gateway
./integration/pw10.sh upgrade
```

### 離線預期

需 Python 3.9 以上、Go 1.23 以上及已快取的 Go 模組。此模式以記憶體和本機資料驗證，Go 停用模組下載。首次需備妥相依套件時，可先在有網路的環境執行 `go mod download`。

| 凍結 fixture | 重播的預期 |
| --- | --- |
| 範圍與宿主 `a0e2115` | 回填兩次結果一致。同名 Workspace 隔離，多 Workspace Key 依原範圍拆分，未認領資料留在 v1。保留在途租約、原任務快照、分幣別收據及稽核。 [範圍重播](../contracts/fixtures/project-workbench/scope/README.md) |
| API 與調度 `0fa3139` | 核對 20 筆 v1 HTTP 樣本及 4 組新版情境，涵蓋送件重送、跨 Project 拒絕、直呼／Group、撤權、逾時預留與版本衝突保留草稿。 [API 重播](../contracts/fixtures/project-workbench/api/README.md) |
| 身分與 RBAC `43c5344` | 核對 32 筆 v1 路由、狀態和 gate，重播新版六角色的 28 個案例及 3 個撤權重試，包含範圍與獨立稽核匯出權限。 [RBAC 重播](../contracts/fixtures/project-workbench/rbac/README.md) |

同次執行既有 OpenAPI／管理路由、PT 配置、A2A 參數、內嵌 Notes MCP 及 Worker MCP 模擬遺失回應測試。這些結果是離線契約與單元測試證據。

### 實際 Gateway 的既有回歸

需 Docker Engine／Compose，並在執行環境設定 `GATEWAY_TEST_DATABASE_URL` 指向專用 PostgreSQL 測試資料庫。Compose 自建並清除自己的資料庫，Go 測試則在指定資料庫建立及清除各自的 schema。

1. 既有 `run.sh all` 啟動 Compose Gateway、PostgreSQL、節點與 Worker MCP，重播 A2、A4、PT。PT 使用 Bloodhound、Charlotte、LADDI 的合成宿主，驗同名範圍、回應遺失、重啟、租約回收、費率及單租戶回復。
2. Go 測試透過 HTTP 呼叫由測試啟動的 Gateway，重跑 A2A、Go 內嵌權限、不同 Project 的同名 Workspace 隔離、舊 Key／節點／會話升級，以及 OIDC、稽核 checkpoint、帳本預留及冪等結算。測試使用專用 PostgreSQL、本機模擬 IdP 與 provider。

### 退出條件

- **準備完成**須有三線 fixture 與離線回歸的通過紀錄。兩個模式各自回報結果，測試失敗回非零。`gateway` 缺少測試資料庫設定時以退出碼 `2` 結束。略過或未執行的案例列為待驗。
- **最終放行**須等 PW02–09 整合，以同一候選版本重跑兩個模式，並依計畫完成 PostgreSQL、前台與站點驗收。實際 PostgreSQL 回填兩次，逐範圍比對 Key、工作、在途租約、版本、帳期、幣別與稽核。以舊、新入口雙讀同一工作和收據，核對跨租戶拒絕、同鍵重送、撤權、Group 備援及結果未知時的預留。驗收企業目錄、MCP Manager 與實際上游，並在正式管理台驗六角色、深連結、Workspace 切換、會話失效及 390px／鍵盤操作。 [驗收計畫](../docs/requirements/project-workbench/plan.md#驗收環境與交付證據) · [前台重跑](../ui/README.md#真-api-瀏覽器-smoke)
- **試行與回切**逐 Project 指定單一寫入方，保留在途租約與收據。依對接矩陣逐宿主重播，包含 Whippet、Recruitment 與三產品的站點驗收。回切後用舊入口重讀試行期間的 task、結果、收據及稽核，恢復送件並驗證同鍵重送與 Key 撤銷。記錄基線／候選版本、環境、時間、範圍對照、Key ID、task／attempt／收據識別、費用差異及結果。遇到越權、無法對映的生產 Key、遺失工作或快照、重複扣款或未解差額時，停止該範圍切換。 [逐宿主交接](../docs/handoff/project-workbench-consumers.md) · [正式進度](../docs/tracking/implementation.md#pw10-升級回歸準備)

## 驗收內容

Gateway、PostgreSQL 與 runner 各自使用 `network_mode: none`。Gateway 透過 `gateway.OpenWithAdmin` 套用資料庫遷移，以 Unix socket 連接 PostgreSQL，並在另一個 Unix socket 提供 API。PT 的兩個具名管理者由隔離 fixture 的身分提供器識別，以便驗證發布與回復。Runner 內的本機代理掛載 `/corgi`，並可在 Gateway 已提交交易後切斷回應或暫停節點連線。A2、A4 以部署用的執行檔啟動 Worker 與 MCP 轉接器。A4 的費率斷言透過 PostgreSQL socket 讀取測試資料庫的入帳紀錄。驗收環境使用一秒心跳、五秒租約。

| 案例 | 驗收證據 |
| --- | --- |
| A2 離線 Gateway | Runner 能連到假 provider，Gateway 從自己的網路命名空間探測同一位址時失敗。實際節點以 `node_direct` 完成任務，provider 收到一次請求，以實收位元組的 SHA-256 查得同 attempt 的已結算收據，任務擁有者可透過 `result_ref` 讀取領域結果。 |
| A2 就緒隔離與中斷 | 用同一節點身分重啟並移除任務 Project 的本機模型，另一個 Project 保有同名就緒模型。實際 claim 回 `204`，任務維持 `queued`／`model_not_ready`。恢復本機模型後，讓 provider 在收到請求後中斷連線，核對 `unknown` 或 `failed` 收據、無 Gateway 模型呼叫與無新結果。 |
| A2 設定覆寫與節點替換 | HTTP 拒絕舊送件格式、額外執行欄位及未分配的 Agent。兩個 A2A 路徑都拒絕執行覆寫，並將合法請求解析成同一個 Agent 任務。更換節點後，重送原請求仍取回原任務，同一 Agent 的新任務由替換節點完成。 |
| A4 完成、越權與重送 | 以 MCP stdio 報到、領件、呼叫授權的領域工具，再提交結果。領域服務透過 Gateway 消費 grant，另驗未授權工具、其他 attempt 及自訂 Workspace 不會觸發回呼。依序丟棄已提交的 claim、結果回呼與 finish 回應，確認只有一個 attempt、一次領域結果寫入，任務擁有者仍可讀取結果。領件後改價，完成及重送後仍只按原費率入帳一次。 |
| A4 無件、失敗、取消與過期 | 只有受管模型或其他 Workspace 的任務時取得 `empty`。失敗及取消任務產生零筆費用。取消後晚到的成功提交回 `stale_lease`，確認停止後可回收席位。對結果未知的領域工具模擬 Gateway 斷線，原租約過期後成功提交遭拒，MCP 斷線及轉接器重啟後仍保留席位。 |
| PT 三個產品租戶 | 驗證同名 Workspace 的 Project 隔離、範圍憑證、共讀矩陣、單租戶 Skill 升版和回復、宿主送件重播、取消／撤權及結果閘門。 [PT 驗收內容與待站點簽認](../docs/guides/product-tenant-acceptance.md#重播與證據) |

## 實機結果

測試環境 的隔離部署、本機兩個角色的結果、三個 Agent 客戶端的接線與待驗項目記於[整合驗收紀錄](../docs/tracking/implementation.md)。

企業版單／雙實例容量量測使用獨立的 [E0／E4 基線腳本與操作指南](../docs/guides/enterprise-capacity-baseline.md)。
