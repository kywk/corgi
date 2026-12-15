# 三語 SDK 與 CLI 交付契約

[開發者指南](../../guides/consumer-registration.md) · [心跳](heartbeat.md) · [需求清單](manifest.md)

## 使用順序

| 語意 | Go | Java | Node.js |
| --- | --- | --- | --- |
| 建立 | corgi.Connect(ctx, options) | Corgi.connect(options) | Corgi.connect(options) |
| 選取 | client.Project(ref).Agent(name) | client.project(ref).agent(name) | client.project(ref).agent(name) |
| 等待送件 | WaitUntilAvailable(ctx) | waitUntilAvailable(timeout) | waitUntilAvailable({timeout, signal}) |
| 等待立即執行 | WaitUntilReady(ctx) | waitUntilReady(timeout) | waitUntilReady({timeout, signal}) |
| 事件 | 訂閱與取消函式 | 可關閉的訂閱 | on 與解除訂閱 |
| 釋放 | Close() | try-with-resources | close() |

各欄為目標語意示意。CR0 對照既有 [Go](../../../sdks/go/README.md)、[Java](../../../sdks/java/README.md)、[Node](../../../sdks/node/README.md) 凍結實際簽章、錯誤型別與取消方式。消費端及 admin 分開打包。

1. 本地驗證先於網路請求。專案數、路徑、名稱、檔案、Manifest 結構不合法立即回報。端點與 Key 外部注入。單 Project 可省略選取，多 Project 一律指定，不依可用數量改路由。
2. 按 Project 啟動握手，ID 與 Slug 合併為正式 ID。不同 Client 不共用可見狀態。來源 discover、manifest、hybrid 與策略 auto、verify-only 正交。沒有 discover 權限時只能確認自己的已知需求。未配給需求保留位置與原因。
3. Client 等待集合為必要需求；無必要需求時仍先完成對應 Project 的身分及需求比對。未知或待審不當作成功。逾時只取消本次等待，結果附尚未達標項目。不可恢復錯誤明確結束等待。
4. 每個需求維護 active、desired 及核准進度。reload 驗證失敗保留原設定。when-approved 保留有效 active 並揭露差異，immediate 立刻改驗 desired。單次送件原子擷取配給版。遲到的舊回應不可覆蓋新世代。
5. 依 [Q59](spec.md) 統一 code、retryable、retryAfter 與追蹤資料。對相同 messageId 的安全重送保持相同內容、主體與配給版本。三語對 Retry-After 取較長等待，關閉重試提供明確選項。無自動跨版本重送。
6. 原生 SDK 使用 API Key。獨立標準 A2A Client 保留對外直連能力。呼叫 Corgi 仍由 Gateway 逐次驗證預指定配給，無隱式註冊。

## CLI 行為草案

以 Go SDK 實作 manifest validate、plan、register、status 及 agent list、status、wait。預設從工作目錄讀 corgi.yaml，提供明確檔案選項。文字供人閱讀，JSON 給自動化，診斷送 stderr。建議結束碼 0 成功、2 設定錯誤、3 身分或授權失敗、4 待處理或等待逾時、5 被拒或撤銷、6 暫時傳輸失敗。register 成功建立申請與 wait 等到可用為不同條件。CR0 凍結各子命令輸出及測試樣本。
