# Gateway 跨元件驗收

驗收從空的 PostgreSQL 開始，由 Flyway 建立範本。各 Go 案例複製乾淨資料庫，透過 Gateway API 建立 Workspace、Project、Provider、Agent、發布清冊和 Key，結束後回收自己的測試資料庫。GA12 與 GA13 會調整測試 Key 的譜系建立時間，讓週期複核及閒置通知能當場驗證。

## 子專案 SP51 單案生命週期

依下方整合環境設定隔離資料庫，準備三語工具鏈。從儲存庫根目錄執行

```sh
CORGI_TEST_LIVE_SDK=1 env -u GOROOT go test -count=1 -v ./integration -run '^TestSubprojectLiveLifecycle$'
```

[測試](sp5_sdk_test.go)依序啟動 [Go、Java 與 Node.js 範例](../examples/subproject/README.md)。每語建立全新子案，管理員在範例程序外分別提出與接受移轉。確認雙方各有申請與接受稽核，沿用原參照與母案 Key，兩筆 writer 任務各派工及執行一次。未啟用的 reviewer、移轉後待配給的 writer 與封存後的呼叫不得發出送件請求。Node.js 於修訂變更時在原參照重新握手，測試分別記錄移轉前及總握手次數。另直接送舊快照驗證 409 及零副作用。

逐案核對領件預留、結案釋放、兩期收據與結案重播。來源 1,000、目標 500，合計 1,500 個最小貨幣單位。封存後同一把 Key 讀兩筆歷史均回 200，明拒後均回 404。此處使用測試節點與可控供應商。依[驗收矩陣](../docs/requirements/subproject/acceptance.md)以本機隔離結果放行 AC17。正式環境將另行全新部署。

## 子專案 SP2（AC06–09）

先依下方說明設定隔離的 `GATEWAY_TEST_DATABASE_URL` 與當批 Flyway V18 範本，準備 Go、JDK 21、Maven、Node.js 與 npm。在儲存庫根目錄執行以下指令。

```sh
env -u GOROOT go test -count=1 -v ./integration -run '^TestSubprojectAC0[678]'
CORGI_TEST_LIVE_SDK=1 env -u GOROOT go test -count=1 -v ./integration -run '^TestSubprojectLiveSDK$/^SP2$'
```

第一行驗證 Gateway 的需求繼承、配給隔離、可用性與撤權。第二行逐一執行 [Go、Java、Node.js 範例](../examples/subproject/README.md)。每種語言使用獨立測試庫，測試程式自行提供 `CORGI_ENDPOINT`、`CORGI_API_KEY`、`CORGI_PARENT`、`CORGI_EXTERNAL_ID` 及 `CORGI_SP2_LIVE=1`。請確認 `SP2/go`、`SP2/java`、`SP2/node` 均通過。缺少測試庫或未開啟 `CORGI_TEST_LIVE_SDK` 時會略過。

1. 同一 Client 用一把母案 Key 建立兩案。範例印出 `SP2_CREATED` 與兩個正式 ID。測試確認兩案待配置、沒有心跳與執行紀錄，再逐案配給並啟用 writer，送出 `ENABLED`。
2. 兩案均為部分可用。範例確認 reviewer 回 `agent_not_configured`，各送一次 writer，以 `SP2_SENT` 回報兩個任務 ID。測試比對來源 Key、子案、配給版本及供應商，逐案驗證一筆任務、一次派工、領件時預留一筆、完成後預留歸零且只有一張收據。母案各項計數維持零。
3. 測試透過代理確認兩案各有新的背景心跳成功後送出 `CLOSE`。收到 `SP2_CLOSED` 後程序繼續存活 12 秒，涵蓋預設 10 秒週期與抖動。兩案都不得再發出心跳，最後送出 `EXIT`。這項 AC09 案例驗證雙案釋放，100 案選開 3 案與遲到回應另由 SDK 測試涵蓋。

## 子專案 SP1（AC02–05）

先依下方步驟建立 Flyway V18 空庫範本並設定測試連線。準備 Go、Java、Maven、Node.js 及 UI 的 Playwright Chromium。在儲存庫根目錄執行下列命令。

