# Corgi 前端

前端工作區使用 Node.js 22.12 以上版本。管理台、獨立樣板及 Whippet 使用同一版 `@agent-gateway/ui`。

## 維運操作入口

- 按 Ctrl + K 搜尋目前有權使用的頁面。從總覽待辦前往服務、失敗任務、預算、審核與 Key 明細。
- 在「專案與工作區」建立專案，選擇範本後可回「啟用設定」續作。從頂列開啟 [Rudy](../docs/guides/rudy-assistant.md)，先核對目前範圍再確認變更。
- 具備專案 `agent.write` 的具名人員可在專案分頁開啟「流程設計器」。清冊和試跑需開放 EvaluationScopes 及對應權限。隔離試跑模擬單線節點順序，正式執行需另一人覆核、發布及[宿主啟動](../examples/linear-workflow/README.md)。既有兩步試點從「執行紀錄」追查。

## 安裝與啟動

在 `corgi/ui` 執行。

```sh
npm ci
npm run build
npm run dev:starter
```

樣板預設位於 `http://127.0.0.1:5175`，使用本機示範資料。選取清單中的任務即可看排隊、執行與失敗，或從「新增任務」送出一筆示範工作。正式靜態產物位於 `starter/dist/`，可獨立部署。

啟動 [Gateway 核心](../contracts/http-v1.md)後，在另一個終端機執行管理台。

```sh
GATEWAY_API_PROXY_TARGET=http://127.0.0.1:8080 npm run dev:admin
```

管理台預設位於 `http://127.0.0.1:5174`。已設定 LDAP 時，輸入企業帳號與密碼登入。平台管理者也可展開「使用管理權杖或緊急登入」，以部署時設定的權杖登入，後續管理請求使用 HttpOnly session cookie。消費端 Workspace API Key 由宿主後端持有，核發或輪替時在管理台顯示一次。

正式環境可將 `admin/dist/` 掛入現有靜態站台，同源代理將管理台部署目錄下的 `./v1/` 轉送至 Gateway 的 `/v1/`。使用 HTTPS 代理時，將 `GATEWAY_ADMIN_ORIGIN` 設為瀏覽器中的公開 origin（`scheme://host[:port]`），讓 Gateway 驗證 origin 並發出 Secure cookie。

### 管理流程

1. 新增 Project 並綁定 Workspace。
2. 在「政策與配額」設定平台上限及啟用政策。消費端 Key 至少需要一個已綁定且列入平台上限的 Workspace。
3. 選擇 Workspace → API Key，設定一個以上的專案授權。專案入口只預先篩選清單。非正式環境直接核發，正式環境由另一位管理者審核後，申請人從申請佇列領取一次。輪替沿用譜系和全部授權。
4. 專案 ID 由服務產生。編輯 Slug 後舊值立即失效。專案與發布目標各自保留開關，恢復專案時請核對有效狀態。遇到版本衝突先比對最新設定。
5. 在「Agent 任務」依 Project、狀態或關鍵字篩選，每頁 50 筆。從清單或「稽核紀錄」開啟任務時，管理台依任務 ID 獨立載入明細。切換 Project 篩選會關閉明細。

平台管理者可到「Harness 與 Skill → 平台 Harness → 適用 Project → 進階設定」編輯強制政策的平台驗收案例，經具名雙人覆核發布。Project 管理者可在資源的「隔離試跑」查看平台案例結果，並使用 Project 試跑方案預檢、確認費用及重驗。

「綁定 Workspace」與「新增模型」會送出 `If-None-Match: *`。收到 412 `already_exists` 時，表單會提示更換識別碼。

任務清單與明細的輪詢間隔為 3 秒，執行節點與資源池為 5 秒。瀏覽器分頁隱藏時，管理台暫停輪詢並取消進行中的輪詢請求，分頁恢復顯示時立即更新。

### AT-34 管理台合成驗證

從 ui 目錄執行，使用 B0 樣本攔截 HTTP，不會寫入實際 Gateway。涵蓋 Chromium 與 WebKit 桌面及窄螢幕。

```sh
npm run build
npm run e2e:install
PLAYWRIGHT_BROWSERS_PATH="$PWD/.venv/browsers" .venv/bin/python -m playwright install webkit
PLAYWRIGHT_BROWSERS_PATH="$PWD/.venv/browsers" .venv/bin/python -B scripts/availability.py
```

### AT-34 真實 Gateway 驗證

