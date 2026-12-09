# 專案工作台實作計畫

採用 A 專案工作台與 B 的隔離演練及工作追查。唯一範圍模型是 Workspace ⊃ Project。下表保留各波進入條件；驗收結果見[單軌驗收紀錄](../single-track/acceptance.md)。前台實作入口為 `ui/admin`，共用元件位於 `ui/packages/design-system`。Go Gateway、PostgreSQL 與 runtime 沿用任務租約、預留及收據交易；schema 只由 Flyway 管理。每個工作包的寫入範圍、依賴與交接見[分工任務](tasks.md)，畫面對應實作見[原型與現行實作對照](../../design/agent-platform/implementation-map.md)。

## 波次與放行條件

| 波次 | 可交付增量 | 進入下一波的證據 |
| --- | --- | --- |
| 0 契約基線 | 盤點資料與下游，自現有 API 取樣去識別 fixture。記錄權限矩陣及登入介面決策。 | 每項畫面操作可指向 handler 或有負責人的待新增操作；同名 Workspace 與同 Workspace 兩個 Project 各有一筆預期結果。 |
| 1 身分與唯讀工作台 | 具名登入、角色授權與工作台外框；優先串工作、工作流、節點、費用與稽核的讀取 API。 | 各角色跑過允許／拒絕案例；網址直達、切換 Workspace、深連結與登出皆遵守 session 範圍。 |
| 2 配置與調度 | 上游模型探索與授權、Agent 單一綁定、Group 策略、資源套用、Project 下游目錄及送件；對接發布與費率版本。 | 同一 Project 兩個群組加一個直接目標通過；全域停用後新工作選擇合法備援；重送維持同一 task 與原執行快照。 |
| 3 治理與營運閉環 | 預檢／覆核／發布、隔離試跑、撤銷、緊急封鎖、Key 輪替、收據對帳與稽核匯出。 | 從一次呼叫追到具名變更、當次模型、資源版本與費用；模型回覆未知時保留待對帳，成功工作費僅收一次。 |

## 開工決策

1. 身分團隊與部署方決定企業 IdP 是否可透過現有 OIDC 傳遞 LDAP 群組。需要直接 LDAP 時，另定服務端連線、群組同步與撤權時效。以穩定身分識別對照角色與範圍，測試同名帳號、群組移除、會話撤銷及最後一位 superadmin 保護。
2. 平台團隊核對 Provider 模型端點、憑證來源、價格版本與 Workspace 授權。相同模型名稱不代表相同上游；依可證明等價的 Provider／Model 建立備援。MCP Manager 回報目錄的訊息版本、驗證來源、失聯與刪除模型語意以[節點契約](../../../contracts/agent-nodes-v1.md)為準。
3. 整合者凍結送件 fixture：Project Key 下以 Agent／Group 識別的目標。契約先由契約測試固定狀態碼、重送及撤權。

## 驗收環境與交付證據

| 層次 | 可重跑方式 | 應附證據 |
| --- | --- | --- |
| Go 與資料庫 | 以 Flyway 建立測試資料庫並設定專用 PostgreSQL 的 `GATEWAY_TEST_DATABASE_URL`，執行 `go test -race -count=1 -p 1 ./...` | 契約、跨範圍拒絕、並發最後席位與重送／重算結果。列出跳過項。 |
| 前台 | 在 `ui` 執行 `npm ci`、`npm run build -w @agent-gateway/admin`、`npm run test -w @agent-gateway/admin`；準備 Chromium 與測試 Gateway 後依[前台測試說明](../../../ui/README.md)跑 smoke。 | 各角色情境；桌面寬螢幕及 390px、鍵盤操作、慢速／失敗／空清單；確認正式包未載入本機示範登入與計價。 |
| 跨程序 | 依[隔離整合測試](../../../integration/README.md)執行 Gateway、節點、Worker MCP 與宿主案例。 | 模擬與實際供應商分列；提供一個 task ID、各 attempt 與同一筆預留／收據的核對結果。 |
| 部署環境 | 依部署拓撲執行 LDAP 群組登入、模型同步、節點 session、備援與對帳。 | 尚未取得目錄或供應商環境時標成尚待環境驗證。 |