```sh
export CORGI_TEST_LIVE_SDK=1
export GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python"
export PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers"
env -u GOROOT go test -count=1 -v ./internal/testdb ./internal/gateway ./integration -run 'Subproject|SpAdmin|SP12'
ui/.venv/bin/python -B ui/scripts/subprojects.py
```

AC02 驗關係與唯一性。AC03、05 驗管理開權、跨範圍拒絕、零執行副作用、[三語範例](../examples/subproject/README.md)同案及實際後臺。AC04 以雙實例驗重送、重啟、速率及末位競爭。最後一行另驗模擬權限與衝突。請確認 LiveSDK 與 Browser 都有命中，未裝環境的略過不能列入通過。

## 子專案 SP0（AC01）

[目標向量](testdata/subproject/cases.json)涵蓋各批目標操作。[現行握手](testdata/subproject/handshake.json)由兩份 OpenAPI、Go、Java、Node.js 與 Gateway 共用。從根目錄執行以下指令，第二項需設定上述測試庫。

```sh
env -u GOROOT go test -count=1 -v ./contracts -run SubprojectAC01
env -u GOROOT go test -count=1 -v ./integration -run '^Test(AC01ProjectBoundary|SubprojectAC01Storage)$'
```

第一項比對 HTTP 文件、schema 與合成向量。第二項經 Gateway 驗證一般建立拒絕注入、同 Slug 跨域隔離，並另以 SQL 驗證現行外鍵。SP0 的移轉歷程僅在查詢內模擬，SP4 另以實際 API 切換。三語入口與結果見[放行紀錄](../docs/requirements/subproject/verification.md)。

## 消費端註冊與生命週期

在空白測試資料庫設定 GATEWAY_TEST_DATABASE_URL 後使用下列入口。測試會從 Flyway 範本複製隔離資料庫，使用具名管理工作階段完成審核。

- `CORGI_TEST_LIVE_SDK=1 go test -count=1 ./integration -run '^TestRegistration'` 驗證增量握手、重送、部分核准與三語載入匯出檔。
- `bash integration/sdk_availability/run.sh` 以 Go、Java、Node.js 三套 SDK 驗真實 Gateway。涵蓋不重啟啟用第四項、兩版同時執行、等待容量、網路中斷與恢復。需要三語建置工具和 keytool。只驗匯出檔送件、跨 Client 拒絕和 Context 隔離時可用 `bash integration/sdk_availability/run.sh export`。
- `go test -count=1 ./integration -run ^TestRegistrationCLI$` 以 CI Key 與正式 Key 驗證權限、冪等、結束碼和遮蔽。
- 建置 ui/admin 後，設定 GATEWAY_TEST_BROWSER_PYTHON 為已安裝 Playwright 與 Chromium 的 Python，執行 `go test -count=1 ./integration -run ^TestRegistrationBrowser$`。涵蓋桌面、窄螢幕、鍵盤、審核、匯出與撤銷。
- `CORGI_PA41=1 go test -count=1 ./integration/agent-gateway/interop -run '^TestPA41$'` 用可控制的 HTTP 回應驗證三語條件式查詢和授權失效。

## 多專案驗收

建立 Project 時可選填 Slug，將回應的 `prj_` UUID 用於節點核准清單、授權、管理操作與 A2A 網址。需要節點的案例先在同一個測試庫建立 Project，再以正式 ID 啟動執行端 Gateway。兩個 Project 可以發布相同別名。

管理端先讀 `GET /v1/admin/workspaces/{workspace}/api-keys` 的 `items` 和 `revision`。核發時帶入最新版本與逐專案 `grants`，從回應 `{key,token}` 取得一次性明文。輪替、暫停、恢復與撤銷均以 `key.lineageId` 定位，寫入時附上版本。正式環境透過 Workspace 的 `/key-requests` 申請、覆核後，由原申請人以申請單 ID 呼叫 `/issue`。負責人交接使用譜系的 `/claim`，不發新憑證。Key 生命週期事件以 Workspace 為範圍，成本警示仍區分專案。Key 到期或撤銷會拒絕新請求，已接受的任務可完成。