從儲存庫根目錄執行。先以 `npm ci --prefix ui` 安裝依賴，依上節準備 Playwright 與兩個瀏覽器，再載入隔離測試環境的 `GATEWAY_TEST_DATABASE_URL`。測試沿用 Gateway 的 Flyway 範本，每組案例各自複製測試庫，需有建立資料庫權限。使用其他虛擬環境時，將 `GATEWAY_TEST_BROWSER_PYTHON` 設為該環境 Python 的絕對路徑，並依實際安裝位置設定 `PLAYWRIGHT_BROWSERS_PATH`。

```sh
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" sh ui/scripts/availability_live.sh
```

入口建置設計系統和管理台，執行 `TestPostgresAvailabilityBrowser`。僅 LDAP 目錄採測試身分，瀏覽器透過同源 Gateway 建立工作階段，所有 API 都送到實際 handler。四個子測試都必須顯示 PASS。日誌只記錄版本、視窗寬度、欄位高度及案例結果，失敗時以 Python 行號定位，避免輸出憑證。

本次驗證使用 PA34 遮罩清單修正 `5629017`。已整合該修正時直接使用上方入口。若只在本分支重現，改用以下命令，以 Go overlay 載入該提交的兩個後端檔案，設定只套用於此次執行。

```sh
mkdir -p ui/.venv/pa34
for file in key_management.go scopes.go; do
  git show "5629017:internal/gateway/$file" > "ui/.venv/pa34/$file" || exit 1
done
python3 - <<'PY_OVERLAY'
import json
from pathlib import Path
directory = Path('ui/.venv/pa34').resolve()
files = {str(Path('internal/gateway', name).resolve()): str(directory / name)
         for name in ('key_management.go', 'scopes.go')}
(directory / 'overlay.json').write_text(json.dumps({'Replace': files}))
PY_OVERLAY
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" GOFLAGS="-overlay=$PWD/ui/.venv/pa34/overlay.json" sh ui/scripts/availability_live.sh
```

| 引擎 | 視窗寬度 | 核發表單四欄 | 篩選列四欄 | 結果 |
| --- | --- | --- | --- | --- |
| Chromium 159.0.8154.6 | 1440、390 px | 各 44 px | 各 44 px | 兩組通過 |
| WebKit 27.2 | 1440、390 px | 各 44 px | 各 44 px | 兩組通過 |

- 以鍵盤操作原生環境選單及摘要。依 Slug、ID、名稱逐次選取三個專案，核發後比對展開清單與摘要，搜尋 Key、移除授權、重載並篩選。
- 分別停用及恢復 Group、Agent、Project，驗證關聯影響、阻擋原因、重載結果與其他專案的同名別名。輪替及目標開關各觸發一次 409，檢查焦點復位與禁止自動重送。
- 驗證正式環境申請、第二人核准、一次領取及明文清除。拒絕自審、代領與重複領取。驗證商務角色及跨範圍混合角色的遮罩，區分無權寫入 403 和範圍外 404。

## 在宿主使用 UI 套件

套件提供 `ConsoleShell`、`AppFrame`、`PageHeader`、`Button`、`Field`、`DataTable`、`StatusBadge`、`EmptyState`、`Loading` 及 `Notice`。直接使用獨立元件時，請在宿主共用容器加上 `ag-ui` 類別。覆寫同一容器上的 `--rail`、`--rail-ink`、`--blue`、`--ground` 等變數即可套用宿主品牌。

```tsx
import { ConsoleShell, TaskMonitor } from '@agent-gateway/ui';
import '@agent-gateway/ui/styles.css';

<ConsoleShell brand={brandLink} navigation={hostLinks} identity={sessionUser.displayName}>
  <TaskMonitor client={hostTaskClient} taskId={routeTaskId} />
</ConsoleShell>
```

宿主提供品牌、導覽連結及目前登入身分。讓 `hostTaskClient.getTask(id, signal)` 呼叫宿主自己的已授權後端，並回傳 `{ id, status, reason?, attempt?, updatedAt? }`。已有輪詢或即時資料的宿主可直接渲染 `TaskProgress`。範例見 [樣板入口](starter/src/main.tsx)。

### 建置版本化套件

從 `corgi/ui` 建立套件檔，再從使用端執行 `npm install` 並提交 lockfile。版本更新時同步調整 `packages/design-system/package.json`、兩個使用端的版本號及此工作區的 lockfile。

```sh
# 在獨立 Gateway 的 ui/ 目錄執行，消費端路徑依本機 checkout 設定
whippet_web="$(cd ../../whippet/apps/web && pwd)"
npm pack --workspace @agent-gateway/ui --pack-destination "$whippet_web/vendor"
cd "$whippet_web"
npm install --save-exact ./vendor/agent-gateway-ui-0.1.0.tgz
npm run build
```

