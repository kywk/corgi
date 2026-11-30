# 具名登入部署驗證

2026-12-01，工作分支 `wb-deploy`，基準 `8f9fb9d`。涵蓋 WB-01 的登入、回呼與權杖相容，以及 WB-04 的具名核准。 [驗收規格](spec.md) · [部署設定](../../../deploy/lab-masa/README.md#具名登入與發布治理)

## Lab 唯讀結果

PM 從 lab-masa 執行中的 Corgi 容器查得映像 `corgi:lab-8f9fb9df6216`，健康狀態為 `healthy`。登入設定摘要為 `named_config_absent`、`legacy_token_present`，對應既有權杖登入模式。實際 IdP client、回呼、群組與角色 grant，以及全域與 Project 治理開關仍待 lab 驗收。

## 工作樹隔離驗證

| 驗證 | 結果 |
| --- | --- |
| `python3 deploy/lab-masa/test_admin_config.py -v`，Docker Compose 5.5.0 | 三項通過。兩次重建 `service.env` 時，資料庫設定可更新，OIDC 設定、管理權杖及加密金鑰仍可完整讀回。合成 client secret 含 `$`、引號、反斜線、換行及中文。缺設定檔時保留權杖模式。錯誤 JSON、前綴或回呼在渲染時即拒絕，診斷訊息只顯示設定條件。 |
| `bash -n` 檢查 deploy、install，`go test ./cmd/gateway ./contracts -count=1`，管理台正式建置 | 通過。部署封存檔將渲染程式與同版安裝腳本一併納入 SHA256 校驗。 |
| E1／E2 PostgreSQL 17 整合測試 | 七個案例通過。涵蓋管理路由授權矩陣、既有 V1 憑證相容、OIDC 身分及限域、`/` 與 `/corgi/` 的瀏覽器回呼及深連結。擴權和改價預檢要求核准，草稿作者及共享權杖嘗試核准皆回 403，另一具名管理者核准後可發布。舊草稿版本的核准回 409。 |
| `enterprise_ea8.py --browser-channel chrome --auditor` | 使用合成 IdP、實際 Gateway 與隔離 PostgreSQL 17，在 `/corgi/` 完成公司 Agent 與 Workspace 分配各自發布、版本回復、Project 限域、值班撤權及稽核下鑽。平台上架與分配 4.30 秒，Project 驗證 1.50 秒，值班撤權 6.43 秒，稽核搜尋 1.44 秒。 |
| 追加 Chrome 查核 | 兩名合成管理者由正式登入入口取得不同 `human` actor ID。OIDC 開啟及未配置時，V1 權杖均進入相容 `#projects`，session 為 `system` actor。Gateway 重啟後，具名管理者讀回同一資料庫的全域治理為 `true`。 |

EA8 的操作斷言通過。執行期間 Gateway 記錄了版本及 Project 讀取錯誤，原因尚待釐清。

在工作樹根目錄執行。資料庫環境變數指向隔離 PostgreSQL，`GATEWAY_TEST_BROWSER_PYTHON` 指向已安裝 Playwright 的 Python。

```bash
python3 deploy/lab-masa/test_admin_config.py -v
go test ./internal/gateway -run '^TestPostgres(Enterprise(OIDC(Validation|Scope|Browser)|AdminRouteMatrix|LegacyUpgrade)|EA2ReleaseLifecycle|EA2WorkspaceReleaseAuthorization)$' -count=1 -v
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
go build -o /tmp/corgi-workbench-gateway ./cmd/gateway
python ui/scripts/enterprise_ea8.py --gateway-bin /tmp/corgi-workbench-gateway --browser-channel chrome --auditor
```

EA8 另需以 `GATEWAY_DATABASE_URL` 指定空白測試資料庫或 schema。 [隔離資料庫與瀏覽器環境](../../../ui/README.md#真實-gateway-驗收)