`./integration/run.sh workbench` 也會執行 `TestWorkbenchAvailability`。同一把 Key 分別以 Slug 與 ID 握手，驗證未授權與跨 Workspace 拒絕。管理端切換 A 的 Agent 兩輪，檢查舊網址送件遭拒、暫停及恢復後的狀態、同專案其他 Agent 與 B 同名目標的實際領件。另驗 Group 獨立開關、成員全停、單一授權移除、整把 Key 撤銷及封存後的隔離。此入口直接使用 HTTP。另執行 [`./integration/sdk_availability/run.sh`](sdk_availability/README.md)，以三語 SDK 實測背景同步、舊快取拒絕與本機阻擋。

僅驗證測試端送出的 HTTP 格式及客服輸出 schema，可執行 `env -u GOROOT go test -count=1 -v ./integration -run '^(TestAvailabilityFixture|TestCustomerAssistantBaselineSchema)$'`，無須資料庫。

## 本機執行

在儲存庫根目錄執行。需 Go、隔離 PostgreSQL 與具備 `CREATEDB` 的測試帳號。先設定 `GATEWAY_TEST_DATABASE_URL`，Flyway CLI 或 Docker 由 `scripts/flyway.sh` 使用。內嵌 Gateway 以測試伺服器的 HTTPS URL 設定 `Config.PublicBaseURL`（獨立部署對應 `GATEWAY_PUBLIC_BASE_URL`），發布案例以 `GATEWAY_ARTIFACT_DIR` 指定獨立暫存目錄並傳入 `Config.Artifacts`。A2 與 A4 的執行檔由 `run.sh` 建置在暫存目錄。

```sh
go test -count=1 -p 1 ./integration/...
./integration/run.sh all
```

| `run.sh` 參數 | 驗收內容 |
| --- | --- |
| `workbench` | 建 Workspace 和 Project、授權 Provider、分配 Agent、雙人覆核發布、發 Key。核對發布別名、Agent Card、輸入契約、領件、完成、成本及稽核。驗證其他 Project 無法探索與送件、不同 Key 譜系無法讀取、輪替後仍可查回原任務。 |
| `A2` | 以服務 Key 讀取 `/v1/projects/{project}/agents/{alias}/.well-known/agent-card.json`，經 A2A HTTP+JSON 的 `message:send` 送件。真實 `cmd/node` 驗證 Project 就緒隔離、Provider 中斷、帳務收據和節點替換。直連 Provider 連線建立失敗時，驗證 Group 自動換 Agent，固定 Agent 任務以 `failed` 結束。 |
| `A4` | 以正式 Project ID 和專案內發布別名透過 A2A HTTP+JSON 送件。真實 `worker-mcp` 透過 stdio 驗證領件、Agent 資源、工具授權、結果提交、回應遺失、費率快照、取消、租約到期和未回收席位。 |
| `manager-pools` | 以正式 Project ID 和專案內發布別名透過 A2A HTTP+JSON 送件，驗證固定 Provider／Model 只交給兩個 Worker pool 中對應模型的名額。 |
| `governance` | Key 核發審核、到期、維運待辦的七天提醒與撤銷後移除、撤銷、暫停／恢復、外洩、交接、定期複核、閒置通知、事件投遞／重送、費用譜系、成本警示及雙實例讀取 Agent Card 的流量限制。 |
| `all` | 執行上述案例。沒有管理台和瀏覽器設定時，Go 會列出略過的瀏覽器案例。 |

只跑事件投遞可執行 `./integration/consumer-events.sh GA10`，會核對兩個共用資料庫的 Gateway 重送同一事件時，簽章、事件 ID 及收端去重結果。

## Compose

Compose 建立獨立 PostgreSQL，先等 Flyway 遷移成功，再於 runner 內啟動 Gateway。Go 案例從遷移完成的範本複製資料庫。請在可使用 Compose 專用資料庫的驗收環境執行。

```sh
docker compose -f integration/compose.yml up --wait postgres
docker compose -f integration/compose.yml run --rm --no-deps flyway
docker compose -f integration/compose.yml run --rm --build --no-deps acceptance
docker compose -f integration/compose.yml down --volumes
```

## 監控規則

