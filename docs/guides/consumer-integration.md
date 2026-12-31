# 從 REST 探索到標準呼叫

[English](../en/guides/consumer-integration.md) | 繁體中文

三語 SDK 遵守 [v1 相容承諾](../adr/0021-freeze-v1-contract-at-rc1.md#sdk-版本與相容承諾)。Go 模組獨立編號，從 v0.1.0 起保留既有公開介面與行為。

先請管理員[建立專案與發布目標](new-project.md)。後端從秘密管理工具取得 `CORGI_TOKEN`（Workspace API Key），勿交給瀏覽器。[上游 Agent](upstream-agent-integration.md)（Outbound 或 Direct）執行任務時會收到最新一次送出的輸入；Outbound Attempt 預設租約 180 秒，消費端 SDK 不需傳入 `leaseSeconds`。

管理台核發的金鑰須同時符合 Access Client 與金鑰的專案授權。探索需要 `discover`，呼叫需要 `invoke`，指定目標時只能存取雙方均允許的發布別名。若憑證遭拒，請先確認金鑰是否暫停、過期或撤銷，再核對專案、動作與目標。三語 SDK 的 Bearer 呼叫方式不變。

子專案的建立權由母專案政策決定，未設定時沿用 `GATEWAY_SUBPROJECT_CREATORS`。每個母專案預設最多 100 個未封存子案。收到 403 時請核對建立權、子案授權及 API Key 範圍，收到 409 時請核對數量上限、識別碼和版本。詳見[子案授權](subproject-consumer.md)。

以下環境變數供四份範例共用，請換成測試環境的值。

```sh
export CORGI_URL=https://gateway.example.invalid/gw
export CORGI_PROJECT=prj_00000000-0000-4000-8000-000000000001
export CORGI_ALIAS=notes
```

## 1. 以 Bearer 憑證探索

```sh
curl -i -H "Authorization: Bearer $CORGI_TOKEN" \
  "$CORGI_URL/v1/projects/$CORGI_PROJECT/agents"
curl -fsS -H "Authorization: Bearer $CORGI_TOKEN" \
  "$CORGI_URL/v1/projects/$CORGI_PROJECT/agents/$CORGI_ALIAS"
```

建立子案後，建立時使用的 API Key 可立即用回傳的子案 ID 探索及呼叫母案已核准、啟用的目標。其他 Key 不會自動取得子案權限。子案不能再建立子案。任務執行依發布來源核對 Upstream Agent 資格，任務與收據歸屬子案。探索回傳的 `kind` 以 `managed` 代表 Outbound Agent，`remote` 代表直連 Agent，`group` 代表群組。

單一別名的探索網址不加尾斜線，成功時直接回 200 JSON。子案的可用狀態會計入已核准、啟用且可見的母案發布目標，同名時優先採用子案發布。全部可用時為 `AVAILABLE`，沒有設定時為 `PENDING_CONFIGURATION`。

清單回傳 `items`，下次可將 ETag 原值送入 `If-None-Match`。304 沿用同一身分、專案與查詢的快取。更換金鑰或租戶時清除快取。探索接受 ID 或 slug，後續沿用回傳網址中的正式 ID 與部署前綴。只選 `status=available` 的目標。`paused` 表示目標暫停服務，例如成員停用，或直連 Agent 改了連線位址而新版本尚未核准。依 `businessContractSchema` 準備輸入。`resources` 列出目標使用的 Skill 與 Harness 版本，不含內容。略過不認得的欄位與列舉值，v1 之後的版本可能增加這些項目。探索成功後，每次執行仍須通過授權。

## AI Agent 用 A2A 或 MCP

### A2A v1.0

使用 [Go](../../sdks/go/README.zh-TW.md)、[Node.js](../../sdks/node/README.zh-TW.md) 或 [Java](../../sdks/java/README.zh-TW.md) 的薄層 Client。基底網址結尾省略 /v1。已知 alias 時可直接 GetAgent，再 SendMessage。SDK 驗證 cardUrl 的來源及路徑。Agent Card 簽章預設不檢查，可依[驗證名片與成果](#驗證名片與成果)啟用。應用程式負責確認支援介面。[三語範例](../../examples/consumer-a2a/README.zh-TW.md)展示 SDK 呼叫方式。現行 Gateway 支援標準 A2A `text`、`file` 與 `data` Parts（結構化資料可使用下方 `data` 本文）。

自行使用 HTTP 時，確認探索網址屬於信任的 Gateway 後，向 `{a2aHttpUrl}/v1/message:send` 送出 POST。帶 Bearer、`A2A-Version: 1.0` 和 `Content-Type: application/a2a+json`。每個新訊息使用唯一 messageId。

```json
{"message":{"messageId":"example-001","role":"ROLE_USER","parts":[{"data":{"text":"整理筆記"}}]}}
```

回應若為 Task，保存 `task.id` 與 contextId。以 GET 查詢 `{a2aHttpUrl}/v1/tasks/{taskId}`，需要取消時 POST 至該網址加上 `:cancel`。串流改用 `/v1/message:stream`（SSE），JSON-RPC 用探索提供的 `a2aJsonRpcUrl`。收到任務識別碼只代表能追蹤該任務，須檢查終態及成果。

選用 Extension 時核對 Card 宣告，在 `A2A-Extensions` 指定 URI，從 Task metadata 讀取資料。

- `https://corgi.internal/ext/receipt/v1` 為 SDK 預設請求的執行回條。從可信 Gateway 的 `GET /v1/.well-known/jwks.json` 取得公鑰，離線驗證 JWS、任務 ID 與原始輸出位元組的 SHA-256。JSON 成果取 `artifacts[].parts[].data` 值本身的 UTF-8 位元組，保留原始跳脫與數字格式。Gateway 會遞迴排序物件鍵並移除多餘空白，驗簽時不要重新序列化。
- `https://corgi.internal/ext/resources/v1` 記錄最近一次執行交給 Agent 的 Skill 和 Harness 版本，每筆含 `resourceId`、`slug`、`revision`、`sha256` 與 `confirmed`。`confirmed` 為 false 只代表 Agent 沒有回報載入，不影響任務結果。SDK 預設請求這項紀錄，以 Go 的 `UsedResources`、Node.js 的 `usedResources` 或 Java 的 `Resources.used` 讀取。
- `https://corgi.internal/ext/usage/v1` 是 Agent 自行回報的模型、Token 數與估計費用，SDK 預設請求。見[讀取任務用量](#讀取任務用量)。

### 驗證名片與成果

先從可信的 Gateway 取得公鑰並保存。兩項驗證都在本機執行，不會依名片或回條的內容下載公鑰。

| 目的 | Go | Java | Node.js |
| --- | --- | --- | --- |
| 取得公鑰 | `FetchJWKS` | `fetchJWKS` | `fetchJWKS` |
| 名片未通過驗證就停止 | `client.CardKeys = &keys` | `client.withCardKeys(keys)` | `new Client(base, token, { cardKeys: keys })` |
| 驗證失敗的錯誤 | `ErrUnverifiedCard` | `UnverifiedCardException` | `UnverifiedCardError` |
| 取得名片原文並自行驗證 | `GetCard`、`VerifyCard` | `getCard`、`Card.verify` | `getCard`、`verifyCard` |
| 取得成果的原始回應 | `SendMessageRaw`、`GetTaskRaw`、`CancelTaskRaw` | `sendMessageRaw`、`getTaskRaw`、`cancelTaskRaw` | 同 Java |
| 取得串流事件的原始內容 | `stream.NextRaw()` | `stream.nextRaw()` | `streamMessageRaw`、`subscribeToTaskRaw` |
| 取出每個 `data` 的原始內容 | `OutputData` | `Receipt.outputData` | `outputData` |

啟用名片驗證後，取得名片、預檢查件能力與依訊息鍵查件都會先驗證當次取得的名片。失敗時回報上表的錯誤，不會送出查件請求。沒有啟用時，行為與原本相同。

驗證回條時，將 `data` 的原始內容直接傳給 `VerifyReceipt`／`verifyReceipt`。`GetTask` 等原方法會解析 JSON，數字可能改變（例如 `9007199254740993`、`1.00`），不適合用來驗證。格式與拒絕條件見[名片簽章](../../contracts/a2a.md#驗證名片簽章)與[執行回條](../../contracts/a2a.md#離線驗證執行回條)。

### 讀取任務用量

任務完成後，以下列方法讀取最近一次執行的用量。送件、查件與串流的 Task 都能傳入。串流的完成事件若為 `statusUpdate`，傳入該物件。

| SDK | 方法 | 沒有回報的 Token 數 | 沒有可讀的紀錄 |
| --- | --- | --- | --- |
| Go | `corgi.ReportedUsage(task)` | `nil` | `nil` |
| Java | `Usage.reported(task)` | `null` | `null` |
| Node.js | `reportedUsage(task)` | `undefined` | `null` |

- 數字由 Agent 自行回報，Gateway 不驗證，也不在回條的簽章範圍內。適合估算與對帳，不適合作為請款依據。
- 0 是 Agent 回報的 0，與沒有回報不同。沒有紀錄也不代表免費，請當成未知處理。
- `estimatedCost` 是十進位字串，以 `big.Rat`、`BigDecimal` 等十進位型別計算，並依 `currency` 分開加總。
- 失敗、取消與拒絕的任務沒有用量。委派出去的子任務也不會加總到父任務。
- Go 與 Node.js 解析 JSON 後以雙精度浮點數表示數字，Token 數超過 2^53−1 時視為沒有可讀的紀錄。

欄位與完整規則見[任務用量](../../contracts/a2a.md#任務用量-usagev1)。

### 三語 SDK 串流

將上面的完整請求作為 `body`，以探索取得的 `agent` 呼叫。三語 SDK 對 `{a2aHttpUrl}/v1/message:stream` 送出 POST，帶 Bearer、A2A 1.0、receipt/v1、resources/v1 和 usage/v1，接收 `text/event-stream`。每筆 SSE 的多行 data 以換行合併後解析為 JSON，略過心跳。

| SDK | 自訂 HTTP 與逾時（預設 30 秒） | 讀取與釋放 |
| --- | --- | --- |
| [Go](../../sdks/go/README.zh-TW.md) | 首次請求前設定 `client.HTTPClient` 和 `client.Timeout`。複製用戶端後覆寫逾時，涵蓋整段串流，設為 0 可交由 context 控制 | `client.StreamMessage(ctx, agent, body)` 成功後 `defer stream.Close()`，呼叫 `Next()` 至 `io.EOF` |
| [Java](../../sdks/java/README.zh-TW.md) | `new Client(base, token, httpClient, Duration.ofMinutes(5))`。HttpClient 須禁止重新導向，正值 Duration 套用到 HttpRequest，串流開始後沒有逐筆讀取逾時保證 | 用 try-with-resources 走訪 `client.streamMessage(agent, body)` 回傳的 EventStream |
| [Node.js](../../sdks/node/README.zh-TW.md) | `new Client(base, token, { fetch: globalThis.fetch, timeoutMs: 300000 })`。逾時涵蓋整段串流，自訂 fetch 須遵守 signal 與手動重新導向 | `for await (const event of client.streamMessage(agent, body))` 開始迭代才送件，break 會取消讀取 |

非 2xx 以各語言的 ProblemDetail 回報。中斷時若已取得任務 ID，先查詢狀態。串流結束並不保證任務成功，完成後再依[回條驗證步驟](../../contracts/a2a.md#離線驗證執行回條)核對 canonical JSON。

### MCP Streamable HTTP

使用探索回傳的專案 `mcpUrl`。AI Agent 先執行 `tools/list`，核對工具名稱和 inputSchema，再執行 `tools/call`。處理 JSON 或 SSE 回應，分別檢查 JSON-RPC error 與結果 isError。[可執行範例](../../examples/consumer-mcp/README.zh-TW.md)預設只列工具。

## 錯誤與重試

[控制面](../../contracts/openapi-v1.json)以 application/problem+json 回報 RFC 9457 錯誤。記錄 status、type、instance。type 目前是 `about:blank`，之後可能提供更明確的 URI。避免記錄憑證及敏感輸入。400 的 detail 會指出不符規格的欄位。需要依原因處理或自行翻譯時使用 code 與 params，不要比對 detail 的文字。code 的意義不變，清單與原文見契約 ProblemDetail 的 `x-messages`。之後會新增代碼，部分錯誤沒有代碼，兩種情況都改用 status 與 detail。401 檢查憑證，403／404 核對授權與發布範圍，409 重新讀取版本或核對冪等鍵。429 依 Retry-After 退避，SDK 的 ProblemDetail 以 `RetryAfter`（Go）或 `retryAfter`（Node.js、Java）提供這個值。三語 SDK 預設每次請求 30 秒，不跟隨重新導向、不自動重試。逾時後若已有 taskId，先查任務，避免重複送件。

建立子專案的呼叫最多送出一次。送出後連線中斷會回報錯誤，此時子專案可能已建立。以同一個 `Idempotency-Key` 再呼叫一次，或先依 externalProjectId 查回。Go SDK 先前會在重用的連線中斷時自動重送，現在與 Java、Node.js 一致，由呼叫端決定。請求尚未送出時，SDK 仍會改用其他連線。

## 首次送件與重送

每個新操作使用獨立的 messageId，先持久保存，再送出單一 data Part。範例中的固定值只供示意。對已確認採用本地排程的首次送件，Gateway 在 Workspace、Project、Client、Tenant 內以 messageId 去重。每次仍須通過授權、路由及速率檢查。任務保留期間，別名、傳入的 contextId 與輸入相同時沿用原任務，不重複保留費用或喚醒。改變內容會回 A2A 無效參數，錯誤詳情的 reason 是 idempotency_conflict，請停止重試並檢查操作鍵。

本地首次派工每次請求仍須通過授權及速率檢查。收到回應前斷線時，先查原鍵。即使專案已滿，同鍵同內容可取回原任務，異內容仍回報 `idempotency_conflict`。只有新任務需要取得併發名額。遇到 429 請遵守 `Retry-After`，保留原鍵，勿另開操作。直接轉送上游的任務依上游契約處理。

已知任務 ID 時以查件為先。本地補件沿用 taskId 和 contextId，使用新操作鍵。相同補件可憑原鍵辨識，不會再派工。此保證未涵蓋遠端轉送、已刪除任務或不明路由。受理結果不明且無法證明上述條件時保留待確認狀態，不可另發新鍵補送。三語 SDK 不會自動重試。

## 遺失回應與重新訂閱

| 目的 | Go | Java、Node.js |
|---|---|---|
| 預檢查件能力 | SupportsRecovery | supportsRecovery |
| 只有訊息鍵 | GetTaskByMessageID | getTaskByMessageId |
| 只有訊息鍵，別名可能已暫停 | RecoverTask | recoverTask |
| 已知任務編號 | GetTask、SubscribeToTask | getTask、subscribeToTask |

呼叫參數及錯誤處理見 [Go](../../sdks/go/README.zh-TW.md#a2a-recovery-v1)、[Java](../../sdks/java/README.zh-TW.md#a2a-recovery-v1)、[Node.js](../../sdks/node/README.zh-TW.md#a2a-recovery-v1) 與[可執行範例](../../examples/consumer-a2a/README.zh-TW.md)。查件時 SDK 自行讀取名片檢查宣告，毋須每次先呼叫 SupportsRecovery。名片簽章預設不檢查，啟用方式見[驗證名片與成果](#驗證名片與成果)。

別名暫停時不提供名片，GetTaskByMessageID 會因此失敗。對帳程序改用 RecoverTask，它直接查件，以回應的回顯與內容確認結果。使用前須在送件時已驗證名片，並確認宣告 recovery/v1。RecoverTask 不驗證名片，設定名片公鑰也一樣。Gateway 沒有回顯擴充時回報錯誤，不會當成查無。適用狀態見[暫停時的查件](../../contracts/a2a.md#暫停時的查件)。

查件結果為 nil 或 null 時保留待確認。[按訊息鍵查件](../../contracts/a2a.md#按訊息鍵查件)只傳回摘要，不能取代最終成果驗簽。斷線後先查原任務，尚未終止才開新訂閱。每個訂閱都應有取消與逾時，終止後關閉串流。成果下載遇儲存錯誤時重查原任務，不重送 Agent 請求。

## 單件上游的派工識別

[上游 MCP 工具](upstream-agent-integration.md)改用當次 attemptId 核對所有回報。下游仍以 messageId 送件、taskId 查件。消費端不得在業務輸入中指定派工身分。Go、Java、Node.js 消費端 SDK 的探索、送件與查件介面不變。

### 取消後查證退出與釋放

保留原始 taskId，以 GetTask 查回。若取消回應遺失，也可用支援復原的原 messageId 查回。從可信 Gateway 回傳的 [stop/v1](../../contracts/a2a.md#outbound-停止查證-stopv1) 保存 attemptId、agentId 與取消時間，對照既有執行紀錄。三語 SDK 的判定函式只接受取消終態、三個識別碼吻合，且取消、程序退出、槽位釋放時間依序成立且不在未來的 Task。原有呼叫與逾時預設不變。缺證、時鐘偏差、查詢錯誤或判定為 false 時保留待確認，禁止重派。重新查詢或人工對帳，勿自行補值。

對受管 Outbound，先從 GetTask 或 messageId 查回的 `metadata["https://corgi.internal/ext/claim/v1"]` 讀取 Gateway 領件紀錄。核對原站、任務與執行節點，獨立保存 taskId、attemptId、agentId 及 claimedAtMs，再以三語 SDK 既有停止判定函式核對 stop/v1。不得從待驗 stop 反填預期代次。缺少領件、多次嘗試、領件晚於取消或未能確認釋放時，保留待查。
