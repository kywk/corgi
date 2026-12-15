# 整合驗證紀錄與執行入口

B0～B4 已完成驗收，B5 另案處理。[驗收矩陣](acceptance.md)描述應達成的結果。

## 從儲存庫根目錄執行

依[整合說明](../../../integration/README.md)準備隔離 PostgreSQL、具 CREATEDB 的測試帳號與 `GATEWAY_TEST_DATABASE_URL`。若使用本地部署，先循[專案規範](../../../AGENTS.md)載入私人環境入口。

| 驗證面 | 指令與前提 |
| --- | --- |
| 契約與範例 | `go test -count=1 -v ./contracts ./examples/...`，非 Go 範例依各自 README 另跑 |
| 空庫與 Gateway | 對全新測試庫設定 `FLYWAY_URL`、`FLYWAY_USER`、`FLYWAY_PASSWORD`，執行 `./scripts/flyway.sh migrate && ./scripts/flyway.sh validate`，再跑 `go test -count=1 -v ./internal/testdb ./internal/gateway` |
| Go SDK | `(cd sdks/go && GOTOOLCHAIN=go1.27.5 go test -count=1 -race -v ./...)`。此為獨立 Go 模組 |
| Java SDK | JDK 17 以上與 Maven，執行 `mvn -f sdks/java/pom.xml test` |
| Node.js SDK | Node.js 20 以上及必要的 TypeScript 依賴，執行 `npm --prefix sdks/node test`，確認 ESM 與 CommonJS |
| 管理台 | Node.js 22.12 以上，執行 `npm --prefix ui ci && npm --prefix ui run build && npm --prefix ui/admin test` |
| 瀏覽器準備 | `npm --prefix ui run e2e:install` 安裝 Chromium，再用 `PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" ui/.venv/bin/python -m playwright install webkit`。安裝成功不代表畫面已驗收 |
| 整合 | `./integration/run.sh workbench`、`./integration/run.sh governance`，放行前執行 `go test -count=1 -p 1 -v ./...` 與 `./integration/run.sh all` |

