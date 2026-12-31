# Corgi Node.js SDK

[English](README.md) | 繁體中文

Node.js 20+，原生 ESM，無外部依賴。執行 `npm test`，用 `npm pack` 打包。

範例的 messageId 由呼叫端為每個新操作產生並先保存。已知 task.id 時直接查件。只有已確認支援冪等的本地首次派工，才可在任務保留期間沿用原鍵與相同內容重送。異內容衝突應停止重試。詳見[首次送件與重送](../../docs/guides/consumer-integration.md#首次送件與重送)。

本地重播仍檢查授權與速率，取回原任務不占第二個併發名額。遇到 429 時，等待 `error.retryAfter`（秒） 後再查原鍵。

```js
import { Client, ProblemDetail, verifyReceipt, receiptURI } from '@whippet/corgi-sdk'

const client = new Client('https://gateway.example.invalid/gw', token)
const page = await client.listAgents('demo')
const agent = await client.getAgent('demo', 'summary')
const { task } = await client.sendMessage(agent, {
  message: { messageId: messageId, role: 'ROLE_USER', parts: [{ data: { text: '整理筆記' } }] }
})
```

除串流外，HTTP 方法回傳 Promise，失敗時可用 `error instanceof ProblemDetail` 判斷 HTTP 錯誤。

## 探索與 A2A 1.0

Gateway URL 保留部署前綴，省略 /v1。預設請求逾時 30 秒，不跟隨重新導向、不自動重試。呼叫端管理 Bearer 權杖。HTTP 錯誤保留 RFC 9457 的 type、title、status、detail、instance 與原始 JSON，type 預設為 about:blank，status 取自 HTTP 回應。`code` 是原因代碼，`params` 是說明用到的值，兩者都可能沒有。

- `listAgents(projectIdOrSlug, etag[, cursor])` 回傳 data、etag、notModified。首次省略條件值（Go 傳空字串，Java 傳 null）。304 沒有資料，沿用同一身分、專案與分頁的快取。下一頁使用 nextCursor。
- `getAgent(projectIdOrSlug, alias)` 取得目標的 alias、狀態、各介面網址與輸入格式。`agent.resources` 列出它使用的 Skill 與 Harness 版本。呼叫端依[名片驗證](#名片驗證)核對 Agent Card 簽章，並確認支援 HTTP+JSON 介面。輔助方法依 Gateway 固定名片路徑檢查來源、部署前綴及別名，保留正式專案 ID。
- `sendMessage(agent, body)` 接受完整 A2A 請求。取得 task.id 後呼叫 `getTask(agent, id)` 或 `cancelTask(agent, id)`。預設要求 receipt/v1、resources/v1 與 usage/v1，不自動輪詢。
- `usedResources(task)` 從 Task 讀取最近一次執行使用的 Skill 與 Harness 版本、內容摘要，以及 Agent 是否回報載入。沒有紀錄時回傳 `null`。沒有回報載入不代表任務失敗。
- `reportedUsage(task)` 從 Task 讀取最近一次執行的模型、Token 數與估計費用。數字由 Agent 自行回報，Gateway 不驗證，也不在回條的簽章範圍內。沒有回報的 Token 數為 `undefined`，與回報 0 不同。`estimatedCost` 是十進位字串。沒有紀錄、缺少費用或幣別，或 Token 數為負數或非整數時回傳 `null`，不代表免費。詳見[讀取任務用量](../../docs/guides/consumer-integration.md#讀取任務用量)。
- 透過 `fetchJWKS()` 從可信 Gateway 取得公鑰。以 `receiptURI` 為鍵從 Task 的 metadata 取出回條，呼叫 `verifyReceipt(receipt, jwks, taskId, output)`。JSON 成果的 output 取 HTTP 回應中 `artifacts[].parts[].data` 值本身的原始 UTF-8 位元組。Gateway 已排序物件鍵並移除多餘空白，重新序列化可能改變摘要，請用[原始位元組](#成果原始位元組)方法取得。只有回傳 true 才代表 Ed25519 簽章、回條欄位、任務與 SHA-256 皆相符。

## 名片驗證

預設不驗簽，未簽章的名片仍可使用。建立 Client 時指定選項 `cardKeys` 後，`getCard`、`supportsRecovery` 與 `getTaskByMessageId` 會先驗證當次取得的名片。

- 驗證失敗時回報 `UnverifiedCardError`，不會當成「不支援」，也不會送出查件請求。沒有任何公鑰的集合會讓所有名片失敗。`undefined`（預設）維持原行為。
- `client.getCard(agent)` 回傳名片原文（字串）。`verifyCard(raw, keys)` 以它離線驗證，回傳布林值。
- 公鑰取自可信的 Gateway，例如 `fetchJWKS`，並由呼叫端保存與更新。SDK 忽略名片中的 `jku`，也不會自行下載公鑰。Gateway 輪替金鑰後，請更新公鑰再重試。

支援的簽章格式與拒絕條件見[驗證名片簽章](../../contracts/a2a.md#驗證名片簽章)。

## 成果原始位元組

`sendMessageRaw`、`getTaskRaw`、`cancelTaskRaw` 送出的請求與原方法相同，回傳未經解析的回應（字串）。串流改用 `streamMessageRaw` 與 `subscribeToTaskRaw`，逐一產生事件的 JSON 字串。內容不是有效的 UTF-8 JSON 時報錯。原方法的回傳型別不變，超過 2^53 的整數會失去精度，驗證回條時請用這組方法。

`outputData(raw)` 從 Task、`{"task": …}` 或 `{"artifactUpdate": …}` 依序取出各個 `artifacts[].parts[].data` 的原始內容，可直接用來驗證回條。沒有 `data` 時回傳空清單，內容不是 JSON 物件時報錯。

```js
const keys = await client.fetchJWKS()
const raw = await client.getTaskRaw(agent, taskId)
const receipt = JSON.parse(raw).metadata[receiptURI]
const output = outputData(raw).find(data => verifyReceipt(receipt, keys, taskId, data))
if (output === undefined) throw new Error('unverified output')
```

一張回條只涵蓋一個 `data` 值，範例因此找出相符的那一份。只採用通過驗證的內容。

## A2A SSE 串流

`body` 使用上方傳送訊息的完整請求格式。SDK 以 `POST /v1/message:stream` 呼叫 Agent 的 HTTP 端點，自動帶入 Bearer 權杖、A2A 1.0、receipt/v1、resources/v1 與 usage/v1。每個事件的多行 `data` 以換行合併後解析為 JSON，略過心跳與 `event` 欄位。

第三個參數可指定 `timeoutMs`（預設 30000，涵蓋整段串流）及相容原生 Fetch API 的 `fetch`（預設 `globalThis.fetch`）。自訂函式需遵守 signal 和手動重新導向設定。開始迭代時才送出請求，非 2xx 拋出 `ProblemDetail`。提早 `break` 會取消讀取。

```js
const client = new Client(base, token, { timeoutMs: 300000, fetch: globalThis.fetch })
for await (const event of client.streamMessage(agent, body)) {
  console.log(event)
}
```

## 相容性

v1 之後的版本可能增加回應欄位與列舉值。SDK 會略過不認得的欄位，應用程式遇到不認得的 `kind` 或 `status` 時也不要中止。

## 子專案與授權

使用 Workspace API Key。p 為母案 ID 或 Slug，id 為子案正式 ID。

建立子案後，建立時使用的 API Key 可立即用回傳的子案 ID 探索及呼叫母案已核准、啟用的目標。受管任務沿用發布來源的節點資格，任務與回條仍歸子案。其他 Key 不會自動取得子案權限。子案不能再建立子案。

- `listSubprojects(p, filters)` 使用 一般物件 指定 externalProjectId、status、limit（預設 50，上限 100）與 cursor。
- `createSubproject(p, externalProjectId, name, key)` 的 key 是必填 Idempotency-Key，重送同一請求時沿用。
- `createSubproject` 每次呼叫最多送出一次。請求送出後連線中斷時以 `TypeError` 拒絕，此時結果未知。確認方式是以同一個 key 再呼叫一次，或先用 `listSubprojects` 依 externalProjectId 查回。Node.js 內建的 fetch 不會在斷線後重送 POST。自訂的 `fetch` 也應維持這項行為。
- `getSubproject(p, id)` 讀取現況。用 `updateSubproject(p, id, name, revision)` 更名，或用 `archiveSubproject(p, id, reason, revision)` 永久封存。若收到 409，先重讀狀態與版號。

管理端另用 `revokeAllClientKeys(base, session, workspace, client, reason)`。session 是具名管理員的 gateway_admin_session 值，client 是 Access Client ID。這會撤銷該工作區內此 Client 所有譜系的 API Key，成功回 204，沒有回應內容。子案封存不會呼叫這項操作。

## A2A recovery v1

- `client.supportsRecovery(agent)` 讀取 Gateway 同來源的 Agent Card，檢查 `capabilities.extensions[]` 是否宣告 `https://corgi.internal/ext/recovery/v1`，且 params 的 `lookupByMessageId` 為 true、`retention` 為 `taskLifetime`。只有可證實為本地 outbound 的 Agent 才應宣告。預設只檢查宣告。要一併驗簽，請啟用[名片驗證](#名片驗證)。
- `client.getTaskByMessageId(agent, messageId)` 每次先查名片，未支援即報錯。傳入原始 messageId，SDK 以 UTF-8 無填充 base64url 寫入 `Corgi-Message-Id`，帶上擴充 URI 呼叫 `GET /v1/tasks?pageSize=1`。回應須在 `A2A-Extensions` 回顯 URI，且 `Corgi-Lookup` 為 found 搭配一筆 Task，或 unknown 搭配空陣列。前者回傳 Task，後者回傳 `null`。缺欄或不一致會報錯。查無、已刪除或結果未知都無法證明未受理，請勿自動重送。
- `client.recoverTask(agent, messageId)` 用於別名可能已暫停的對帳。它不讀取名片，直接送出相同的查件請求，並以相同規則核對回應。沒有回顯擴充時回報錯誤，`unknown` 回傳 `null`。請只對送件前已驗證名片並確認支援 recovery/v1 的 Agent 使用。它不驗證名片，指定 `cardKeys` 也一樣。適用狀態見[暫停時的查件](../../contracts/a2a.md#暫停時的查件)。
- 已知 Task ID 時，直接用 `client.subscribeToTask(agent, id)` 送出 `POST /v1/tasks/{id}:subscribe` 與空物件 `{}`，不查名片能力。串流格式與傳送訊息的 SSE 相同。前兩個方法回傳 Promise。Client 選項可傳 timeoutMs 與 signal，使用 for await...of 讀取事件，提前 break 可結束串流。

### 取消後查證

以 `confirmedStop(task, taskId, attemptId, agentId)` 核對可信 Gateway 查回的 Task 和預期執行識別碼。僅取消成功或缺任一觀測時回傳 false，保留待確認。詳見 [stop/v1](../../contracts/a2a.md#outbound-停止查證-stopv1)。

受管 Outbound 的查件結果可從 metadata 讀取 `https://corgi.internal/ext/claim/v1`。預期執行識別碼須來自獨立領件紀錄，禁止從 stop/v1 反填。參閱[取消後查證退出與釋放](../../docs/guides/consumer-integration.md#取消後查證退出與釋放)。

## 授權

採用 [Apache License 2.0](LICENSE)，著作權聲明見 [NOTICE](NOTICE)。
