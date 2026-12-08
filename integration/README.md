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

## Rudy 首次接入

在專用 PostgreSQL 設定 `GATEWAY_TEST_DATABASE_URL` 後從儲存庫根目錄執行。測試對真實 Gateway 呼叫公開 API，以上游 fixture 回報的模型 ID 與用量核對 RUDY-02、證據失效及配額。

```sh
go test -race -count=1 ./internal/gateway -run 'TestPostgresRudyGateway(FirstConnection|QuotaAndReplay)$'
go test ./contracts
```

先在 `ui` 執行 `npm ci`、`npm run build` 與 `npm run e2e:install`，再回到根目錄跑登入後瀏覽器驗收。也可使用已有 Playwright 的 Python 與相容的 Chromium。

```sh
GATEWAY_TEST_RUDY_ADMIN_DIR="$PWD/ui/admin/dist" \
GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
go test -count=1 ./internal/gateway -run '^TestPostgresRudyGatewayBrowser$'
```

瀏覽器測試以 390px 窄螢幕完成 OIDC 登入、空草稿、憑證設定、探索、逾時後重新載入原工作、確認重試與具名啟用。API 測試另覆蓋越權、以其他模型回應、硬上限、配額不足、並行重送、端點及憑證變更和稽核。各案例使用測試 schema、合成憑證與本機上游。正式 IdP、實際 Gateway 供應商及供應商帳單由部署環境驗收。
## Rudy 線上客服與備援

設定 `GATEWAY_TEST_DATABASE_URL` 指向隔離 PostgreSQL。HTTP 驗收會建立獨立 schema、測試 IdP 與 OpenAI 相容替身，檢查原受測模型逾時、客服備援的實際回覆、備援前撤回 Workspace grant、跨範圍與擁有權拒絕、重送、配額硬上限、憑證輪替及私人本文清除後的正式稽核。[客服契約](../contracts/rudy-chat-v1.md) · [操作範例](../examples/rudy-chat/README.md)

```sh
go test -count=1 ./contracts -run '^TestOpenAPIV1MatchesRoutes$'
go test -race -count=1 -v ./internal/gateway -run '^TestPostgresRudyChat$'
```

瀏覽器驗收先在 `ui` 執行 `npm ci`、`npm run build:ui` 與 `npm run build -w @agent-gateway/admin`。設定已安裝 Playwright 的 Python，並以 `GATEWAY_TEST_BROWSER_EXECUTABLE` 指向可用的 Chromium。可選擇將 `GATEWAY_RUDY_CHAT_SCREENSHOTS` 設為已建立的暫存目錄。

```sh
GATEWAY_TEST_RUDY_ADMIN_DIR="$PWD/ui/admin/dist" \
  GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
  go test -count=1 -v ./internal/gateway -run '^TestPostgresRudyChatBrowser$'
```

瀏覽器核對登入、固定導引、客服順序、原實測失敗、客服用量、重新整理及 Workspace 切換。對應環境變數未配置時，PostgreSQL 或瀏覽器案例會標記略過。

## RUDY-03 首版草稿試跑

設定 `GATEWAY_TEST_DATABASE_URL` 指向獨立 PostgreSQL 後，執行下列測試。Fixture 建立首版純文字草稿、具名帳號、兩個測試 Worker 與本機合成模型端點。測試以實際 Gateway HTTP 和 Worker runtime 核對 A 離線及忙碌時的阻擋、跨範圍拒絕、Project 共用硬上限、領件與模型回應遺失後重送、逐項斷言、逾時回收及晚到回報。 [Rudy Sandbox 契約](../contracts/rudy-sandbox-v1.md) · [案例與部署範例](../examples/rudy-sandbox/README.md)

```sh
go test -race -count=1 -v ./internal/gateway -run '^TestPostgresRudySandbox(Timeout)?$'
```

瀏覽器驗收使用正式工作台與同一套 fixture。先完成 `npm ci --prefix ui` 與 `npm run build --prefix ui`，再設定 `GATEWAY_RUDY_SANDBOX_PLAYWRIGHT` 為已安裝 Playwright 的 Python。可用 `GATEWAY_TEST_BROWSER_EXECUTABLE` 指定 Chromium。需要留存畫面時，將 `GATEWAY_RUDY_SANDBOX_SCREENSHOTS` 設為已建立的暫存目錄。

