# 待審收件匣驗收

2026-12-01 在 `wb-inbox` 工作樹驗證。Gateway 從本次程式碼建置，以 `/corgi/` 提供管理台。資料來自隔離的 PostgreSQL 16 與合成 OIDC 帳號。

| 驗收情境 | 結果 |
| --- | --- |
| 平台管理者開啟公司目錄及收件匣 | 公司目錄回報 1 筆分配與 53 筆待審。收件匣第一頁 50 筆，第二頁 3 筆，ID 無重複。 |
| 目錄草稿深連結及返回 | 從第二頁以鍵盤開啟目錄草稿，焦點移至草稿標題。返回後回到原頁次及原連結。 |
| 390px 的 Workspace 管理者 | 具名登入還原 Project／Workspace 深連結，只看到該 Workspace 的 2 筆待審。表格可讀取三欄。分配草稿重新載入後可查看預檢並核准。 |
| 核准與撤權 | 核准後限域待審 2 → 1，公司待審 53 → 52，分配數維持 1。撤權後 Gateway 回 403，介面清除當前清單及入口。 |
| 計數、投影及分頁契約 | PostgreSQL 測試涵蓋同名 Workspace、重疊與混合角色 grant、平台專屬及委派草稿、空集合、未送審及阻擋、草稿修改後重跑預檢、過期基準、相同時間排序與游標項目發布後續頁。發布分配使分配數 4 → 5，停用 Agent 保留分配計數。 |
| 獨立預覽 | E0 合成資料以 `/corgi/` 啟動，標示「示範資料」，顯示目錄及分配共 2 筆待審。草稿開啟與返回焦點通過。 |

## 重現方式

將 `GATEWAY_TEST_DATABASE_URL` 指向專用測試資料庫，將 `GATEWAY_DATABASE_URL` 指向空白測試資料庫或 schema。Chrome 驗收使用已安裝 Playwright 的 Python。

```sh
npm --prefix ui run build
go test ./contracts ./internal/gateway -run '^(TestOpenAPIV1MatchesRoutes|TestPostgresReleaseInbox|TestPostgresEA2ReleaseLifecycle|TestPostgresEA2WorkspaceReleaseAuthorization|TestPostgresAdminStatistics)$' -count=1 -v
mkdir -p ui/.venv/inbox-check
go build -o ui/.venv/inbox-check/gateway ./cmd/gateway
python ui/scripts/release_inbox.py --gateway-bin ui/.venv/inbox-check/gateway --browser-channel chrome --screenshots ui/.venv/inbox-check/screenshots
```

瀏覽器驗收保存 `release-inbox-1440.png`、`release-inbox-390.png` 及 `release-inbox-draft-390.png`。獨立預覽的啟動與測試方式見[前端說明](../../../ui/README.md#開發預覽)。
