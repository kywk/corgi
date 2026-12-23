# Agent 資源政策 P0 fixture

> 歷史參考，不是現行契約。見[說明](../../README.md)。

這些 JSON 為合成的輸入及預期結果。各案例由標記的初始狀態開始，時間為固定的 UTC 範例值。驗收時另存實際執行證據。

| 檔案 | 用途 |
| --- | --- |
| [scenario.json](scenario.json) | H（摘要 Harness）、S（遮罩 Skill）、同名 Project Skill、A／B／C 與新 Project，以及指定路由的節點和 profile。包含規則選擇、AND 範圍、固定版本衝突及選擇失效的共用向量。 |
| [admin.json](admin.json) | 草稿、預檢、具名覆核、發布、有效清單、緊急封鎖的路由請求及預期結果。每個案例的 `setup` 指定狀態或發生在請求前的事件。 |
| [runtime.json](runtime.json) | 相同快照的 Workspace 預覽、HTTP／MCP 下發、載入回執、受管結果與步驟證據。`delivery_checks` 記錄共用服務的拒絕原因與通過驗證的 A2A 成果。包含派工資格、工具交集、輸出調包、跨 attempt 證據及封鎖競爭案例。 |

T1 以 `admin.json` 的草稿與覆核案例驗證交易。T2 用 `scenario.json` 的規則與 `runtime.json` 的 digest 對齊解析。T3 與 T4 共用載入、租約與交付案例。T5 可使用 `admin.json` 的成功回應與拒絕碼製作介面。T6 依需求的 A1–A10 驗收，另跑管理台版寬、資料庫競爭和回退演練。

在工作樹根目錄執行 `go test ./contracts/...` 驗證契約、路由覆蓋及 fixture。