```sh
go test -race -count=1 -v ./internal/gateway -run '^TestPostgresRudySandboxBrowser$'
```

瀏覽器核對未發布草稿進入試跑、預檢與確認、原網址重新整理、實際執行者、費用與替身證據，以及 390px 的結果頁。部署環境的 Worker 網路隔離、實際供應商用量與真實測試站證據由站點驗證。

## RUDY-04 依證據套用草稿

設定 `GATEWAY_TEST_DATABASE_URL` 指向獨立 PostgreSQL。從儲存庫根目錄執行下列票內測試。Fixture 使用具名管理身分、合成案例、已定價的本機模型及指定 Worker，並在測試 schema 套用 migration 043。 [契約](../contracts/rudy-apply-v1.md) · [可重播案例](../examples/rudy-apply/required-cases.json)

```sh
go test -race -count=1 ./internal/gateway -run '^TestPostgresRudyApply(Workspace|ModelVersions|ResourceEvidence)$'
go test ./contracts -run '^(TestOpenAPIV1MatchesRoutes|TestAgentResourceOpenAPIReferences)$'
```

API 核對空 Workspace、跨人員讀取拒絕、重送與套用時配額重驗。模型案例核對改名沿用、舊連線結果無法啟用，以及只重跑指定模型。資源案例核對目前發布與候選版、逐案重驗、替身無法證明外部結果、憑證輪替使舊證據失效、具名覆核與發布紀錄。

瀏覽器使用 `npm run build --prefix ui` 產生的正式工作台。設定 `GATEWAY_RUDY_SANDBOX_PLAYWRIGHT` 指向有 Playwright 的 Python，必要時以 `GATEWAY_TEST_BROWSER_EXECUTABLE` 指向相容的 Chromium。以 `GATEWAY_RUDY_APPLY_SCREENSHOTS` 指定既有目錄可保存畫面。

```sh
go test -race -count=1 ./internal/gateway -run '^TestPostgresRudyApplyBrowser$'
```

瀏覽器使用兩個管理身分確認預檢、比較、重驗與覆核，在 390px 檢查試跑比較頁。正式 IdP、實際供應商及站點隔離由部署環境驗證。

## Rudy 外部測試站與工單

