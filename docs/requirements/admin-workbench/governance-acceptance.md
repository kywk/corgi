# WB-04 發布治理與 WB-05 停用影響驗收

2026-12-01 在 PM 提供的本機 PostgreSQL 容器 `corgi-wb-closure-pm`，使用專用 schema `wb_governance_20261201` 驗收。Chrome 158.0.8127.89 透過 `/corgi/` 操作實際 Gateway。兩個獨立瀏覽器 session 經本機合成 OIDC issuer 登入「平台管理者」和「審查管理者」。Gateway 驗證兩個具名個人身分、授權和治理寫入。證據時間以 UTC 儲存。[具名身分、影響清單與稽核事件](evidence/governance/result.json)

## 修復

- 開啟同一 Agent 的另一筆草稿時重讀生效版本與草稿清單。審查者從上一筆草稿切換到歷史回復草稿後，會以新草稿的實際基準版本核對預檢。
- 使用鍵盤操作「查看阻擋項目」時會展開 Workspace 檢查並移動焦點，可接著找出異動欄位及對應 Project 的政策或模型設定。
- 發布與停用影響共用 Workspace 計數，以 Project 和 Workspace ID 去重。影響範圍缺漏時顯示未知，個別檢查缺值時顯示已回報的原因，另辨識草稿基準過期、預檢失效和讀取錯誤。

## 驗收結果

| 項目 | 本機觀察 | 證據 |
| --- | --- | --- |
| AC-05 草稿、差異及雙人治理 | 公司草稿的基準為 0。畫面顯示變更原因、公司範圍與欄位差異。作者自審及另一名操作者參與編輯後自審均回 403。駁回的第 1 版不得再預檢，編輯成第 2 版後由審查者核准，作者發布。 | [具名核准](evidence/governance/01-named-approval.webp) |
| AC-05 衝突與撤權 | 另一名管理者先儲存後，原作者舊版儲存回 409，讀回及重比時保留名稱輸入。撤回審查者的授權後，發布回 409。重新預檢取得新草稿版本，恢復授權並由同一審查者核准當版後發布。 | [核准與發布事件](evidence/governance/result.json) |
| AC-05 阻擋定位 | 同名 `qa` 分屬兩個 Project，預檢分別回報 `policy_denied` 與 `model_not_ready`。核准及發布均回 409。由鍵盤展開檢查、聚焦模型 ID 差異、進入相關 Project 的政策和模型頁。 | [阻擋及設定入口](evidence/governance/03-blocker-location.webp) |
| AC-06 獨立 revision 及防重送 | 公司與分配都從各自的基準 0 開始。公司生效 revision 更新為 2 時，分配仍為 1。分配發布在 Gateway 寫入成功後丟棄瀏覽器回應，連續兩次啟用只送出一次寫入。重新讀取顯示分配 revision 1、發布者及唯一成功發布事件。 | [讀回結果](evidence/governance/02-recovered-publication.webp)、[版本與事件](evidence/governance/result.json) |
| AC-05 歷史回復與稽核 | 以生效 revision 2 為基準取回 revision 1 的設定，建立回復草稿，重新預檢和核准後發布為 revision 3。歷程保留 1、2、3，公司回復後分配歷程仍只有 revision 1。核對核准、駁回、發布和回復事件的具名操作者、範圍、草稿版本、變更原因及生效版本。 | [回復稽核](evidence/governance/05-restore-audit.webp)、[稽核事件](evidence/governance/result.json) |
| WB-05 停用影響 | Gateway 在分配前回傳空集合，分配後列出兩個 Project 的 `qa`。讀回兩個生效分配並核對預檢，兩筆均為 `ready` → `agent_disabled`。發布新版後，舊停用預檢提示基準過期。另在瀏覽器注入缺範圍、部分檢查及 503，確認各自顯示未知、已回報的檢查和重試提示。 | [停用影響清單](evidence/governance/04-disable-impact.webp)、[預檢內容](evidence/governance/result.json) |

管理台 TypeScript 與 Vite 建置通過。專用資料庫上的 Go 測試 `TestPostgresEA2ReleaseLifecycle` 和 `TestPostgresEA2WorkspaceReleaseAuthorization` 通過，包含歷史任務快照與發布授權檢查。

## 重跑

以下指令在專案根目錄執行。指定 PM 測試容器中的獨立 schema 與本機 Chrome。每次瀏覽器驗收會建立獨立的 Project 與 Agent，輸出截圖及真實 API 的稽核與預檢資料。

```sh
docker exec corgi-wb-closure-pm psql -U postgres -d workbench -v ON_ERROR_STOP=1 \
  -c 'CREATE SCHEMA wb_governance_retest'
GOTOOLCHAIN=local "$GOROOT/bin/go" build -o /private/tmp/corgi-wb-governance-gateway ./cmd/gateway
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
GATEWAY_DATABASE_URL='postgres://postgres@127.0.0.1:32817/workbench?sslmode=disable&search_path=wb_governance_retest' \
  /private/tmp/corgi-company-py313/bin/python ui/scripts/workbench_governance.py \
  --gateway-bin /private/tmp/corgi-wb-governance-gateway \
  --evidence-dir /private/tmp/corgi-wb-governance-retest
```

[瀏覽器驗收腳本](../../../ui/scripts/workbench_governance.py)
