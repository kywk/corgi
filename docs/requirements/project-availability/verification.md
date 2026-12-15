# 整合驗證紀錄與執行入口

目前僅完成文件設計與現行指令來源查核。未執行下表功能驗收，未放行任何批次。[驗收矩陣](acceptance.md)描述應達成的結果。

## 從儲存庫根目錄執行

以下為現有入口，需在對應批次加入新斷言。依[整合說明](../../../integration/README.md)準備隔離 PostgreSQL、具 CREATEDB 的測試帳號與 `GATEWAY_TEST_DATABASE_URL`。若使用本地部署，先循[專案規範](../../../AGENTS.md)載入私人環境入口。

| 驗證面 | 指令與前提 |
| --- | --- |
| 契約與範例 | `go test -count=1 -v ./contracts ./examples/...`，非 Go 範例依各自 README 另跑 |
| 空庫與 Gateway | 對全新測試庫設定 `FLYWAY_URL`、`FLYWAY_USER`、`FLYWAY_PASSWORD`，執行 `./scripts/flyway.sh migrate && ./scripts/flyway.sh validate`，再跑 `go test -count=1 -v ./internal/testdb ./internal/gateway` |
| Go SDK | `(cd sdks/go && go test -count=1 -race -v ./...)`。此為獨立 Go 模組 |
| Java SDK | JDK 17 以上與 Maven，執行 `mvn -f sdks/java/pom.xml test` |
| Node.js SDK | Node.js 20 以上及必要的 TypeScript 依賴，執行 `npm --prefix sdks/node test`，確認 ESM 與 CommonJS |
| 管理台 | Node.js 22.12 以上，執行 `npm --prefix ui ci && npm --prefix ui run build && npm --prefix ui/admin test` |
| 瀏覽器準備 | `npm --prefix ui run e2e:install` 安裝 Chromium，再用 `PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" ui/.venv/bin/python -m playwright install webkit`。安裝成功不代表畫面已驗收 |
| 整合 | `./integration/run.sh workbench`、`./integration/run.sh governance`，放行前執行 `go test -count=1 -p 1 -v ./...` 與 `./integration/run.sh all` |

B0 建立共用樣本。B3 須補三語狀態與雙瀏覽器腳本。B4 補齊使用真實 Gateway 的多專案入口，並在本頁登記可重跑的確切指令。握手測試應驗證每個 Project 各送一個 `POST /v1/handshake`，每次 `projects` 只含一項。狀態同步追蹤 `GET /v1/projects/{project}/availability`，分別統計管理操作、背景查詢與業務請求。現有 Agent Gateway 的同名批次與測試編號不可代替本工作包。

## 放行紀錄

| 批次 | 案例 | 目前結果 |
| --- | --- | --- |
| B0 | AT-01～02 | 未執行，待建立契約樣本 |
| B1 | AT-11～14 | 未執行，待隔離資料庫 |
| B2 | AT-21～25 | 未執行，待 Gateway 實作 |
| B3 | AT-31～35 | 未執行，待三語與雙瀏覽器驗證 |
| B4 | AT-41～42 | 未執行，待跨元件整合 |
| B5 | AT-51～52 | 延後，獨立驗收 |

每次登錄日期、提交識別、工具版本、指令、實際命中的測試名與案例、通過、失敗、略過及待環境驗證項目。缺少必要案例、測試被略過或只回傳成功結束碼，均不得判為通過。共享文件僅記去識別結果，本地驗測紀錄存放於 Git 忽略的私人目錄。