Whippet 的 Web 映像會從自己的 Docker build context 安裝該套件檔。套件的 React 執行環境由宿主提供。

## 真 API 瀏覽器 smoke

從 Corgi 專案根目錄執行。準備 Node.js 22.12 以上、Go 1.26 以上、`openssl`、`curl` 與空白的 PostgreSQL 測試資料庫。確認 `python3` 指向支援 `venv` 與 `pip` 的 Python 3.10 以上版本。

安裝指令會將固定版本的 Playwright 和配套 Chromium 裝到 `ui/.venv/`。支援的 Linux 環境若需一起安裝 Chromium 系統套件，可在安裝指令後加上 `-- --with-deps`。 [Playwright 瀏覽器安裝說明](https://playwright.dev/python/docs/browsers#install-system-dependencies)

```sh
npm --prefix ui ci
npm --prefix ui run e2e:install
npm --prefix ui run build
```

以下用 Docker 建立獨立的測試資料庫。也可使用既有 PostgreSQL 的空白測試資料庫，並換成其連線字串。等到 `pg_isready` 回報接受連線後再啟動 Gateway。

```sh
docker run --rm --detach --name corgi-e2e-db \
  -e POSTGRES_USER=corgi -e POSTGRES_PASSWORD=corgi \
  -p 127.0.0.1:55432:5432 postgres:16
docker exec corgi-e2e-db pg_isready -h 127.0.0.1 -U corgi -d corgi
```

以 Corgi Gateway 同源提供管理台建置產物與 API。

```sh
GATEWAY_DATABASE_URL='postgres://corgi:corgi@127.0.0.1:55432/corgi?sslmode=disable' \
GATEWAY_BOOTSTRAP_TOKEN=local-corgi-e2e-admin \
GATEWAY_ENCRYPTION_KEY="$(openssl rand -base64 32)" \
GATEWAY_ADMIN_DIR=ui/admin/dist \
GATEWAY_ADDR=127.0.0.1:4174 \
GATEWAY_ADMIN_ORIGIN=http://127.0.0.1:4174 \
go run ./cmd/gateway
```

從另一個終端機在專案根目錄執行。瀏覽器與 Go 資料庫測試均可使用上述測試資料庫，Go 測試會建立並清理自己的 schema。

```sh
curl --fail http://127.0.0.1:4174/healthz
GATEWAY_BOOTSTRAP_TOKEN=local-corgi-e2e-admin npm --prefix ui run test:e2e
GATEWAY_TEST_DATABASE_URL='postgres://corgi:corgi@127.0.0.1:55432/corgi?sslmode=disable' \
  go test -race ./...
```

瀏覽器測試通過時會印出 `Gateway UI smoke passed` 與 Project ID。測試會保留唯一命名的 Project、節點與失敗任務供稽核。檢查完成後停止 Gateway，再執行 `docker stop corgi-e2e-db` 清除範例資料庫。

可在 `npm --prefix ui run test:e2e --` 後加上 `--url`、`--token-file`、`--browser-channel chrome` 或 `--screenshots`，分別指定 Corgi 管理台網址、本機測試權杖檔、已安裝的 Chrome 或截圖目錄。相對路徑以 `ui/` 為基準。

公司 Agent 管理流程可獨立執行，使用相同的 Gateway 與瀏覽器參數。測試涵蓋平台目錄、Workspace 分配與 Project 自訂權限。

```sh
GATEWAY_BOOTSTRAP_TOKEN=local-corgi-e2e-admin npm --prefix ui run test:e2e:company-agents
```

### 測試相依盤點

- 瀏覽器 smoke 操作 Corgi 管理台，並透過 Corgi HTTP API 建立測試資料、模擬送件與節點報到。模型設定使用合成憑證與 `.invalid` 端點，流程只驗證設定與任務管理。 [Smoke runner](scripts/smoke.py)
- Go 單元、契約及資料庫測試使用本模組 `github.com/whippet/corgi` 的程式碼與自建 fixture。資料庫測試由 `GATEWAY_TEST_DATABASE_URL` 指定 PostgreSQL，模型與 MCP 的外部呼叫由測試內的 HTTP server 模擬。
- E2E 啟動入口為 `cmd/gateway` 與管理台建置產物。Whippet checkout、服務、帳號及 fixture 均無需準備。

## 企業管理台與 EA8

未指定頁面及範圍時，具全平台統計讀取權限的帳號登入後先看到公司概況。從左側「Projects」可進入專案清單。

企業登入依 Gateway session 取得具名身分與目前授權。頁首的 Project／Workspace 選項由 Gateway 限域提供。企業頁面以 hash 保存公開識別碼、選取範圍及查詢條件，例如 `/corgi/#tasks?project_id=notes-project&workspace_id=qa&status=failed`。LDAP 登入成功後，前台會保留原 hash 並檢查頁面權限。既有權杖登入及舊 hash 仍可使用。

平台目錄與 Project 分配各有發布治理開關。Gateway 啟用對應範圍的治理後，具名管理身分可依授權操作草稿、預檢、審查、發布與回復。關閉治理的範圍可沿用原管理流程。

### 開發預覽

在專案根目錄建置 UI 套件後，啟用合成 E0 資料。預覽用頁首的「合成身分」切換平台管理者、Project 管理者、值班及稽核。草稿異動存於該頁預覽的記憶體中，重新載入會回到原始 fixture。

```sh
npm --prefix ui run build:ui
VITE_ENTERPRISE_FIXTURES=1 npm --prefix ui run dev -w @agent-gateway/admin -- --base /corgi/
```

在另一個終端機以已安裝 Playwright 的 Python 執行。驗證 Rudy 右側欄時，請在專案根目錄執行以下指令。測試使用 Chromium、WebKit 與合成身分，涵蓋跨頁、建立 Workspace 和範圍隔離。預覽使用固定回覆，不會呼叫外部模型。

```sh
ui/.venv/bin/python ui/scripts/rudy_sidebar.py http://127.0.0.1:5174/corgi/
```


```sh
python ui/scripts/enterprise_fixture.py --browser-channel chrome
```

### LDAP 登入表單驗收

建置管理台並安裝 Playwright 後，在專案根目錄執行以下命令。Chromium 使用模擬的 Gateway 回應，驗證錯誤密碼、深連結、撤權、重新登入及登出。

```sh
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" ui/.venv/bin/python -B ui/scripts/workbench_pw09.py --login-only
```

### 真實 Gateway 驗收

在已整合 E1、E2、E3 的工作樹建置 Gateway 與管理台。準備支援 `req -addext` 的 OpenSSL 和已套用 Flyway 遷移的隔離測試資料庫或 schema，並以 `GATEWAY_DATABASE_URL` 指定該資料庫或 schema。驗收程式在 loopback 啟動合成 LDAPS 目錄與實際 Gateway，以 `/corgi/` 提供管理台。節點就緒、模型收據及執行失敗由合成節點透過 Gateway API 回報。

```sh
go build -o /tmp/corgi-ea8-gateway ./cmd/gateway
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
GATEWAY_DATABASE_URL='postgres://corgi:corgi@127.0.0.1:55432/corgi?sslmode=disable&search_path=corgi_ea8' \
  python ui/scripts/enterprise_ea8.py --gateway-bin /tmp/corgi-ea8-gateway --browser-channel chrome --auditor
```

通過時輸出 `EA8 live Gateway passed (/corgi/).` 與各角色操作耗時。預覽與 EA8 為獨立驗收，EA8 使用實際登入、授權、發布、任務及稽核回應。預設驗平台、Project 與值班，`--auditor` 另外檢查稽核角色。

### 客服 Project Skill 首次掛載驗收

先依本頁安裝 Playwright、建置前台，並將 `GATEWAY_DATABASE_URL` 指向已透過 Flyway 遷移的專用測試資料庫。在儲存庫根目錄執行：

```sh
fixture_bin=$(mktemp -d)
go build -o "$fixture_bin/gateway" ./cmd/gateway
go build -o "$fixture_bin/worker" ./cmd/rudy-sandbox-worker
npm --prefix ui run test:e2e:customer-assistant-mount -- \
  --gateway-bin "$fixture_bin/gateway" --worker-bin "$fixture_bin/worker"
```

使用本機 Chrome 可加上 `--browser-channel chrome`。腳本會以合成 LDAP 平台管理者與覆核者建立客服範例資料，透過本機 Provider 和隔離 Worker 完成發布 Skill 所需的 Project 案例。接著以合成 Project 管理者在瀏覽器掛載該版本，驗證 409 的平台政策與六題清單，點進試跑證據，預檢並執行六題，確認全部通過後重新儲存，再從 Gateway 回讀固定版本。每次執行會在測試資料庫建立獨立的 Workspace、Project 與資源。