三語狀態、雙瀏覽器與真實 Gateway 的[重跑方式](#重跑方式)及[逐項證據](#逐項證據)列於下方。每次握手只含一個 Project，快照、管理操作與業務請求分開計數。

## 放行紀錄

| 批次 | 案例 | 目前結果 |
| --- | --- | --- |
| B0 | AT-01～02 | 通過清冊核對、三語解析與合成重播，詳下表 |
| B1 | AT-11～14 | 通過空庫、版本檢查、授權競寫與同名隔離 |
| B2 | AT-21～25 | 通過握手、局部啟停與逐次授權 |
| B3 | AT-31～35 | 通過三語狀態機、雙瀏覽器各兩種寬度 |
| B4 | AT-41～42 | 通過雙 Gateway、三語實測、契約與全量回歸 |
| B5 | AT-51～52 | 延後，獨立驗收 |

每次登錄日期、提交識別、工具版本、指令、實際命中的測試名與案例、通過、失敗、略過及待環境驗證項目。缺少必要案例、測試被略過或只回傳成功結束碼，均不得判為通過。共享文件僅記去識別結果，本地驗測紀錄存放於 Git 忽略的私人目錄。

## 2026-12-15 · B1～B4

B0 基準 `f0d8319`，交接 `5ff1d56`。Wave 4A 整合 `6db0489`，三語與投影 `da0d820`、`f4c8d1c`，雙瀏覽器 `b2a9716`，選單修正 `fd30fb1`，最後全量測試使用 `22da2b7`。僅用隔離資料庫、測試目錄與測試 Worker，不呼叫外部模型。

工具版本為 PostgreSQL 16.16、Flyway 13.13.0、Go 1.27.5、JDK 21.0.9、Maven 3.9.16、Node.js 22.24.0、Python 3.13.15。瀏覽器版本與高度見 [UI 實測](../../../ui/README.md#at-34-真實-gateway-驗證)。

### 重跑方式

使用上表的隔離環境，建置 UI 並安裝兩個瀏覽器。以下 Bash 範例讓所有瀏覽器案例使用相同的管理台建置。若瀏覽器已放在 Playwright 的系統快取，將 `PLAYWRIGHT_BROWSERS_PATH` 指向該處。Python 須能使用測試注入的 `SSL_CERT_FILE` 驗證測試憑證。保留 TLS 驗證。

```bash
set -euo pipefail
export GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python"
export PLAYWRIGHT_BROWSERS_PATH="${PLAYWRIGHT_BROWSERS_PATH:-$PWD/ui/.venv/browsers}"
export GATEWAY_RUDY_SANDBOX_PLAYWRIGHT="$GATEWAY_TEST_BROWSER_PYTHON"
export GATEWAY_RUDY_HISTORY_PLAYWRIGHT="$GATEWAY_TEST_BROWSER_PYTHON"
export RUDY_BROWSER_PYTHON="$GATEWAY_TEST_BROWSER_PYTHON"
for var in $(rg -o --no-filename 'GATEWAY_TEST_[A-Z0-9_]+ADMIN_DIR' internal/gateway integration -g '*test.go' | sort -u); do
  export "$var=$PWD/ui/admin/dist"
done
bash integration/testdata/availability/verify.sh
CORGI_PA41=1 go test -race -count=1 -v -run TestPA41 ./integration/agent-gateway/interop
"$GATEWAY_TEST_BROWSER_PYTHON" -B ui/scripts/availability.py
sh ui/scripts/availability_live.sh
./integration/sdk_availability/run.sh
./integration/run.sh all
(
  binaries=$(mktemp -d)
  trap 'rm -rf "$binaries"' EXIT
  go build -o "$binaries/" ./cmd/node ./cmd/worker-mcp
  export CORGI_INTEGRATION_NODE="$binaries/node" CORGI_INTEGRATION_WORKER_MCP="$binaries/worker-mcp"
  CORGI_TEST_INTEROP=1 CORGI_PA41=1 go test -count=1 -p 1 -v ./...
)
```

### 逐項證據

| 案例 | 實際命中 | 觀察結果 |
| --- | --- | --- |
| AT-11 | `TestAvailabilityTransactions`、`TestOpenChecksFlywayVersion` | 空庫 migrate 至 V18，validate 通過 18 版。範本複製庫可啟動，錯版及缺歷史表拒絕啟動。 |
| AT-12 | `TestPostgresPA13Slug`、`TestPA21Handshake`、`TestWorkbenchAvailability` | ID 與 Slug 指向同專案，拒絕重複及非法值，舊值失效。另一 Workspace 同 Slug 不可見。 |
| AT-13 | `TestPA12Workspace`、`TestPA12Rotation`、`TestPA12ConcurrentRevision`、`TestPostgresPA13RevisionRaceAndRollback`、`TestPA34ReadOnlyLists` | 同版本競寫只有一方成功，無部分覆寫。跨界拒絕、遮罩及混合角色檢查通過。GA8 實測自審 403、他人領取 404、重領 409，GA11 接手不核發 token。 |
| AT-14 | `TestPostgresPublicationAliases`、`TestWorkbenchAvailability`、`TestAgentResourcePolicyVerifiedDeliveryPostgres` | A/X、B/X 分開領件。同一把 Key 以 B 查詢、續行或取消 A 的任務回 404，無法讀取 A 的已驗證成果。相同專案重複別名受約束。 |
| AT-21 | `TestPA21Handshake`、`TestPA21Visibility`、`TestPA21DiscoverOnly`、`TestAT24InvokeWithoutDiscover` | 個別拒絕只回輸入索引及原因。不同 Key 看到不同範圍，僅 invoke 不列舉，可精查指定目標。 |
| AT-22 | `TestPA21ProjectSwitch`、`TestWorkbenchAvailability` | 連續兩輪停用 X、暫停 A、恢復 A。X 保持停用，Y 恢復，B/X 可獨立領件。 |
| AT-23 | `TestPA21GroupSwitch`、`TestPostgresPA13Availability`、`TestSDKAvailability` | Group 獨立啟停，成員全停時回 no_eligible_member，Project 仍可用。恢復一位後核對實際選員。 |
| AT-24 | `TestAT24Invocation`、`TestAT24InvokeWithoutDiscover`、`TestSDKAvailability` | 兩個 Gateway 共用資料庫。舊快取、名片網址、HTTP、JSON-RPC 與 MCP 不能繞過停用。拒絕後沒有新增任務與執行。 |
| AT-25 | `TestAT25Invocation`、`TestAT25RemoteAcceptedBeforeRevoke`、`TestAT25ArtifactIdentity`、`TestPA12Suspension`、`TestGA5ConsumerKeyLifecycle` | 移除授權只影響 A，停用、到期或撤銷 Key 後阻擋新請求。已受理工作仍可完成。獨立 Key 不受影響，封存 A 後 B 仍可送件。 |
| AT-31 | Go `TestAT31ParallelHandshake`、Java `at31ParallelHandshakeAndIsolation`、Node.js `AT-31 independent handshakes` | B 等待逾時時 A 已成功送件，B 放行後可用，C 維持未授權。 |
| AT-32 | Go `TestAT32Snapshots`、`TestAT32LateResponseAndCancel`、Java `at32StaleReplyEventsGroupAndRecovery`、Node.js `AT-32` | 本機查詢零 HTTP，已停用及過期零業務請求。舊回應不得覆寫，恢復、通知、關閉及取消測試通過。 |
| AT-33 | Go `TestAT33Timing`、`TestAT33RetryBound`、Java `at33SchedulerDelaysNoTransportRetryAndReset`、`at33RetryFixedProjectAndMessage`、Node.js `AT-33` | 驗證正常週期 30 秒、單次逾時 5 秒、5～60 秒退避、90 秒有效期、自訂參數與固定專案最多重試三次。 |
| AT-34 | `TestPostgresAvailabilityBrowser`、`ui/scripts/availability.py` | Chromium 159.0.8154.6、WebKit 27.2 各 1440 與 390 px，真實及合成各 4/4。核發表單與篩選列四欄均為 44 px。鍵盤、摘要、搜尋、編輯、重載、三種開關、409 焦點及 403/404 均通過。 |
| AT-35 | Go `TestAT35Open`、Java `at35ExplicitOpenAndDefault`、Node.js `AT-35 local lookup` | 本機取得物件不增加網路請求，動態加入另行握手。多專案必須明選，不可用時不改送。 |
| AT-41 | `TestSDKAvailability/{go,java,node}`、`TestPA41` | 真實雙 Gateway 每語各 4 次握手、13 次切換、29 次業務 HTTP，其中 8 次拒絕、21 次完成。另有 18 次本機攔截、HTTP 與 JSON-RPC 各 2 次直接拒絕。合成傳輸兩種模式共 6/6。 |
| AT-42 | `TestProjectAvailabilityWire`、`TestOpenAPIV1MatchesRoutes`、`TestPostgresAgentGatewayInterop`、全量與範例 | 見下方統計。 |

### 測試統計與限制

- 根模組全量測試共 26 個有測試的套件，頂層案例 488 通過、0 失敗、4 略過。其中 Gateway 307/307、契約 33/33、整合 31/31。下列分項與全量有重疊，不重複加總。
- `TestManagerHost` 與 `TestHostProcess` 是由其他測試啟動的輔助程序，單獨執行時略過。`TestRealHostThreeTasks` 與 `TestRealHostManagerCrossGroup` 需要 `CORGI_REAL_HOST=1` 與外部 Claude Code，未執行。AT-42 不要求外部模型。AT-11～42 所列必要案例均已執行。
- 三語獨立測試共 104 項，Go race 27、Java 39、Node.js 38，零失敗與略過。管理端涵蓋 `/issue`、`/claim` 及遮罩清單。Go 測試工具鏈低於 1.25 會排除含 synctest 的狀態機案例，須檢查輸出。
- 管理台建置成功，單元測試 98/98。真實 Gateway 與 SDK [整合入口](../../../integration/sdk_availability/README.md) 的快照 A/B 次數分別為 Go 25/25、Java 26/24、Node.js 23/25。快照數受排程影響。失效視窗以等待點控制，Java、Node.js 已能取得 A2A 首個 Gateway 原因。
- `./integration/run.sh all` 31/31，含 A2、A4、管理台治理瀏覽器、工作台與客服範例。契約與 Go 範例 44/44。另以 `python3 -B -m unittest discover -s examples/<目錄> -v` 驗證 key-scanner 1、linear-workflow 1、stem-demo 5，`python3 -B integration/linear_workflow_host.py` 1 項通過。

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

B0 當時只驗證合成傳輸，使用可控等待點、時鐘與合成 ID。真實核發、跨 Gateway 授權與雙瀏覽器結果見上方 B1～B4 紀錄。
