# A2A 1.0 與消費端 MCP

[English](../docs/en/contracts/a2a.md) | 繁體中文

透過[探索 API](openapi-v1.json)列出有權使用的 Agent 與 Group。目錄支援 `If-None-Match`，收到 304 時沿用同一身分、專案與分頁的快取。取得 `cardUrl` 後保留部署前綴與正式 Project ID，[驗證 Agent Card 的 JWS](#驗證名片簽章)，依 `supportedInterfaces` 選用介面。名片和操作使用 `Authorization: Bearer <access_token>`。

## 介面與任務

以下路徑相對於 `/v1/projects/{projectId}/agents/{alias}`。

| 操作 | 路徑 |
| --- | --- |
| 已簽章的 Agent Card | `GET /.well-known/agent-card.json` |
| 依權限取得 Extended Card | `GET /http/v1/card` |
| 傳送訊息與 SSE 串流 | `POST /http/v1/message:send`、`POST /http/v1/message:stream` |
| 查詢與列表 | `GET /http/v1/tasks/{taskId}`、`GET /http/v1/tasks` |
| 取消與訂閱 | `POST /http/v1/tasks/{taskId}:cancel`、`POST /http/v1/tasks/{taskId}:subscribe` |
| 推播設定 | `POST`、`GET`、`DELETE` 共用 `/http/v1/tasks/{taskId}/pushNotificationConfigs` |
| JSON-RPC 2.0 | `POST /a2a`，使用 `application/json` |

```http
POST /v1/projects/project1/agents/summary/http/v1/message:send HTTP/1.1
Host: gateway.example.invalid
Authorization: Bearer <access_token>
A2A-Version: 1.0
A2A-Extensions: https://corgi.internal/ext/receipt/v1, https://corgi.internal/ext/resources/v1, https://corgi.internal/ext/usage/v1
Content-Type: application/a2a+json

{"message":{"messageId":"notes-first","role":"ROLE_USER","parts":[{"data":{"text":"合成筆記"}}]},"configuration":{"returnImmediately":true}}
```

現行 [Gateway](../internal/dataplane/a2a/task.go) 要求 ROLE_USER、非空 messageId 及單一 data 區塊。串流沿用相同本文，改送 `message:stream` 並帶 `Accept: text/event-stream`。參見[三語 SDK 串流與逾時](../docs/guides/consumer-integration.md#三語-sdk-串流)。

取得 `task.id` 後，沿用原身分、專案與別名查詢 `status.state`。串流中斷時先查詢，尚未終止才重新訂閱。收到 `TASK_STATE_INPUT_REQUIRED` 時，沿用 `taskId`、`contextId`，以新的 `messageId` 補件。完成後從 `artifacts[].parts[]` 讀取成果。

## 按訊息鍵查件

`https://corgi.internal/ext/recovery/v1` 是既有 HTTP+JSON ListTasks 的選用擴充。僅當目前呼叫者可讀、發布目標確定全部採本地 Outbound 且支援依鍵查件，才在已簽章的 Agent Card 宣告此能力。別名暫停時名片不提供，查件仍可使用，見[暫停時的查件](#暫停時的查件)。

```json
{"uri":"https://corgi.internal/ext/recovery/v1","params":{"lookupByMessageId":true,"retention":"taskLifetime"}}
```

送件回覆遺失且尚未取得 taskId 時，傳入原 messageId 的 UTF-8 位元組，以無填充 base64url 編碼。以下 `bW0tMQ` 對應 `mm-1`。本操作限定單一查件，不得附加篩選、排序或分頁參數。沿用原身分、租戶、Project 和 Alias。

```http
GET /v1/projects/project1/agents/summary/http/v1/tasks?pageSize=1 HTTP/1.1
A2A-Version: 1.0
A2A-Extensions: https://corgi.internal/ext/recovery/v1
Corgi-Message-Id: bW0tMQ
```

成功回應必須在 A2A-Extensions 回顯 URI。檢查 Corgi-Lookup 和 JSON 的 tasks，兩者須同時成立。

| Corgi-Lookup | tasks | 處理 |
|---|---|---|
| found | 一筆有 ID 的任務摘要 | 用該 ID 查件、驗證成果或續訂 |
| unknown | 空陣列 | 保留待確認，按上限退避對帳。刪除、尚未提交或未曾受理均可能查無 |

名片未宣告、缺少回顯、結果矛盾或權限變動時不可採用回應。無論何種失敗，均不得把一般任務列表的第一筆當作原任務。已知 ID 時直接使用標準 GetTask 與 SubscribeToTask，不依賴本擴充。

### 暫停時的查件

呼叫者仍有 `read` 權限時，下列狀態都能以原訊息鍵查回已受理的任務，首次送件與補件的鍵皆適用：成員停用、群組停用、成員憑證撤銷、發布目標停用，或已發布新版本。是否為本地 Outbound 依任務建立時的發布版本判斷，與成員目前是否停用無關。執行於 Direct 的任務不會記錄訊息鍵，無法查回：目標不是本地 Outbound 時拒絕，群組中的 Direct 成員停用後則回 `unknown`。

| 情況 | 結果 |
|---|---|
| 查到任務 | `found` |
| 沒查到，目標仍能解析（包含目錄顯示 `paused`）且為本地 Outbound | `unknown` 與空陣列 |
| 沒查到，目標已不能解析，例如發布目標停用 | 與其他操作相同的錯誤 |

只有查件放寬。暫停的別名仍不提供名片，也不接受新訊息或補件。憑證撤銷、失去 `read` 權限，或換成其他 Client、Tenant、Project 時，都查不到任務。

此時無法從名片確認支援查件。送件前先驗證名片並記下是否宣告此能力，對帳時才直接查件。三語 SDK 以 `RecoverTask`（Go）或 `recoverTask`（Java、Node.js）執行，不讀取也不驗證名片。

### 訊息鍵的範圍

同一 Workspace、Project、Client、Tenant 內的首次送件與補件共用鍵空間。兩次操作應各有自己的鍵。同鍵須維持動作、別名、傳入的 contextId、目標 taskId 和資料內容相同，重複補件不重啟任務，內容衝突以 idempotency_conflict 識別。鍵隨任務刪除。遠端轉送不在此保證範圍內。

本地首次送件先檢查授權與速率，再由操作鍵決定是否建立任務。只有新任務檢查併發名額，並在同一交易內寫入操作鍵與任務。額滿拒絕時兩者一併回滾。相同操作的重播仍適用速率限制。

## 選用的 A2A Extensions

Agent Card 在 `capabilities.extensions` 宣告支援項目。消費端在 `A2A-Extensions` 請求標頭列出需要的 URI，可單選或同時啟用。以下為名片片段。

```json
{
  "capabilities": {
    "extensions": [
      {"uri": "https://corgi.internal/ext/receipt/v1", "required": false},
      {"uri": "https://corgi.internal/ext/resources/v1", "required": false},
      {"uri": "https://corgi.internal/ext/usage/v1", "required": false}
    ]
  }
}
```

回傳資料以完整 URI 作為 Task 的 `metadata` 鍵。以下為欄位示意，簽章與摘要使用佔位值。

```json
{
  "metadata": {
    "https://corgi.internal/ext/receipt/v1": {
      "receiptId": "receipt1",
      "taskId": "task1",
      "attemptId": "attempt1",
      "agentId": "node1",
      "outputSha256": "<sha256>",
      "issuedAt": "2026-12-01T08:00:00Z",
      "jws": "<compact-jws>"
    },
    "https://corgi.internal/ext/resources/v1": {
      "skills": [{"resourceId": "res_2", "slug": "summary", "revision": 3, "sha256": "<sha256>", "confirmed": true}],
      "harnesses": [{"resourceId": "res_1", "slug": "format", "revision": 7, "sha256": "<sha256>", "confirmed": false}]
    },
    "https://corgi.internal/ext/usage/v1": {
      "attemptId": "attempt1",
      "modelProfile": "model-a",
      "inputTokens": 1200,
      "outputTokens": 0,
      "estimatedCost": "0.0125",
      "currency": "USD"
    }
  }
}
```

- **執行回條**。消費端從受信任的 Gateway 取得 `GET /v1/.well-known/jwks.json`，以 `kid` 選擇公鑰，離線驗證 JWS。核對簽署內容、任務識別碼與實際輸出摘要。缺少回條或驗證失敗時，不得標記為已驗證。
- **任務資源紀錄**。列出最近一次執行交給 Agent 的 Skill 與 Harness 固定版本。`confirmed` 為 true 代表執行端取得全文，自行計算的摘要與紀錄相同，並聲明用於該次執行。false 代表執行端沒有回報，不影響任務結果。紀錄不含內容，也沒有離線簽章。資源日後發布新版時，紀錄不變。
- **任務用量**。最近一次執行由 Agent 自行回報的模型、Token 數與估計費用。詳見[任務用量](#任務用量-usagev1)。

### 任務用量 usage/v1

用量由 Agent 自行回報。Gateway 只檢查格式並記入帳本，不驗證數字是否正確，也不在執行回條的簽章範圍內。請勿當作帳單或不可否認的證據。

- `estimatedCost` 是十進位字串，與 `currency` 一起提供。以十進位型別計算，避免轉成浮點數。
- `modelProfile`、`inputTokens`、`outputTokens` 沒有回報時省略，回報 0 時顯示 0。
- 沒有紀錄時整個鍵省略，這不代表免費。原因包含 Agent 沒有回報、回報格式無效、寫入帳本失敗，或任務不是 `TASK_STATE_COMPLETED`。失敗、取消與拒絕的任務不記錄用量。
- 只看最近一次執行。它沒有紀錄時，不會改用較早一次的用量。委派出去的子任務各自記錄，不會加總到父任務。
- 帳本與完成狀態在同一次交易寫入。讀到完成狀態時，用量已經確定。寫入帳本失敗不影響任務完成。
- 送件、查件、列表、串流的完成事件與重新訂閱回傳相同內容，HTTP+JSON 與 JSON-RPC 皆同。按訊息鍵查件只協商 `recovery/v1`，取得任務 ID 後再查件即可讀取用量。
- 啟用後，這個鍵只會是帳本的紀錄。上游在串流事件中夾帶的同名資料會先移除。沒有列出這個 URI 時，回應與先前相同。

## 驗證名片簽章

Gateway 以 [a2a-go](https://github.com/a2aproject/a2a-go) v2.9.0 的 `a2acrypto` 簽署 Agent Card，格式為 JWS detached。驗證步驟如下。

1. 從受信任的 Gateway 取得 `GET /v1/.well-known/jwks.json`，並保存名片回應的原始位元組。
2. 移除名片頂層的 `signatures`，其餘內容依 [RFC 8785](https://www.rfc-editor.org/rfc/rfc8785)（JCS）轉為正規形式。物件鍵依 UTF-16 碼元排序。數字以 binary64 計算，因此絕對值超過 2^53 的整數可能與相鄰的整數得到相同的簽章內容，名片請勿以這類整數表示重要資訊。
3. 逐一檢查 `signatures[]`。`protected` 解碼後須有 `alg` 為 `EdDSA` 與非空的 `kid`，並以 `kid` 從步驟 1 的公鑰中選出 OKP／Ed25519 公鑰。待驗內容為 `protected` + `.` + 正規形式的 base64url（無填充）。任一簽章有效即通過。

三語 SDK 以 `VerifyCard`（Go）、`Card.verify`（Java）與 `verifyCard`（Node.js）執行步驟 2 與 3，規則一致。

- 忽略 `jku`，不會依名片內容下載公鑰。`protected` 含有 `crit` 或 `b64` 時，該簽章無效。
- 下列名片一律視為未通過：無效的 UTF-8、位元組順序記號（BOM）、孤立的代理字元、任何一層有重複鍵、超出 binary64 範圍的數字、JSON 之後還有其他內容，或公鑰集合為空。

## 送給執行端的資源 resource-mount/v1

Agent 發布版本掛有 Skill 或 Harness 時，Gateway 在送出的 A2A Message `metadata` 以 `https://corgi.internal/ext/resource-mount/v1` 為鍵帶入全文。首次送件、補件、重派與委派都會帶入。Outbound 節點從 `a2a.request` 的 `message.metadata` 讀取。Direct Agent 須在 Agent Card 的 `capabilities.extensions` 宣告這個 URI，才能設定掛載。

```json
{
  "resources": [{
    "kind": "harness", "resourceId": "res_1", "revision": 7, "slug": "format", "name": "輸出格式",
    "sha256": "<text 的 SHA-256>", "contentFormat": "text/plain", "text": "<全文>", "requiredTools": []
  }]
}
```

- 陣列順序就是讀取順序。`kind` 為 `harness` 或 `skill`。`requiredTools` 列出內容需要的工具名稱，由執行端自行核對。
- 一個 Agent 版本最多 16 份，全文合計最多 262,144 位元組。沒有掛載時不帶這個鍵。
- 使用前以 UTF-8 位元組計算 `text` 的 SHA-256 並與 `sha256` 比對。不符時回報任務失敗，不要使用內容。
- 執行端以同一個鍵回報已載入的版本。Outbound 放在事件的 `metadata`，Direct 放在 Task、Message 或串流事件的 `metadata`：`{"loaded": [{"resourceId": "res_1", "revision": 7, "sha256": "<自行計算的值>"}]}`。
- 回報為選用，可分多次送出。只有與該次執行紀錄相符的項目會標記為已確認，其餘忽略。執行結束後的回報無效。
- 回傳的 Task、Message 與成果若含有這個鍵，Gateway 會移除後才交給消費端。

## 離線驗證執行回條

1. 查詢完成的任務時帶 `A2A-Extensions: https://corgi.internal/ext/receipt/v1`，保存 Task metadata 中該 URI 的值、預期 taskId、可信的 JWKS 和成果原始位元組。
2. [排程器](../internal/scheduler/receipt.go)以 PostgreSQL jsonb 正規化後的值產生 canonical JSON，遞迴排序物件鍵、保留陣列順序並移除多餘空白。數字如 `1e3` 可能變成 `1000`。驗證時從 HTTP 回應擷取 `artifacts[].parts[].data` 值本身的 UTF-8 位元組，排除外層欄位與換行。保留原始跳脫和大整數精度，勿使用 finish 本文或將 SDK 解析結果重新序列化。三語 SDK 的 `GetTaskRaw`／`getTaskRaw` 回傳原始回應，`OutputData`（Go）、`Receipt.outputData`（Java）或 `outputData`（Node.js）取出每個 `data` 的原始內容。
3. 離線傳入 `(receipt, jwks, taskId, output)`，分別呼叫 [Go](../sdks/go/README.zh-TW.md) 的 `corgi.VerifyReceipt`、[Java](../sdks/java/README.zh-TW.md) 的 `Receipt.verifyReceipt` 或 [Node.js](../sdks/node/README.zh-TW.md) 的 `verifyReceipt`。只有回傳 true 才代表 Ed25519 簽章、簽署欄位、任務 ID 和 outputSha256 全部符合。

## 成果下載與 MCP

大型成果沿用 Gateway 提供的 `GET /artifacts/download?project=...&task=...&artifact=...&part=...&expires=...&sig=...`。確認同源、部署前綴及正式專案 ID 後，以原主體的 Bearer 下載，保留簽章參數。

MCP 用戶端連至 `/v1/projects/{projectId}/mcp`（Streamable HTTP），使用 `tools/list` 探索工具與輸入輸出結構，再以 `tools/call` 呼叫。雙方協商支援 MCP Tasks 後才使用非同步任務。消費端提供工具時可公開標準 MCP Server，或使用上述 A2A 補件流程。不得將消費端憑證轉送上游。

## Outbound 停止查證 stop/v1

最小反例為 Worker 領件後保持程序與本機槽位，取消成功並查回 TASK_STATE_CANCELED，程序仍可回應。即使程序退出，槽位仍可能鎖住。排程器 finished_at、Redis 容量、取消回應與 ACK 均不能證明實際回收。

Gateway 盡力將 operation=cancel 送往原工作階段。可信 Outbound 監督程序須保存領件識別碼，確認程序退出後透過已認證 WS 或長輪詢回報，確認本機槽位已釋放可再取得後，再送相同資料加 releasedAtMs。時間為 UTC Unix 毫秒，第二次可合併兩項觀測。重送相同觀測安全，衝突不得覆寫。

```json
{"frameType":"execution.stop","correlationId":"a","payload":{"projectId":"consumer","taskId":"t","attemptId":"a","stoppedAtMs":1790000000000,"releasedAtMs":1790000000100}}
```

GetTask 和依 messageId 查回的 Task.metadata["https://corgi.internal/ext/stop/v1"] 由 Gateway 提供 taskId、attemptId、agentId（已認證 Agent）、canceledAtMs，收到可信回報才增加 stoppedAtMs、releasedAtMs。僅對取消時仍有唯一一次執行的本地 Outbound 任務提供。查無、拒權、非取消終態、識別不符、缺時間、順序錯誤或多次嘗試一律待確認。信任邊界為受信 Gateway 連線及受管節點對其程序與槽位的觀測，無離線簽章。Direct、遠端及未實作回報的節點無法確認。消費端另核對外部副作用與子任務。

每次寫入 execution.stop 均重新核對本次連線的原憑證、節點身分與啟用範圍。撤銷、輪替或到期後，舊 WebSocket 即使仍連線也不能新增或補齊觀測。既有證據保留，缺項仍待確認。同一節點可用有效憑證重新連線、註冊並重送原始觀測。

### Outbound 領件與取消補送

受管宿主在啟動工作前，透過派工的連線送出領件。correlationId 使用獨立請求識別碼。範例中的 version 取自 a2a.request。

```json
{"frameType":"execution.claim","correlationId":"c","payload":{"projectId":"consumer","taskId":"t","attemptId":"a","version":2}}
```

Gateway 依原派工、登入節點、專案、版本與有效租約核對，將首次領件時間寫入 outbound.dispatch。取得對應 taskId、attemptId 及 status=claimed 的 ACK 才能執行。單次嘗試的 GetTask 與 messageId 查回在 metadata 的 `https://corgi.internal/ext/claim/v1` 提供 taskId、attemptId、agentId、claimedAtMs。此紀錄證明受管宿主已領件，無法證明模型已啟動。派工投遞 ACK、進度及 stop 都不會建立領件。

取消沿用 a2a.request 的 cancel。register 和 heartbeat 的 ACK 可附 cancellations 陣列，每筆為 projectId、taskId、attemptId，供相同節點重連或漏收後補查。重複通知須冪等處理。已領件的容量跨連線保留，取消、逾時、退出單項回報與心跳都不能歸還。原代次的 execution.stop 含有效退出與本地釋放時間後，Gateway 才歸還一次。收到 release_pending 時重送原值。未支援停止回報的節點取消後需要人工對帳。

execution.stop 的 recorded ACK 會回傳 taskId、attemptId 與本次提交的 stoppedAtMs。若本次有附 releasedAtMs，ACK 也會回傳該值。監督模式逐欄核對，避免同一個 correlationId 的舊 ACK 被當成第二階段成功。