```sh
promtool test rules integration/monitoring/alerts.test.yml
```

測試以兩個 Gateway 的合成指標核對佇列、派工停滯與匯出積壓的告警觸發及解除。 [告警規則](../deploy/enterprise-e4-alerts.example.yml)

## 瀏覽器

建置管理台並安裝 Playwright Chromium，設定 `GATEWAY_TEST_BROWSER_PYTHON`，以及表中選定的變數指向管理台建置目錄。使用已安裝的相容 Chromium 時，可以設定 `GATEWAY_TEST_BROWSER_EXECUTABLE`。

```sh
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
npm --prefix ui run e2e:install
GATEWAY_TEST_EVENT_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
  go test -count=1 -p 1 ./integration -run '^TestGA10EventOutletBrowser$'
```

| 案例 | 管理台目錄變數 |
| --- | --- |
| 企業 LDAP（`TestPostgresEnterpriseLDAPBrowser`） | 由測試提供目錄身分，使用 `GATEWAY_TEST_BROWSER_PYTHON` |
| EA7 工作流程（`TestPostgresEA7WorkflowBrowser`） | `GATEWAY_TEST_EA7_ADMIN_DIR` |
| GA3 輪替 | `GATEWAY_TEST_ROTATION_ADMIN_DIR` |
| GA5 到期 | `GATEWAY_TEST_EXPIRY_ADMIN_DIR` |
| GA6 Key 中繼資料 | `GATEWAY_TEST_KEY_METADATA_ADMIN_DIR` |
| GA7 Key 暫停 | `GATEWAY_TEST_KEY_SUSPEND_ADMIN_DIR` |
| GA7 Project 狀態（`TestGA7ProjectStatusBrowser`） | `GATEWAY_TEST_PROJECT_STATUS_ADMIN_DIR` |
| GA8 正式環境 Key 申請、覆核與領取（`TestGA8KeyRequestBrowser`） | `GATEWAY_TEST_KEY_REQUEST_ADMIN_DIR` |
| GA9 外洩通報 | `GATEWAY_TEST_LEAK_ADMIN_DIR` |
| GA10 Workspace 事件訂閱、投遞與重送（`TestGA10EventOutletBrowser`） | `GATEWAY_TEST_EVENT_ADMIN_DIR` |
| GA11 交接 | `GATEWAY_TEST_KEY_HANDOVER_ADMIN_DIR` |
| GA12 複核 | `GATEWAY_TEST_KEY_REVIEW_ADMIN_DIR` |
| GA13 閒置、即將到期與清除篩選（`TestGA13KeyLifecycleBrowser`） | `GATEWAY_TEST_KEY_LIFECYCLE_ADMIN_DIR` |
| GA14 Key 費用譜系（`TestGA14CostLineage/browser`）／GA15 成本警示 | `GATEWAY_TEST_COST_ADMIN_DIR` |
| GA16 流量限制 | `GATEWAY_TEST_RATE_LIMIT_ADMIN_DIR` |

用 `./integration/rudy.sh` 重跑 Rudy 的 API 與管理台驗收。常駐連線、多實例通知、網路中斷、負載與推論供應服務的入口另見[對外常駐連線驗收工具](outbound-sessions/README.md)。

## 消費端治理案例

先設定隔離資料庫和上表的瀏覽器環境，從根目錄執行 `./integration/run.sh governance`。檢查每個案例的 PASS 與 SKIP，包含瀏覽器子案例。

### 消費端 Key 閒置與到期提醒（GA13）

`TestGA13KeyLifecycleSweep` 與 `TestGA13KeyLifecycleBrowser` 驗證閒置處理、到期提醒與清除篩選。測試同時調整憑證和譜系時間。

### 消費端成本歸屬（GA14）

`TestGA14CostLineage` 依專案、譜系與幣別查核輪替前後歸屬。[成本範例](../examples/consumer-costs/README.md)

### 消費端成本警示（GA15）

`TestGA15CostAlerts` 驗證專案內的譜系警示，設定路徑包含正式專案 ID、譜系 ID 與幣別。

## Rudy 正式三旅程

