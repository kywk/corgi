# PW01 身分與 RBAC 合成案例

這組案例對應 PW01 身分契約盤點、PW-08 認證與授權及 PW-09 稽核。識別碼、事件與目錄群組均為合成資料。[證據矩陣](../../../../pw01-rbac.md) · [工作台規格](../../../../docs/requirements/project-workbench/SPEC.md)

| 檔案 | 重播內容 |
| --- | --- |
| [`v1.json`](v1.json) | 現行 HTTP 的登入、session、同名 Workspace 隔離、匯出建檔／取頁／ACK、權限與會話撤銷。 |
| [`workbench.json`](workbench.json) | 新 Workspace／Project 對照與六角色目標案例。`cases` 使用初始指派，`revoke.retries` 移除指定指派後重跑原案例的 actor、動作和 scope。`assignment_ids` 為本次允許的來源。 |

## 離線驗證

在儲存庫根目錄執行。測試核對 v1 步驟的路由、Gateway gate、OpenAPI 狀態碼與錯誤代碼，再用合成指派重播工作台允許、拒絕和撤權重試。`allow` 代表權限判定通過，實際成功狀態碼依各端點契約。

```sh
GOCACHE="$(mktemp -d)" GOPROXY=off GOTOOLCHAIN=local go test ./contracts \
  -run '^TestPW01RBAC' -count=1 -v
```

PW03 使用 Gateway 的正式判定重播 28 個初始案例與 3 個撤權重試。

```sh
GOTOOLCHAIN=local go test ./internal/gateway -run '^TestPW03WorkbenchRBACFixture$' -count=1 -v
```

合入 PW02 migration `028` 並設定專用 `GATEWAY_TEST_DATABASE_URL` 後，執行 `go test ./internal/gateway -run '^TestPostgresPW03WorkbenchRBAC$' -count=1 -v`。此測試透過合成 IdP 發出已簽章群組，重播同 cookie 授權、實際寫入、跨域拒絕、獨立匯出與 ACK、具名撤權稽核，以及兩個 Gateway 同時撤銷平台管理者。企業 IdP 的 LDAP 同步時效另於部署環境驗證。

## 在隔離 Gateway 重播 HTTP v1

1. 在專用測試資料庫建立 `notes-project` 的 `qa`、`demo`，以及 `records-project` 的 `qa`。兩個 `qa` 的名稱皆為 `QA`。在測試中以 `events` 寫入 `gateway_audit`，比照既有 `TestPostgresEA3AuditSearchExportAndExpiry` 的種子資料。每個事件使用各自的 `scope`、`action` 和 `task_id`。
2. 使用本機測試 OIDC provider，將 `group_grants` 放入 OIDC 測試設定。測試 provider 發出 `oidc_claims` 的 `sub` 和 `groups`，`iss` 改為當次測試 issuer。依正常 OIDC 流程產生簽章、audience、nonce 和有效期。`reviewer` 使用獨立 cookie jar，`platform` 使用隔離環境的平台管理者身分，`anonymous` 不帶憑證。
3. 依 `steps` 順序，以 `route` 查出 `method` 和 `path`，帶入 `query` 和 `body`。`oidc_callback` 使用 IdP 導回的 URL，`login-callback-retry` 原樣重送前一步的 callback URL。`relogin` 使用一筆新的登入交易。其餘步驟沿用原 client。
4. `save` 將回應欄位保存為變數，例如 `actor.id` 存成 `actor_id`。將路徑、查詢、本文和預期本文中的 `{變數}` 換成該次取得的值。`location_fragment` 比對 `Location` 的 hash，`body_contains` 比對列出的欄位及陣列，`task_ids` 比對該頁事件的完整 task ID 清單，`same_body_as` 比對指定步驟的 JSON 回應。清除授權後以原 session、checkpoint 和 cursor 重試，依序驗證 `403`、恢復後的重送與 ACK。

既有 Gateway 回歸測試可在設定專用 `GATEWAY_TEST_DATABASE_URL` 後執行。這些測試各自建置資料與測試 IdP，涵蓋 OIDC 驗證／限域／撤權，以及 checkpoint 取頁、授權重查和 ACK。

```sh
GOTOOLCHAIN=local go test ./internal/gateway \
  -run '^(TestPostgresEnterpriseOIDC(Validation|Scope)|TestPostgresEA3AuditSearchExportAndExpiry)$' \
  -count=1 -v
```
