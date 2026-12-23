# 不以 Agent Governance Toolkit 為基底，只借鏡其治理設計

Corgi 維持自有的 Go 控制面與資料面，不建立在 Microsoft [Agent Governance Toolkit](https://github.com/microsoft/agent-governance-toolkit)（AGT）之上。AGT 是嵌在 Agent 行程內的政策函式庫，管的是單一 Agent 能不能呼叫某個工具；Corgi 是 Agent 之外的多租戶服務，管的是誰能把任務交給哪個 Agent。兩者可以並用，但無法互相取代。

我們採用 AGT 的兩個做法並先行實作：每一筆管理變更都留下稽核，以及持續比對上游 Agent Card 與核准版本。

## Considered Options

- **以 AGT 為基底再開發**：評估時（2026 年 12 月），AGT 的政策引擎與 Agent 同行程執行，稽核、限流與停用開關都存在記憶體內；沒有多租戶、雙人覆核、A2A 路由或排程，營運主控台也在其提案中明確排除。Go 模組只有政策與稽核的基本功能，也沒有可引用的版本標籤。Corgi 的主要功能仍須全部自建，還要多維護一層外部相依。
- **只引用 AGT 的 Go 模組**：可用部分少，而且與 Corgi 以 PostgreSQL 交易保存狀態的方式不合。其政策引擎正移往 Agent Control Specification（ACS），該規格仍在測試階段，沒有 Go SDK。
- **不採用也不參考**：會錯過已經整理好的威脅模型。其中「管理操作沒有完整稽核」與「上游在核准後改變宣告」在 Corgi 確實存在。

## 採用的設計

| 設計 | Corgi 的做法 | 狀態 |
| --- | --- | --- |
| 完整稽核 | 稽核與變更寫在同一筆交易，稽核寫不進去時變更一併取消 | 已實作 |
| Card 指紋比對 | 背景定期讀取直連 Agent 的 Card，與核准版本逐欄比對 | 已實作 |
| 可驗證的稽核 | 以雜湊鏈串接紀錄，並以既有的 Ed25519 金鑰簽章 | 未排定 |
| 外部政策決策 | 只送出輸入摘要，逾時或錯誤時拒絕 | 未排定 |
| 綁定內容的核准 | 核准時記錄動作摘要，執行內容不同就失效 | 未排定 |

不採用信任分數、DID 身分與執行環（execution rings）。Corgi 以 API Key、專案授權和雙人覆核決定存取，沒有需要這些機制的情境。

## Consequences

- 領域儲存層在交易內說明變更了什麼，HTTP 入口與背景工作說明是誰做的（[`internal/platform/audit`](../../internal/platform/audit/audit.go)）。新增管理寫入操作卻沒有留下稽核時，`TestEveryAdminWriteIsAudited` 會失敗。
- 稽核只保存變更後的主要設定，不含憑證、Token 與密鑰。Webhook 只記主機名稱，因為路徑常帶有密鑰。
- 漂移只提醒，不停止派工。上游改版很常見，自動停用會讓上游能單方面中斷服務；用戶端仍使用核准的 Card，要採用新內容須重新讀取並再次覆核。
- 比對用的憑證只送往核准端點的同一來源，換了 Card 網址或端點都不會把憑證送到未核准的主機。
- 只比對有 Card 網址的直連 Agent。外連 Agent 在每次連線時自行回報 Card，目前不比對。
- 登入與登出不屬於任何工作區，尚未寫入這份稽核。
- 需要管制 Agent 內部的工具呼叫時，可在上游 Agent 自行安裝 AGT，Corgi 不介入。
- 若 ACS 提供穩定的 Go SDK，或 Corgi 決定管制 Agent 內部的工具呼叫，再重新評估。
