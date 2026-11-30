# WB-02 快照與設定來源驗收

公司 Agent 或 Workspace 分配的「查看任務快照」會以該 Agent 篩選任務清單。由任務明細開啟「比對目前配置與任務快照」，也可直接使用 `#tasks/{id}/agent-configuration` 深連結。比對採同一任務的 Project、Workspace 與 Agent，顯示 Gateway 的 UTC 觀測時間、任務送件時間及目前版本的發布時間。[WB-02 與 AC-02／03](spec.md) · [HTTP v1](../../../contracts/http-v1.md#目前配置與任務快照)

| 驗收項目 | 證據與判準 |
| --- | --- |
| AC-02 目錄返回 | 1440 px、390 px 用鍵盤開啟詳情與發布歷程，返回後保留查詢、排序、捲動、選取與列焦點。重新整理長 ID 深連結後仍可操作。對照 `catalog-1440.png`、`catalog-390.png`。 |
| AC-03 設定來源 | Workspace 管理者可讀公司版本來源，依序從繼承改為零個 Skill、選擇核准子集。平台管理者看到清除提示並發布關閉委派，重新整理後顯示繼承公司 Skill。Gateway 回傳 `skills: null` 與空領域指示。對照 `assignment-sources-390.png`。 |
| 新增草稿與費率 | 空目錄建立基準 `0` 的草稿，重整後仍可讀取，另一名具名管理者核准後發布。USD 12.34 保存為 1234，JPY 780 保存為 780。JPY 拒絕小數，審閱同時顯示原價與候選價。對照 `new-draft-1440.png`、`currency-change-1440.png`。 |
| 目前配置與任務快照 | 用真實送件保存公司版本 1、分配版本 3。關閉委派並改價後，並列公司版本 2、分配版本 4，舊任務保留原費率與 Skill。送件時間對帳任務資料，兩個發布時間對帳各自的發布紀錄。對照 `gateway-comparison.json` 與 `snapshot-comparison-1440.png`、`snapshot-comparison-390.png`。 |
| 限域與清理 | Workspace 管理者跨 Workspace 或 Project 查詢回 404。值班與稽核查詢回 403。已開啟的比較頁在撤權後回到 `#scope` 並清除比較資料。Go 專項另驗證多角色不得用值班 grant 讀比較、移除分配後仍可查原快照、舊任務無快照與清理後的保留欄位。對照 `scope-revoked-390.png`、`workspace-admin-390.webm`。 |

## 重現方式

從專案根目錄執行，使用空白的隔離 PostgreSQL 資料庫。Chrome 透過本機合成 OIDC issuer 登入，管理台由正式建置的 Gateway 掛載於 `/corgi/`。任務、草稿、發布、授權與快照由 Gateway 寫入並讀回 PostgreSQL。錄影為單 Workspace 管理者，畫面包含登入、分配、任務與撤權。[Playwright 安裝方式](../../../ui/README.md#企業管理台與-ea8)

```sh
npm --prefix ui ci
npm --prefix ui run e2e:install
npm --prefix ui run build
go build -o /tmp/corgi-wb02-gateway ./cmd/gateway
GATEWAY_DATABASE_URL='postgres://corgi:corgi@127.0.0.1:55432/corgi_wb02?sslmode=disable' \
  ui/.venv/bin/python -B ui/scripts/wb02_snapshot.py --gateway-bin /tmp/corgi-wb02-gateway \
    --browser-channel chrome --evidence /tmp/corgi-wb02-evidence
GATEWAY_TEST_DATABASE_URL='postgres://corgi:corgi@127.0.0.1:55432/corgi_wb02?sslmode=disable' \
  go test ./contracts ./internal/gateway -run '^Test(OpenAPIV1MatchesRoutes|PostgresTaskAgentConfiguration|PostgresCompanyTaskSnapshotAndCharges|PostgresEA3TaskDiagnosticsAndRetention)$' -count=1 -v
```