沿用上節 PostgreSQL、工作台建置及 Playwright 設定。驗收使用同一 Sandbox 路徑、真實 Worker runtime、合成模型及本機 HTTPS 工單站。Fixture 自動套用 `042.sql`。 [工單契約](../contracts/rudy-sandbox-v1.md#測試站轉接服務) · [站點配置與送件範例](../examples/rudy-sandbox/README.md#在核准測試站建立工單)

```sh
go test -count=1 ./contracts -run '^TestOpenAPIV1MatchesRoutes$'
go test -race -count=1 -v ./internal/gateway -run '^Test(PostgresRudySandbox(TestSite(ToolPolicy)?|TicketBrowser)|RudySandboxTestSite(Configuration|RedirectAndReceipt))$'
```

驗收確認目的地揭露、具名確認、未配置站點與越界請求拒絕、舊 Worker 能力限制，以及省略工具或傳入額外參數時的零外部寫入。站點可在已建單後延遲回應及查詢可見性。核對並行或遺失回應時只建立一張工單，原工作逾時回收後仍可補齊工單編號。瀏覽器使用原網址重開、查詢原工單並明示清理，檢查 390px 下的狀態與工單編號。清理失敗和成功各留稽核，成功重送沿用原狀態。部署環境仍須驗證對指定測試站的限縮外連、專用憑證權限及站點冪等與清理行為。

## Rudy 工單與發布證據交會

使用本次驗收專用的 PostgreSQL。案例同時套用 migration `042.sql` 與 `043.sql`，透過真實 Worker 和本機 HTTPS 工單站重播。核對同一必要方案內的替身與真實工單、原寫入確認、同鍵重送、待確認阻擋、原工作對帳，以及單一工單案例因標題異動須重驗。發布版本保留站點工單編號與具名覆核，原試跑保留清理結果。

```sh
go test -race -count=1 ./internal/gateway -run '^TestPostgresRudy(Apply(TicketEvidence|ResourceEvidence|Browser)|Sandbox(TestSite(ToolPolicy)?|TicketBrowser))$'
go test ./contracts -run '^(TestOpenAPIV1MatchesRoutes|TestAgentResourceOpenAPIReferences)$'
```

瀏覽器沿用前兩節的建置及 Playwright 設定。實際站點仍須驗證隔離、冪等與清理能力。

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

## RUDY-01 模型排錯

使用專用 PostgreSQL 測試資料庫，以 `GATEWAY_TEST_DATABASE_URL` 指定連線。測試建立及清除自己的 schema，並啟動只供驗收的本機 OIDC、Gateway 與 Provider 清冊服務。Gateway 測試透過公開 HTTP 驗證已就緒 Provider 缺少 Workspace grant、授權後可用、撤權與停用，並核對歷史 Attempt、舊任務、唯讀寫入拒絕、錯配 Project 及跨 Workspace 拒絕。

```sh
go test ./contracts ./internal/gateway -run 'TestOpenAPIV1MatchesRoutes|TestPostgresRudyModelDiagnosis' -count=1 -v
```

瀏覽器重播需先建置正式前台及安裝 Playwright。測試使用真實 Gateway API、瀏覽器登入、全站與頁內入口、工作識別與引用、Workspace 切換、撤權後清除畫面，以及 1440／1280／390px 與鍵盤開關。可用 `RUDY_CHROMIUM_EXECUTABLE` 指向已安裝的 Chromium，並以 `RUDY_BROWSER_SCREENSHOTS` 指定截圖目錄。

```sh
(cd ui && npm ci && npm run build && npm run e2e:install)
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" RUDY_BROWSER_PYTHON="$PWD/ui/.venv/bin/python" \
  go test ./internal/gateway -run '^TestPostgresRudyBrowser$' -count=1 -v
```

缺少資料庫或指定的瀏覽器 Python 時，對應測試會標為略過。企業環境可依相同步驟改用已指派 Workspace 的真實帳號，核對 IdP 群組與撤權傳播。[模型排錯契約](../contracts/rudy-model-diagnosis-v1.md)

## RUDY-06 私人歷程與交接

設定 `GATEWAY_TEST_DATABASE_URL` 指向隔離 PostgreSQL。測試套用 `044.sql`，透過正式 API 驗證 Workspace 與擁有者隔離、問答密文及冪等、證據更新時重新預覽、接手者的權限與撤權、刪除後仍可查到具名確認及正式稽核。Sandbox 案例用指定 Worker 領件後逾時，核對未確認的清理與晚到的回收回報。 [歷程契約](../contracts/rudy-history-v1.md) · [操作範例](../examples/rudy-history/README.md)

```sh
go test ./contracts -run '^TestOpenAPIV1MatchesRoutes$' -count=1
go test -race ./internal/gateway -run '^TestPostgresRudyHistory(Handoff|GatewayAudit|Sandbox)$' -count=1 -v
```

客服與歷程跨票驗收會向 OpenAI 相容 fixture 送出問題，核對真正回應寫入選定的會話。刪除時同步清除歷程與客服重播密文，晚到的結果仍會完成收據與具名稽核。瀏覽器透過 OIDC fixture 登入，送出第一則問題、重新載入並續問原對話，再預覽摘要、用兩種讀權開啟交接、驗證手機版及鍵盤刪除。 [客服問答接線](../contracts/rudy-history-v1.md#客服問答接線)

瀏覽器驗收在建置正式管理台後執行。設定 `GATEWAY_RUDY_HISTORY_PLAYWRIGHT` 指向已安裝 Playwright 的 Python，可用 `GATEWAY_TEST_BROWSER_EXECUTABLE` 指定 Chromium，並用 `GATEWAY_RUDY_HISTORY_SCREENSHOTS` 指定暫存截圖目錄。

```sh
npm ci --prefix ui
npm run build:ui --prefix ui
npm run build --prefix ui -w @agent-gateway/admin
go test -race ./internal/gateway -run '^TestPostgresRudyChatHistory(Integration|Browser)$' -count=1 -v
```

企業 IdP 撤權傳播及正式客服模型回應由部署環境驗證。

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
