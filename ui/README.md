# Corgi 前端

前端工作區使用 Node.js 22.12 以上版本。管理台、獨立樣板及 Whippet 使用同一版 `@agent-gateway/ui`。

## 管理台契約與驗證

在 ui 目錄執行 npm ci，再執行 npm run generate:api、npm run build 和 npm test。
[產生器](admin/scripts/generate-api.mjs) 從 [OpenAPI v1](../contracts/openapi-v1.json) 建立型別、首屏路由與表單結構三份檔案，放在 admin/src/generated/。路由只收錄管理台原始碼引用的操作，契約調整或管理台新增操作後都要重新產生。

登入後從頂列選取工作區與專案。在 Agent 或群組清單送交發布申請，由另一位管理者到「雙人覆核」確認。技能在技能頁儲存草稿後發布。

建置時會為靜態檔預先產生 gzip 與 brotli 版本，由 Gateway 依瀏覽器支援的格式直接回傳。

## 安裝與啟動

在 `corgi/ui` 執行。

```sh
npm ci
npm run build
npm run dev:starter
```

樣板預設位於 `http://127.0.0.1:5175`，使用本機示範資料。選取清單中的任務即可看排隊、執行與失敗，或從「新增任務」送出一筆示範工作。正式靜態產物位於 `starter/dist/`，可獨立部署。

啟動 [Gateway 核心](../docs/history/http-v1.md)後，在另一個終端機執行管理台。

```sh
GATEWAY_API_PROXY_TARGET=http://127.0.0.1:8080 npm run dev:admin
```

管理台預設位於 `http://127.0.0.1:5174`。已設定 LDAP 時，輸入企業帳號與密碼登入。平台管理者也可展開「使用管理權杖或緊急登入」，以部署時設定的權杖登入，後續管理請求使用 HttpOnly session cookie。消費端 Workspace API Key 由宿主後端持有，核發或輪替時在管理台顯示一次。

正式環境可將 `admin/dist/` 掛入現有靜態站台，同源代理將網站根目錄的 `/v1/` 轉送至 Gateway 的 `/v1/`。使用 HTTPS 代理時，將 `GATEWAY_ADMIN_ORIGIN` 設為瀏覽器中的公開 origin（`scheme://host[:port]`），讓 Gateway 驗證 origin 並發出 Secure cookie。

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
