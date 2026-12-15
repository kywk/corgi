# 整合驗證紀錄與執行入口

B0 已完成清冊與共用樣本驗證，B1 起尚未執行功能驗收。[驗收矩陣](acceptance.md)描述應達成的結果。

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
| B0 | AT-01～02 | 通過清冊核對、三語解析與合成重播，詳下表 |
| B1 | AT-11～14 | 未執行，待隔離資料庫 |
| B2 | AT-21～25 | 未執行，待 Gateway 實作 |
| B3 | AT-31～35 | 未執行，待三語與雙瀏覽器驗證 |
| B4 | AT-41～42 | 未執行，待跨元件整合 |
| B5 | AT-51～52 | 延後，獨立驗收 |

每次登錄日期、提交識別、工具版本、指令、實際命中的測試名與案例、通過、失敗、略過及待環境驗證項目。缺少必要案例、測試被略過或只回傳成功結束碼，均不得判為通過。共享文件僅記去識別結果，本地驗測紀錄存放於 Git 忽略的私人目錄。

## 2026-12-15 · B0

AT-01（基準 cf24c94，清冊 227620e）通過靜態追查。以 `git grep -lE '/v1/agents|/agents/|Project Key|project_key' -- contracts examples integration sdks ui/admin/src` 篩選引用，另核對 Flyway、Gateway 身分與協定 handler、管理路由及產生網址的位置。結果見[主表](inventory.md)、[資料與管理](storage.md)、[三語與前端](clients.md)。確認全域衝突檢查及缺專案的網址，現行有效目錄 SQL 已有專案條件。

AT-02（f4894ea）先以 `go test -v replay_test.go` 確認缺 cases.json 時 TestAT02 失敗。從根目錄重跑 `bash integration/testdata/availability/verify.sh`。本機移除不符版本的 GOROOT 並指定可寫 GOCACHE。Go 1.27.5、JDK 21.0.9、Jackson 2.18.3、Node.js 22.24.0。Java Read、Node read.mjs 各解析並比對 42 步完整資料，Go TestAT02 合成重播 42 步通過，失敗與略過均為 0。

下表各列只計列出的步驟。逐步輸入、HTTP 回應、可見目標、錯誤、事件及五種計數見[案例](../../../integration/testdata/availability/cases.json)與[執行說明](../../../integration/testdata/availability/README.md)。

| 步驟 | 預期與觀察一致 | 握手 | 快照 | 管理 | 業務 | 執行 |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| start-B 至 fast | B 等待逾時仍 HANDSHAKING，C 與跨工作區 D 都以 200 項目錯誤進入 UNAUTHORIZED，無可見目標。A 先 AVAILABLE，送 x 成功 | 4 | 1 | 0 | 1 | 1 |
| release-B 至 slow | 釋放原握手，B 獨立可用 | 0 | 1 | 0 | 1 | 1 |
| disable-x 至 sibling | A/x 舊快取遭 403，更新後本機拒絕。B/x、A/y 可執行 | 0 | 1 | 1 | 3 | 2 |
| pause 至 resumed | A 暫停後 y 被擋，B/x 正常。A 恢復後 x 仍停用，y 成功 | 0 | 2 | 2 | 2 | 2 |
| enable-x 至 group-on | x 重啟成功，g 獨立停用再恢復 | 0 | 3 | 3 | 2 | 2 |
| expire 至 fresh-send | 90 秒到期為 UNAVAILABLE，零送件。新快照後僅執行新請求 | 0 | 1 | 0 | 1 | 1 |
| 合計 | 42 步 | 4 | 9 | 6 | 10 | 9 |

僅放行 B0。[B1 所有權](tasks.md)已指定。合成傳輸使用可控等待點與時鐘，ID 為合成值。真實核發、資料庫、跨 Gateway 授權、SDK 排程與通知、兩種瀏覽器及範例整合均待後續批次，未列入本次通過項目。
