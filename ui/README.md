# Corgi 前端

前端工作區使用 Node.js 22.12 以上版本。管理台、獨立樣板及 Whippet 使用同一版 `@agent-gateway/ui`。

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

管理台預設位於 `http://127.0.0.1:5174`。登入使用部署時設定的平台管理權杖，後續管理請求使用 HttpOnly session cookie。Project key 由宿主後端持有，核發或輪替時在管理台顯示一次。

正式環境可將 `admin/dist/` 掛入現有靜態站台，同源代理將管理台部署目錄下的 `./v1/` 轉送至 Gateway 的 `/v1/`。使用 HTTPS 代理時，將 `GATEWAY_ADMIN_ORIGIN` 設為瀏覽器中的公開 origin（`scheme://host[:port]`），讓 Gateway 驗證 origin 並發出 Secure cookie。

### 管理流程

1. 新增 Project 並綁定 Workspace。
2. 在「政策與配額」設定平台上限及啟用政策。消費端 Key 至少需要一個已綁定且列入平台上限的 Workspace。
3. 依需求設定模型、登錄執行節點，再核發消費端 Key。輪替後先部署新 Key，再撤銷舊 Key。
4. 在「Agent 任務」依 Project、狀態或關鍵字篩選，每頁 50 筆。從清單或「稽核紀錄」開啟任務時，管理台依任務 ID 獨立載入明細。切換 Project 篩選會關閉明細。

「綁定 Workspace」與「新增模型」會送出 `If-None-Match: *`。收到 412 `already_exists` 時，表單會提示更換識別碼。

任務清單與明細的輪詢間隔為 3 秒，執行節點與資源池為 5 秒。瀏覽器分頁隱藏時，管理台暫停輪詢並取消進行中的輪詢請求，分頁恢復顯示時立即更新。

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

在隔離的 Gateway 測試資料庫啟動核心並準備 Python Playwright 與 Chromium。從 `corgi/ui` 建置並啟動正式產物的同源預覽。

```sh
npm run build
GATEWAY_API_PROXY_TARGET=http://127.0.0.1:8080 npm run preview -w @agent-gateway/admin
```

在另一個終端機執行。環境變數 `GATEWAY_ADMIN_TOKEN` 或 `--token-file` 提供測試用權杖。

```sh
python scripts/smoke.py --url http://127.0.0.1:4174
```

每次執行會保留唯一命名的測試 Project、節點及一筆失敗任務供稽核。測試從瀏覽器操作管理流程，並以個別的 HTTP client 模擬宿主後端送件及節點報到。可加上 `--browser-channel chrome` 使用本機 Chrome，或以 `--screenshots` 指定截圖目錄。
