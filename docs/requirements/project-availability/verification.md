# 整合驗證紀錄與執行入口

[開關驗收矩陣](acceptance.md)與[CR4 驗收](../consumer-registration/acceptance.md)分別記錄結果。CR4 放行狀態以[交接](../../handoff/consumer-registration.md)為準。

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

## CR4 專案開關與配給驗證

以下從儲存庫根目錄執行。先確認整合版本含[開關樣本](../../../integration/testdata/availability/README.md)及[三語 HTTP 測試](../../../integration/agent-gateway/interop/availability/README.md)。依測試目的選擇入口。

| 驗證面 | 指令與預期 |
| --- | --- |
| 契約 | `env -u GOROOT go test -count=1 -v ./contracts -run '^TestProjectAvailabilityWire$'` 核對握手、配給快照與精查 |
| 合成資料 | `env -u GOROOT go test -count=1 -v ./integration -run '^TestAvailability(Snapshot)?Fixture$'` 核對授權請求、同名配給隔離與暫停時的證據期限 |
| Gateway 開關 | `env -u GOROOT go test -count=1 -v ./integration -run '^TestWorkbenchAvailability$'` 需隔離資料庫。核准啟用後切換 Project、Agent、Group，驗證實際領件與跨範圍拒絕 |
| 三語 HTTP | `CORGI_PA41=1 env -u GOROOT go test -race -count=1 -v -run TestPA41 ./integration/agent-gateway/interop` 使用合成服務，驗 GET 304、撤銷與換版、無探索權的 POST 精查及部分核准 |
| 三語接真實 Gateway | [執行方式](../../../integration/sdk_availability/README.md)需隔離資料庫，驗 AC03、06 及 AC08、09 的部分情境。離線、佇列已滿、混合成員與精確期限另驗 |

每次記錄提交、實際命中案例、通過、失敗、略過與待環境驗證項目。合成 HTTP 不涵蓋真實授權與派工。完整 CR4 尚須依[計畫](../consumer-registration/plan.md)核對 AC03、06–10、15、18。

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

## 2026-12-15 · B1～B4 歷史紀錄

以下僅列當時的專案、管理與隔離證據。最後全量測試版本為 `22da2b7`。這些結果不計入 CR4 放行。

### 逐項證據

| 案例 | 實際命中 | 觀察結果 |
| --- | --- | --- |
| AT-11 | `TestAvailabilityTransactions`、`TestOpenChecksFlywayVersion` | 空庫 migrate 至 V18，validate 通過 18 版。範本複製庫可啟動，錯版及缺歷史表拒絕啟動。 |
| AT-12 | `TestPostgresPA13Slug`、`TestPA21Handshake`、`TestWorkbenchAvailability` | ID 與 Slug 指向同專案，拒絕重複及非法值，舊值失效。另一 Workspace 同 Slug 不可見。 |
| AT-13 | `TestPA12Workspace`、`TestPA12Rotation`、`TestPA12ConcurrentRevision`、`TestPostgresPA13RevisionRaceAndRollback`、`TestPA34ReadOnlyLists` | 同版本競寫只有一方成功，無部分覆寫。跨界拒絕、遮罩及混合角色檢查通過。GA8 實測自審 403、他人領取 404、重領 409，GA11 接手不核發 token。 |
| AT-14 | `TestPostgresPublicationAliases`、`TestWorkbenchAvailability`、`TestAgentResourcePolicyVerifiedDeliveryPostgres` | A/X、B/X 分開領件。同一把 Key 以 B 查詢、續行或取消 A 的任務回 404，無法讀取 A 的已驗證成果。相同專案重複別名受約束。 |
| AT-22 | `TestPA21ProjectSwitch`、`TestWorkbenchAvailability` | 連續兩輪停用 X、暫停 A、恢復 A。X 保持停用，Y 恢復，B/X 可獨立領件。 |
| AT-23 | `TestPA21GroupSwitch`、`TestPostgresPA13Availability`、`TestSDKAvailability` | Group 獨立啟停，成員全停時回 no_eligible_member，Project 仍可用。恢復一位後核對實際選員。 |
| AT-24 | `TestAT24Invocation`、`TestAT24InvokeWithoutDiscover`、`TestSDKAvailability` | 兩個 Gateway 共用資料庫。舊快取、名片網址、HTTP、JSON-RPC 與 MCP 不能繞過停用。拒絕後沒有新增任務與執行。 |
| AT-25 | `TestAT25Invocation`、`TestAT25RemoteAcceptedBeforeRevoke`、`TestAT25ArtifactIdentity`、`TestPA12Suspension`、`TestGA5ConsumerKeyLifecycle` | 移除授權只影響 A，停用、到期或撤銷 Key 後阻擋新請求。已受理工作仍可完成。獨立 Key 不受影響，封存 A 後 B 仍可送件。 |
| AT-34 | `TestPostgresAvailabilityBrowser`、`ui/scripts/availability.py` | Chromium 159.0.8154.6、WebKit 27.2 各 1440 與 390 px，真實及合成各 4/4。核發表單與篩選列四欄均為 44 px。鍵盤、摘要、搜尋、編輯、重載、三種開關、409 焦點及 403/404 均通過。 |