`./integration/rudy.sh all` 執行 RUDY-01、02、03 與 CA-6。下列其他測試使用 `go test -count=1 -v ./internal/gateway -run '^TestPostgresRudy'` 一併驗證。瀏覽器需要管理台建置、Playwright 與[完整環境變數](../docs/requirements/project-availability/verification.md#重跑方式)。

### Rudy-01 模型排錯

`./integration/rudy.sh RUDY-01` 執行 `TestPostgresRudyModelDiagnosis` 及 `TestPostgresRudyBrowser`。

### Rudy 首次接入

`./integration/rudy.sh RUDY-02` 包含 Gateway 首次連線、配額與重送及瀏覽器測試，也涵蓋以下客服與草稿案例。

### Rudy 線上客服與備援

`TestPostgresRudyChat` 與 `TestPostgresRudyChatBrowser` 核對客服設定與對話。[客服契約](../contracts/rudy-chat-v1.md)

### Rudy 草稿頁面引用

`TestPostgresRudyChatDraftContexts` 與 `TestPostgresRudyChatDraftBrowser` 驗證使用中的草稿與對話範圍。

### Rudy-03 首版草稿試跑

`./integration/rudy.sh RUDY-03` 涵蓋 Sandbox 試跑、路由、逾時與瀏覽器操作。

### Rudy 受管上游推論

`TestPostgresRudyChatManagerTransport` 與 `TestPostgresRudySandboxManagerTransport` 覆蓋客服與試跑的 Manager 連線。

### Rudy 外部測試站與工單

`TestPostgresRudySandboxTestSite`、`TestPostgresRudySandboxTestSiteToolPolicy` 與 `TestPostgresRudySandboxTicketBrowser` 分別檢查測試站、工具政策及工單畫面。

### Rudy-04 依證據套用草稿

`TestPostgresRudyApplyWorkspace`、`TestPostgresRudyApplyModelVersions`、`TestPostgresRudyApplyResourceEvidence` 與 `TestPostgresRudyApplyBrowser` 驗證[套用契約](../contracts/rudy-apply-v1.md)。側欄建立空專案另由 `TestPostgresRudyActions` 核對正式 ID 與重送。

### Rudy 工單與發布證據交會

`TestPostgresRudyApplyTicketEvidence` 核對工單與發布證據的關聯。

### Rudy-06 私人歷程與交接

`TestPostgresRudyHistoryHandoff`、`TestPostgresRudyHistoryGatewayAudit`、`TestPostgresRudyHistorySandbox` 及 `TestPostgresRudyChatHistoryBrowser` 驗證歷程、稽核與交接。

## CA-6 平台驗收案例

兩個入口使用 Flyway 測試資料庫、Rudy Worker 與合成 Provider。

- `go test -count=1 -v ./integration -run '^TestCustomerAssistantBaseline(Schema)?$'` 驗證三個客服 Project 取得同一平台政策版號與六題 CA-3 轉接案例，且三個 Project 都拒絕寫入領域指示。保戶領域 Skill 通過首版掛載驗證後，新增「可提供投資建議」的候選草稿會被預檢與發布阻擋，修正後全數通過並可發布。 [客服 Agent 設定基準](../examples/customer-assistant/README.md)
- `./integration/rudy.sh CA-6` 驗證平台政策的雙人覆核、案例失敗的發布阻擋、通過後發布、政策改版重驗及跨 Project 拒絕讀取原試跑。此入口執行 API 與 Worker 流程。 [Rudy 合成政策範例](../examples/rudy-apply/platform-policy-cases.json)


## 消費端註冊與配給

[CR01 共用向量](testdata/consumer-registration/README.md) 可離線執行。使用上方的隔離 PostgreSQL 測試設定執行 `go test -count=1 -v ./integration -run '^TestRegistrationAccessClient$'`。此案例以 Flyway 範本啟動 Gateway，讀取 [Access Client 範例](../examples/embedded/access-client.json)，核對不同權限的兩把 Key、拒絕擴權、輪替與收窄上限。不需常駐節點。未設定 GATEWAY_TEST_DATABASE_URL 時會略過，不能列為通過。

在 sdks/node 執行 npm ci 後，從根目錄執行 `bash integration/sdk_registration/run.sh`。工具以三語 SDK 比對首次宣告的 YAML、JSON 和兩種匯出，核對握手索引與完整補送結果。只讀合成樣本，暫存輸出含正文，結束自動刪除。

執行 `go test -count=1 -v ./integration -run '^TestRegistrationConcurrentFirstContact$'` 驗證空專案並行申請、禁止偽造摘要、無探索權與跨 Client 拒絕。需隔離測試資料庫。

以隔離的 GATEWAY_TEST_DATABASE_URL、Go、Java、Maven 和已安裝依賴的 Node.js 執行 `CORGI_TEST_LIVE_SDK=1 go test -count=1 ./integration -run '^TestRegistration(LiveSDK|PartialActivation)$'`。每一語言使用獨立空庫與僅能申請的測試 Key，從 first.yaml 走完整握手與補送，必須收到九項結果。PartialActivation 另以真實具名工作階段試跑並部分啟用，由三語以無申請權的 Key 載入同一份匯出檔，比對正式配給與缺件。未設定開關時略過跨工具鏈測試。

## SP3 子案治理

從專案根目錄載入隔離 PostgreSQL 與 Flyway 範本。瀏覽器使用正式管理站建置，`GATEWAY_TEST_BROWSER_PYTHON` 須能載入已安裝兩個引擎的 Playwright。

```sh
env -u GOROOT go test -count=1 -v ./integration -run '^TestSubproject(AC1[013]|BatchConfirmation)'
CORGI_TEST_LIVE_SDK=1 env -u GOROOT go test -count=1 -v ./integration -run '^TestSubprojectLiveGovernance$'
npm run build --prefix ui
for engine in chromium webkit; do
  CORGI_SUBPROJECT_BROWSER=$engine env -u GOROOT go test -count=1 -v ./integration -run '^TestSubprojectBrowser(Governance|Bindings)?$' || exit 1
done
```

AC10 驗證獨立來源、輪替、逐 Key 上限、批查同形拒絕、撤權與配給隔離。AC11 在領件及排隊中封存，核對歷史附件和收據。AC12 在兩種寬度測試具名管理、撤權與批次操作。AC13 先預覽 20 案，再撤銷一案權限、變更另一案配給，逐列核對 18 成功與 2 拒絕、稽核及重試。三語流程見[範例](../examples/subproject/README.md)，正反例見[共用測資](testdata/subproject/sp3.json)。

## SP4 跨工作區移轉

準備空庫 Flyway V18 範本、節點、三語建置工具與已建置後臺。依序執行測試，避免同時重建 Node.js dist 目錄。GATEWAY_TEST_BROWSER_PYTHON 須指向具 Playwright 的 Python。

```sh
go test -count=1 -v ./internal/testdb
go test -count=1 -v ./internal/gateway -run 'SP4'
go test -count=1 -v ./integration -run '^TestSP4'
CORGI_TEST_LIVE_SDK=1 go test -count=1 -v ./integration -run '^TestSubprojectLiveTransfer$'
for browser in chromium webkit; do
  CORGI_SUBPROJECT_BROWSER="$browser" go test -timeout=15m -count=1 -v ./integration -run '^TestSubprojectBrowserTransfers$' || exit 1
done
```

[共用測資](testdata/subproject/sp4.json)供契約檢查。AC16 的兩個 Gateway 共用同一資料庫。第三連線鎖住子案，以 pg_blocking_pids 核對等待順序才釋放。分別驗送件先與移轉先，核對 A1、B2 任務及移回 A3 後的帳務。串流案例另驗已有預留的工作跨移轉結案。詳細結果見[驗證紀錄](../docs/requirements/subproject/verification.md)。

## 子專案 SP61 預算與彙總（AC18）

依上方步驟從空庫建立本版 Flyway V18 範本並建置後臺。準備可執行 Playwright 的 GATEWAY_TEST_BROWSER_PYTHON。從儲存庫根目錄執行

```sh
env -u GOROOT go test -count=1 -v ./internal/gateway -run '^Test(TaskBudget|SP6)'
env -u GOROOT go test -count=1 -v ./integration -run '^TestSP6AC18'
for browser in chromium webkit; do
  CORGI_SUBPROJECT_BROWSER="$browser" env -u GOROOT go test -count=1 -v ./integration -run '^TestSubprojectBrowserBudgets$' || exit 1
done
```

[並行、跨區與晚結](sp6_accounting_test.go)用 PostgreSQL 鎖等待確認兩名競爭者均已抵達，並驗證原期收據。跨月使用獨立時鐘的 Gateway，沿用 Worker 核准及供應商心跳。[層級、權限與原生及 A2A 拒絕](sp6_budget_test.go)核對拒絕前後的任務、訊息、派工與扣款。[工作台](sp6_browser_test.go)以具名測試會話設定上限，驗證唯讀範圍與實際送件。單獨執行 `ui/admin/scripts/task-budgets.py` 可再驗固定回應下的版本衝突、草稿與失權清除。

## 下游套件與實驗環境交接

先在 sdks/node 執行 npm ci，再從儲存庫根目錄執行 `bash scripts/check-consumer-sdks.sh`。需要 Go、JDK 17 以上、Maven、Node.js 20 以上及 npm。此檢查會重建 dist，請與三語整合測試依序執行。它會在暫存專案檢查 Go 模組、Java JAR、Node.js 套件安裝及兩種模組格式的 TypeScript 宣告，不需連線至 Gateway。

已準備隔離測試庫後，執行 `CORGI_TEST_LIVE_SDK=1 env -u GOROOT go test -count=1 -v ./integration -run '^TestSubprojectLive|^TestSP6AC18'`，檢查每個語言均有執行且無略過。此命令會啟動隔離實例，與[實驗環境部署檢查](../deploy/README.md)及[下游業務驗證](../docs/guides/subproject-consumer.md)分開記錄。

## 子案執行面 SP75（AC24）

先按上方步驟設定隔離 PostgreSQL 的 `GATEWAY_TEST_DATABASE_URL` 與同版 Flyway V18 範本。從根目錄執行，無須外部 Key、模型或三語工具鏈。

```sh
bin=$(mktemp -d)
env -u GOROOT go build -o "$bin/worker-mcp" ./cmd/worker-mcp &&
CORGI_INTEGRATION_WORKER_MCP="$bin/worker-mcp" env -u GOROOT go test -count=1 -v ./integration -run '^Test(SP75.*|RegistrationPartialActivation|SubprojectAC08Availability|SP6AC18(ParentOwnTask|Currency|LayersAndShadow))$' &&
env -u GOROOT go test -count=1 -v ./internal/gateway -run '^TestCR32Native$'
```

請核對八案均 PASS。未設資料庫或 Worker 路徑造成的 SKIP 不算通過。各案獨立建庫，測試 Key 不共用。操作見[範例指南](../examples/subproject/README.md#sp75-從母案註冊到子案執行)。

| 項目 | 證據 |
| --- | --- |
| S1 | [TestSP75RegistrationKey](sp75_test.go) 用完整動作的母案 Key 握手並取得註冊 ID。[TestRegistrationPartialActivation](consumer_registration_test.go) 另用同份 Manifest 實跑命名空間、試跑與部分核准。 |
| S2 | [TestSubprojectAC08Availability](subproject_execution_test.go) 逐項核准，確認可用數由 0 到 1 再到 2，另驗暫停、撤權和拒絕。 |
| S3、S6 | [TestSP75WorkerSkill](sp75_test.go) 用真實 Worker MCP、測試宿主與平台套件。子案 writer 綁 local-writer，reviewer 留待配置。宿主讀取入口與參考檔，逐檔驗證後回報 loaded，以參考檔內容結案。重送只得到原任務與輸出，沒有重複派工或收費。 |
| S4 | [SP6AC18](sp6_budget_test.go) 驗證共用池、各層限額、警示模式與幣別，檢查原生錯誤欄位、A2A 原因及零副作用。 |
| S5、S6 | 範例列出狀態對照。[TestCR32Native](../internal/gateway/invocation_native_test.go) 驗證終態重播與讀權對輸出的影響。 |

此組測試驗證 Worker 下發與宿主讀檔。模型如何使用內容、消費端查詢載入證據與回條查核另驗。
