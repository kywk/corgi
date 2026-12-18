# Corgi Node.js SDK

[取得與 Gateway 同版的 SDK](../../docs/guides/subproject-consumer.md) · [子案範例](../../examples/subproject/node/README.md) · [HTTP 契約](../../contracts/http-v1.md)。子案由母案繼承需求，無須另行註冊 Manifest。

[消費端註冊目標契約](../../docs/requirements/consumer-registration/sdk.md)與[心跳時間線](../../docs/requirements/consumer-registration/heartbeat.md)供開發驗證。支援離線驗證、握手、註冊及 CR3 原生固定配給送件。需要支援[原生訊息契約](../../docs/requirements/consumer-registration/interfaces.md)的 Gateway。長生命週期連線需要支援 Snapshot 的 Gateway。

適用於 Node.js 20 以上的服務端。套件同時提供 ESM、CommonJS 和 TypeScript 宣告。開發時在本目錄執行 `npm ci` 和 `npm test`。若從原始碼安裝，先執行 `npm run build`。測試會讀取儲存庫的 `integration/testdata/consumer-registration/` 並啟動本機 HTTP 測試伺服器。

## 離線驗證 Manifest 1.0

`Corgi.validate(input: ManifestInput): Manifest` 同步讀取本機檔案或 `ManifestDocument`，不需 Key、端點或連線。執行 `npm run build` 後可跑 [範例](examples/validate.mjs) 和共用向量。

```sh
node examples/validate.mjs ../../integration/testdata/consumer-registration/first.yaml
node examples/validate.mjs
node --test test/consumer-registration.test.mjs test/manifest.test.mjs test/exports.test.cjs
```

```js
import { Corgi } from "@whippet/corgi-sdk";

const local = Corgi.validate({
  manifest: {
    manifestVersion: "1.0", project: "accounting", namespace: "erp",
    skills: [{ name: "check", file: "check.md" }],
    agents: [{ name: "review", requiredSkills: ["erp.check"] }],
  },
  resourceRoot: "./skills",
});
const projectRequest = local.handshake(); // 單一 ProjectRequest 的 JSON 字串
const registration = local.register(local.resources); // 假設握手回覆全部缺件
```

- 可直接傳入路徑、`{ path, resourceRoot }` 或不含 file 的物件。JSON 檔使用 `.json`，其餘以 YAML 1.2 單文件解析。檔案模式的 file 相對於 Manifest 目錄，預設限制在該目錄內。程式化 file 必須指定 resourceRoot。只讓可信任的使用者寫入資源目錄。
- [Manifest 規則](../../docs/requirements/consumer-registration/manifest.md)限制 100 個 Agent、200 個 Skill、50 個 Harness，單篇正文 32 KiB，原檔、展開後與正規化完整內容各 2 MiB。Agent 預設 required。版本條件及外部參照保留給 Gateway 解析與驗權。只放文字需求，勿夾帶程式、機密或私人端點，離線檢查無法辨識所有自由文字中的敏感資料。
- 回傳 cr-json-1 的 canonical、manifestHash、agents 各項 requirementHash 和 resources 各項 contentHash。handshake 預設 manifest，亦可選 hybrid。register 只接受符合索引的 missing 陣列，只為缺件附上正文與行為。兩者只產生 JSON，請勿記錄補送內容。若數字可能超過 JS 有效精度，請直接提供檔案並保留回傳字串，避免自行 JSON.parse 後再序列化。
- 失敗同步拋出 `ManifestError`，繼承 `CorgiApiError`，category 為 ConfigurationError，retryable 為 false。檢查 code 和 message，修正設定後重新驗證。

## 比對、申請與連線

從環境注入 Workspace API Key 和端點。執行 [註冊範例](examples/registration.mjs) 時，預設只比對，明確加上 `--register` 才申請。

```sh
node examples/registration.mjs ./corgi.yaml
node examples/registration.mjs ./corgi.yaml --register
```

```js
import { Corgi } from "@whippet/corgi-sdk";

const options = {
  endpoint: process.env.CORGI_ENDPOINT,
  apiKey: process.env.CORGI_API_KEY,
  manifest: "./corgi.yaml",
};
const plan = await Corgi.plan(options, AbortSignal.timeout(15000));
for (const project of plan.projects) {
  console.log(project.id, project.missing.map(resource => resource.name));
}
for (const error of plan.errors) console.warn(error.index, error.code, error.traceId);

// 以註冊專用 Key 明確送出，會重新比對。
const result = await Corgi.register(options);
for (const project of result.projects) {
  console.log(project.registration?.registrationId);
  for (const item of project.registration?.items ?? []) console.log(item.name, item.status);
}
```

- `plan(options, signal?)` 只執行握手。每個 Project 各送一次 `POST /v1/handshake`，使用 protocolVersion 1.0、能力協商和單項物件陣列。SDK 設定可用 `projects: ["demo-a"]`，HTTP 不接受字串陣列。結果保留 workspace、apiKey、projects、errors，index 對應本機清單。每個成功項目含正式 id、可為 null 的 slug、accessClient、permissions、agents、missing 和 revision。
- `register(options, signal?)` 比對後以正式 ID 呼叫 `POST /v1/projects/{projectId}/registrations`。重用原 project、manifestHash、完整需求及索引，只替有效且獲授權的 missing 附上正文與行為。新建 201 或沿用 200 時，查看各 Project 的 registration、items 和逐項 errors。待審不代表可以執行。兩個方法都不建立背景工作。
- `connect(options)` 先同步驗證全部本地設定，再回傳長生命週期 Client 並行握手。預設 `registration: "auto"`，有權且有缺件或未指派的新需求時自動申請。已有待審或拒絕結果的需求不會單獨觸發重送。`"verify-only"` 只比對，直接呼叫 register 會在連線前拒絕並回 ConfigurationError。
- 有 Manifest 預設 `source: "manifest"`，只精查宣告的需求。只指定 Project 時預設 `"discover"`。`"hybrid"` 合併宣告與探索，同名異版回 version_conflict。discover 與 hybrid 都需要 discover 權限。沒有探索權時，不會輪詢別名或嘗試列舉其他需求。

```js
const client = Corgi.connect({
  endpoint: process.env.CORGI_ENDPOINT,
  apiKey: process.env.CORGI_API_KEY,
  projects: [
    { manifest: "./corgi.yaml", registration: "verify-only" },
    { ref: "demo-b", source: "discover" },
  ],
});
const project = client.project("accounting");
const agent = project.agent("invoice-reader");
const off = client.on("agentStatusChanged", ({ name, reason }) => console.log(name, reason));
// 服務執行中可隨時讀本機狀態
export function progress() {
  return { project: project.status(), agent: agent.status() };
}
export async function shutdown() {
  off();
  await client.close();
}
```

CommonJS 可用 `const { Corgi } = require("@whippet/corgi-sdk")`。單專案可直接 `client.agent(name)`，多專案必須明選。ID 與 Slug 解析為同一專案時共用狀態。Project 的 status().project 保存最新伺服器投影，status().receipt 保存補送結果。Agent 的 status() 保留名稱、required、requirementHash、配給版本、registration、item 及原因。未回傳的宣告仍可按名稱取得，預設 unassigned。

## 心跳與四維狀態

每個正式 Project 共用一個排程。設定 `profile` 可選 standard（預設 10 秒）、realtime（5 秒）或 background（30 秒）。每次抖動 ±10%，單次最長 5 秒，失敗從 5 秒倍增至 60 秒，另遵守伺服器最短間隔與 Retry-After。Client、Project、Agent 的 `refresh(signal?)` 共用進行中的同步，取消只停止該呼叫端等待。未達伺服器間隔時回 rate_limited。

- discover 以 GET 和 ETag 查詢，304 不延長任何證據。Manifest 有需求時用 POST 精查，hybrid 另含探索。純資源清單以唯讀握手更新。選填 appName、appVersion。預設以程序隨機 UUID 回報觀測，設 `instanceId: false` 可停用。
- `status().connection` 顯示 Initializing、Connected、Degraded、Disconnected、Unauthorized 或 Closed。Agent 的 enabled、isOnline()、isAvailable()、isReady() 分別代表啟用、在線、可送件與可立即執行。info()、capabilities() 回傳本地副本。快照上限 90 秒，在線上限 30 秒，提前過期轉 unknown。離線或未知時只允許伺服器明示可排隊且可收件的需求。可設 `requireOnline: true` 收緊限制。
- Client 的 on 支援 connectionChanged、projectStatusChanged、agentStatusChanged、registrationChanged、bindingChanged。Agent 可訂閱 online、offline、available、unavailable、statusChanged。事件含 previous、current、reason、revision、observedAt（毫秒）。取消訂閱請呼叫 on 回傳的函式。回呼應保持簡短。

## 更新 Manifest

[生命週期範例](examples/lifecycle.mjs)用 verify-only 觀察狀態，可按 Ctrl+C 取消等待。第三個參數可省略。設定端點和 API Key 後執行下列指令。

```sh
node examples/lifecycle.mjs ./corgi.yaml invoice-reader ./next.yaml
```

```js
const diff = await project.reloadManifest("./next.yaml", "when-approved", AbortSignal.timeout(15000));
console.log(diff.added, diff.removed, diff.changed, diff.pending);
const { activeRevision, desiredRevision, pendingApproval } = agent.info();
```

- 單專案也能用 client.reloadManifest。只在明確呼叫時讀取檔案。先驗證同一 Project 和 Access Client，沿用註冊策略。驗證失敗保留原設定。diff 提供 previousHash、manifestHash 和按需求摘要比對的名稱清單。只有相依正文變更時也要比較整體摘要。
- 預設 when-approved 在新版待審時沿用仍有效的舊配給及原摘要，核准啟用後逐項切換。等待判定以實際使用的版本為準。若只接受新版，指定 immediate，握手期間即停止新送件。新程序只依當次宣告比對。
- 同名 v1 使用中、v2 待審時，`agent.info()` 會顯示 `activeRevision: 1`、`desiredRevision: 2`、`pendingApproval: true`。心跳先查 v2，再查 v1，兩份 Manifest 共用 Project 排程，每輪只查一份。手動 `refresh()` 也依此順序進行。
- 只有 v1 的有效回應能更新 v1 的證據。若續期失敗，在線證據到期後只允許明示可排隊的送件，狀態到期或收到撤銷時立即阻擋 v1 新件與補件。v2 核准啟用後，新件才改用 v2。既有任務的補件仍固定原版，須有有效證據。心跳恢復或換版都不會自動重送業務請求。

## 固定配給送件、串流與續行

使用 Manifest 的邏輯名稱選取 Agent。先設定環境變數 `CORGI_ENDPOINT` 和 `CORGI_API_KEY`，依實際輸入契約調整[送件範例](examples/messages.mjs)。範例使用 verify-only。以下命令各建立一個新任務，請擇一執行。模式 `stream-cancel` 會在收到第一筆事件後查詢並要求取消，需具備 read 和 cancel 權限。

```sh
node examples/messages.mjs ./corgi.yaml invoice-reader send
node examples/messages.mjs ./corgi.yaml invoice-reader stream
node examples/messages.mjs ./corgi.yaml invoice-reader stream-cancel
```

Project 連線成功後，SDK 逐項檢查握手的 enabled、available、bindingId、bindingRevision 和 invoke 授權。未指派、待審、撤銷或缺版時不送件，其他有效配給仍可用。申請回條和發布別名都不能授予執行權。Client、Project 的等待只計必要需求，Agent 可以單獨等待。可排隊時 `waitUntilAvailable({ timeout, signal })` 可先成功，`waitUntilReady` 還要求 ready。逾時回 false，取消等待回 AbortError。逾時後可從 Project 的 status().unavailable 或 notReady 查詢未達標的必要項目。

```js
// agent 取自上方 client.project(...).agent(...)，須於 close() 前呼叫。
if (await agent.waitUntilAvailable({ timeout: 15000 })) {
  const { task } = await agent.send({ invoice: "範例發票" });
  if (task.status === "input_required") {
    const reply = await agent.resumeInput(task.taskId, task.contextId, { currency: "TWD" });
    console.log(reply.task.status);
  }
}
```

- `send(input, { messageId?, signal? })` 和 `sendMessage({ input, messageId?, contextId?, taskId? }, { signal? })` 呼叫正式 Project ID 下的 `POST messages:send`。輸入為文字或 JSON 物件。SDK 固定握手的名稱和配給版本，已宣告需求另帶 manifestHash。省略 messageId 時產生 UUID。回傳 `SendMessageResponse` 的 task 是原生 `NativeTask`，含 taskId、contextId、字串 status 和選填 output。
- `streamMessage({ input }, { signal? })` 呼叫 `POST messages:stream`。以 `for await (const event of ...)` 讀取每筆 `StreamEvent` 的 event.task。`sendAndWait` 讀到串流結束，回傳最後一筆 Task，可傳 timeoutMs。兩種訊息方法也接受 `SendMessageRequest` 中單一使用者 text 或 data part，不接受 A2A 專屬設定。
- 一般專案的 `agent.getTask(taskId, { signal })` 用 GET 查詢 `/v1/projects/{project}/requirements/{name}/tasks/{taskId}`。`agent.cancelTask(taskId, { signal })` 對同一路徑加上 `:cancel`，以 POST 送出 `{}`，不自動重試。兩者可省略選項。重連後沿用原 Key、專案、受理時的需求名及任務 ID，不需重新送件或查發布別名。
- 兩者直接回傳 `Task`，以 `id`、`contextId` 和 `status.state` 讀取結果。狀態沿用原生字串，`cancelling` 表示取消中，已結案則回原狀態。停止串流不會取消任務。失敗時可從 `CorgiApiError` 取得 code 和 traceId。
- 續行需 resume 權限。使用同一 Client、Project 和 Agent，沿用原 taskId、contextId 和配給版本，新補件使用新 messageId。串流續行可直接傳 `{ input, taskId, contextId }`。SDK 在記憶體保留非終態任務的配給，未知任務、跨 Agent 或對話不符回 version_mismatch。重新連線後不會用新配給猜測原任務的版本。
- 一般專案的 `send`、`sendMessage` 和 `resumeInput` 遇暫時網路錯誤或可重試的 HTTP 429、502–504，初次送出後預設最多再試 3 次。每次沿用同一主體、專案、messageId、Context、taskId、完整輸入、配給 ID 與版本，由 Gateway 重新驗權。若結果仍未知，請保留原識別碼和完整請求，勿另建新工作。
- 在 `Corgi.connect` 設 `retryPolicy: { maxRetries: 0 }` 可關閉送件及一般讀取重試，與控制請求的 `maxAttempts` 分開。預設從 200 毫秒倍增退避並加入抖動，上限 5 秒。實際等待取退避、標頭 `Retry-After` 與正文 `error.retryAfter`（秒）三者最長值。
- 取消、關閉 Client、衝突、撤銷、換版或心跳都不會觸發重送。串流與 `sendAndWait` 不自動重試。收到 `version_mismatch` 或 `resource_revoked` 會停用該配給的本機送件狀態，不改走別名或其他版本。既有任務查詢、訂閱、取消和下載仍由 Gateway 驗權。

### 錯誤、重試與關閉

獨立 plan 與 register 每次預設逾時 `timeoutMs=5000`，最多 `maxAttempts=3` 次，設 1 關閉重試。暫時網路錯誤、429 和 502–504 依 `backoffMs=5000` 倍增，最長 `maxBackoffMs=60000`，與 Retry-After 及回應 retryAfter 取較長時間。重試固定身分、路徑和內容。取消會停止網路請求與後續重試，已受理申請仍保留。

`CorgiApiError` 提供 category、code、message、reasons、actionRequired、traceId、retryable 與 retryAfter（秒）。檢查 HTTP 200 中的 errors 及逐項狀態。背景錯誤見 Project 的 status().error。共用 Key 過期或收到 401 時清除所有專案投影，換 Key 後重新連線。close() 取消背景作業、等待與訂閱，可重複呼叫。請勿記錄請求正文或憑證。

## 獨立標準 A2A

對接其他 A2A 1.0 HTTP+JSON 服務可使用獨立 Client。外部 A2A 的回應和事件型別分別以 `A2ASendMessageResponse`、`A2AStreamEvent` 匯出。此入口沒有 Corgi 握手、專案目錄或狀態排程。支援 StaticTokenProvider、OAuthClientCredentialsProvider 與單次 token 或 tokenProvider。

```js
import { A2AClient, StaticTokenProvider } from "@whippet/corgi-sdk";

const portable = new A2AClient({
  tokenProvider: new StaticTokenProvider(process.env.ACCESS_TOKEN),
});
const direct = portable.fromHttpBaseUrl("https://a2a.example.invalid/summary/http");
const discovered = portable.fromCardUrl(
  "https://a2a.example.invalid/summary/.well-known/agent-card.json",
);
await discovered.discoverCard();
```

所有入口預設要求 HTTPS，拒絕 URL 內嵌帳密與自動重新導向。只有本機測試才開啟 `allowInsecureHttp`。名片的 HTTP 介面須與名片同源。

## Workspace 管理

### Access Client 與憑證

`listAccessClients(workspace)` 回傳 `{ items, revision }`。每筆包含 accessClient、name、enabled 和與 Key 同型別的 grants。要修改既有身分，請從清單明選 ID，使用最新 revision 完整送出設定。收到 409 時重新讀取並核對差異。

```js
// admin 為已登入的 CorgiAdminClient
const { items, revision } = await admin.listAccessClients(workspace);
const selected = items.find(item => item.accessClient === process.env.ACCESS_CLIENT_ID);
if (!selected) throw new Error("找不到指定的 Access Client");
const { accessClient, name, enabled, grants } = selected;
const updated = await admin.putAccessClient(workspace, accessClient, {
  name, enabled, grants, revision,
});
const issued = await admin.createKey(workspace, {
  name: "reader", environment: "non_prod", owner: "demo", owningTeam: "team",
  accessClient: updated.accessClient, grants, revision: updated.revision,
});
// 將 issued.token 交給機密儲存服務
```

新建 Key、正式申請 `createKeyRequest` 與 OAuth `putConsumer` 省略 accessClient 時建立獨立身分，明選才共用。可從 issued.key、getKey 明細、申請與 OAuth 設定的選填 accessClient 核對結果。三個註冊動作 `requestAgent`、`registerSkill`、`registerHarness` 分別用於申請 Agent、登錄 Skill 與 Harness。現行握手接受 accessClient 與這些動作，探索和送件仍分別需要 discover、invoke。

### Key 與專案管理

僅有 `settings.read` 時，Key 清單回傳[遮罩摘要](../../contracts/http-v1.md#管理清單的唯讀欄位)。若 `!("lineageId" in key)`，僅顯示名稱、狀態與可見專案。不可將列 ID 當成譜系或用空的動作與目標覆寫授權。

管理腳本獨立匯入 `@whippet/corgi-sdk/admin`，使用管理者身分。支援 LDAP、管理 Token 登入、Session Cookie、Origin 與 Bearer。消費端登錄仍由 `listConsumers`、`getConsumer`、`putConsumer` 依 Workspace 與正式 Project ID 操作。

```js
import { CorgiAdminClient } from "@whippet/corgi-sdk/admin";

const admin = new CorgiAdminClient({
  baseUrl: process.env.CORGI_ENDPOINT,
  origin: process.env.ADMIN_ORIGIN,
});
await admin.loginWithLdap(process.env.ADMIN_USER, process.env.ADMIN_PASS);
try {
  const workspace = process.env.WORKSPACE_ID;
  const projectId = process.env.PROJECT_ID;
  const { revision } = await admin.listKeys(workspace);
  const issued = await admin.createKey(workspace, {
    name: "demo", environment: "non_prod", owner: "demo", owningTeam: "team",
    revision, grants: [
      { projectId, enabled: true, actions: ["discover", "invoke"],
        targets: ["summary"], createSubproject: false },
    ],
  });
  // issued.token 只顯示一次，交由宿主安全保存，不寫入日誌
  const current = await admin.getPublicationAvailability(workspace, projectId, "summary");
  await admin.setPublicationAvailability(workspace, projectId, "summary", {
    enabled: false, revision: current.revision,
  });
} finally {
  await admin.logout();
}
```

- Key 路徑為 Workspace 下的 `/api-keys`。明細與動作用 lineage，提供 getKey、updateKey、rotateKey、suspendKey、resumeKey、revokeKey。更新省略 grants 則維持原設定，提供時整份替換，拒絕重複 Project。`updateKey` 傳 `grants: []` 撤回全部專案授權，`null` 無效。新核發須啟用至少一個 active 專案。
- 正式環境使用同一 Workspace 的 `/key-requests`。由申請人 createKeyRequest，覆核者 listKeyRequests 後 approveKeyRequest 或 rejectKeyRequest。
- 正式領取由具 `key.issue` 的原申請人使用核准單 ID 呼叫 `POST /key-requests/{request_id}/issue`，帶最新 Workspace `revision`。例如 `const issued = await requester.issueKeyRequest(workspace, approved.id, { revision });`，將 `issued.token` 直接存入機密儲存服務，勿記錄明文。成功回 201，非申請人回 404，重複領取回 409。回應遺失時先查申請狀態，勿自動重送。
- 待交接的 Key 由具 `key.issue` 的接手人以自己的身分呼叫 `POST /api-keys/{lineage}/claim`，帶最新 Workspace `revision`。例如 `const key = await successor.claimKey(workspace, lineage, { revision, owningTeam: "ops" });`，核對 `key.owner`。省略 `owningTeam`會保留原團隊。成功回 200，僅回傳更新後的 Key，不含 token。
- 專案使用 getProjectAvailability 與 setProjectAvailability。Agent 和 Group 使用上述 Publication 方法。Key 與開關寫入須提供目前 revision，收到 409 時重新查詢差異再決定是否更新。

Corgi 模式只接受同源、同部署前綴的 `/artifacts/download`，且查詢字串必須含唯一的 `project`，值為目前專案正式 ID。將 Gateway 提供的簽章網址原樣傳入，勿自行組合或替換參數。

## 子專案建立與查詢

母案可用正式 ID 或 Slug。所有操作沿用母案 Workspace API Key，需有 `discover`。建立另需管理員對來源 Access Client 和母案開權，預設關閉。母案握手的 `parentProjectId` 仍為 `null`，`permissions.createSubproject` 可為 `true`。Gateway 會逐次驗權。以下操作不啟動子案握手、心跳或送件。

```js
import { randomUUID } from "node:crypto";
import { Corgi } from "@whippet/corgi-sdk";

const client = Corgi.connect({
  endpoint: process.env.CORGI_ENDPOINT, apiKey: process.env.CORGI_API_KEY,
  ref: process.env.CORGI_PARENT,
});
try {
  const parent = client.project();
  const input = { externalProjectId: "WS-001", name: "結帳流程測試" };
  const options = { idempotencyKey: randomUUID() };
  const created = await parent.createSubproject(input, options);
  const found = await parent.subproject(input.externalProjectId);
  const detail = await parent.getSubproject(created.id);
  const page = await parent.listSubprojects({ status: "PENDING_CONFIGURATION", limit: 50 });
} finally {
  await client.close();
}
```

- 建立僅收外部 ID 和名稱。外部 ID 在同一母案下唯一，區分大小寫，限 1–128 個英數字、底線、連字號或點，允許 `.` 和 `..`。名稱可用中文，最多 256 UTF-8 位元組。新建（201）和重送（200）都回傳摘要，新案為 `PENDING_CONFIGURATION`。
- 省略 `idempotencyKey` 時每次呼叫產生 UUID。暫時網路錯誤、讀取成功本文時斷線、429 或 502–504 預設最多再試 3 次，沿用原鍵和本文，遵守 `Retry-After`。可用 `retryPolicy.maxRetries: 0` 關閉重試。跨程序重送請保存原鍵和本文。結果未知時，先用原外部 ID 查詢。
- `subproject(externalProjectId)` 精確查詢，無可見項目回傳 `undefined`。`listSubprojects` 可帶 `externalProjectId`、`status`、`limit`（預設 50，最多 100）與 `cursor`，末頁 `nextCursor` 為 `null`。翻頁時保留篩選條件。`getSubproject` 只收子案正式 ID，回傳摘要及可見的 `agents`，未配給原因為 `agent_not_configured`。四個方法都可在第二個參數傳入 `signal`。
- `CorgiApiError` 保留 `statusCode`、`code`、`retryable`、`retryAfterSeconds` 和請求中已知的 `externalProjectId`。400、401、403、404、409 不重試。詳情的錯母案、無權與不存在同回 404 `project_inaccessible`。409 的 `idempotency_conflict` 請核對原請求，`external_project_id_conflict` 請查現名，`subproject_limit_exceeded` 請聯絡管理員。

### 同一把 Key 開啟多個子案

`parent.subprojectRef(externalProjectId)` 只取得參照。首次開啟、查狀態、刷新、送件或操作任務時，以 `{ subproject: { parent, externalProjectId }, source: "discover" }` 握手，核對母案正式 ID 與來源 Access Client。子案的 `parentProjectId` 是字串，`createSubproject` 固定為 false。已知正式 ID 也可用 `ref` 直接探索。子案不接受 Manifest 或需求寫入。

以下程式放在上述 `client.close()` 前，兩個外部 ID 須已存在。服務重啟時可以直接選案。

```js
const children = ["WS-001", "WS-002"].map(id => parent.subprojectRef(id));
try {
  for (const child of children) {
    const detail = await child.status();
    if (!detail.agents.some(a => a.name === "writer" && a.available)) continue;
    try {
      const { task } = await child.invoke("writer", { input: { note_id: "welcome" } });
      console.log(task.taskId);
    } catch (error) {
      if (error.code !== "agent_not_configured") throw error;
      console.warn(error.externalProjectId, error.agentName, error.code);
    }
  }
} finally {
  await Promise.all(children.map(child => child.close()));
}
```

- `status()` 讀取子案詳情，回傳 `configured`、`available`、`total`、逐項原因及六態之一，依序為 `ARCHIVED`、`SUSPENDED`、`AVAILABLE`、`PARTIALLY_AVAILABLE`、`PENDING_CONFIGURATION`、`UNAVAILABLE`。部分可用時仍須逐項確認。
- 送件依握手與心跳的配給版本和證據期限判斷。管理員調整後可用 `await child.refresh()` 立即更新。預設每 10 秒以正式 ID 發出 GET availability，並行更新共用請求，304 不延長證據。每個方法可傳 `{ signal }`，取消單次等待不影響其他參照。
- `invoke(name, request, options?)` 需要 `invoke` 權限，回傳與 `sendMessage` 相同的 `{ task }`。子案送件不自動重試，也不回退到母案。未配給時 `CorgiApiError` 含 `code="agent_not_configured"`、`externalProjectId`、`agentName` 和 `retryable=false`。本機阻擋時 `statusCode=0`，Gateway 拒絕時保留 HTTP 409。401 會清除同 Key 全部專案的快照。
- 同一 Client 的參照共用正式子案排程，最後一個參照 `close()` 時停止。直接透過 `connect` 或 `projects.open` 開啟的專案會保留到 `client.close()`。關閉不會刪除伺服器配置。

### 批查、更名與封存

批查一次接受 1–100 個外部 ID。結果依輸入順序保留重複項，從 0 編號。不可見與不存在都只有同形的 `project_inaccessible` 錯誤列。只做子案治理時可設 `deferHandshake: true`，讓母案也不自動握手。預設仍在連線時握手，明確呼叫 refresh 或開啟參照會開始追蹤。

```js
const client = Corgi.connect({ endpoint, apiKey, ref: "testing", deferHandshake: true });
try {
  const parent = client.project();
  const { results } = await parent.subprojectStatuses(["WS-001", "missing", "WS-001"]);
  const child = results[0].subproject;
  if (child?.permissions.rename) {
    const renamed = await parent.renameSubproject(child.id, { name: "已審核", revision: child.revision });
    // 封存不可逆，先取得業務確認
    if (confirmed && renamed.permissions.archive)
      await parent.archiveSubproject(child.id, { reason: "結案", revision: renamed.revision });
  }
} finally {
  await client.close();
}
```

更名限建立者，兩種權限預設關閉。三個方法最後都可帶 `{ signal }`，不自動重送。遇 409 `revision_conflict` 先重讀確認。封存保留外部 ID。批查或詳情得知封存、失權時清除該案執行快照並停止心跳。子案修訂或更名、封存權變動會使先前觀察到的版本失效，舊查詢遲到時可能收到 `stale_snapshot`。恢復授權後可用參照的 `refresh()` 重新驗權。最後一個參照仍需 `close()`。

### 管理子專案

管理清單的選填欄位 `latestRejection` 只向可調整政策的工作區管理員提供最近一筆仍保留的建立拒絕時間 `at`（UTC）與錯誤碼 `code`。欄位省略時不能推定從未遭拒。

使用 `@whippet/corgi-sdk/admin` 的 `CorgiAdminClient` 和管理員憑證。讀取需 `settings.read`，寫入限有 `project.write` 的工作區管理員。

```js
const overview = await admin.listSubprojects(workspaceId, projectId);
const source = overview.clients.find(c => c.accessClient === accessClient);
if (source) {
  await admin.updateSubprojectPolicy(workspaceId, projectId, {
    revision: overview.revision, limit: 100, accessClient, createSubproject: true,
  });
  await admin.updateSubprojectRateLimit(workspaceId, accessClient, {
    revision: source.revision, rateLimit: 10,
  });
}
```

管理清單不分頁，含 `activeCount`、`pendingCount`、`clients` 和 `subprojects`。母案未封存上限預設 100，可單獨修改，`accessClient` 與 `createSubproject` 必須成對。來源 Client 跨母案、跨 Key 最近 60 秒新增上限預設 10。兩種上限均為正整數，各自修訂從 1 起。兩種 PATCH 都回傳 `{ revision, auditId }`，不自動重送。遇 `revision_conflict` 先重讀確認。

管理端以 `listSubprojectGrants(workspaceId, childId)` 取得 `grants`。呼叫 `subprojectAccessImpact(workspaceId, parentId, accessClient)` 預覽撤回母案存取的影響，逐案查看 `derived`、`independent` 與優先的 `denied`。獨立授權受原 Key 譜系的動作和目標上限約束，不能取得母案清單權。

```js
const flags = { independent: true, denied: false, rename: false, archive: false };
const grant = await admin.createSubprojectGrant(workspaceId, child.id, {
  ...flags, revision: child.revision, sourceWorkspaceId: workspaceId, accessClient, reason: "核准查核",
});
// 查核結束後關閉獨立授權
await admin.updateSubprojectGrant(workspaceId, child.id, grant.grantId, {
  ...flags, independent: false, revision: grant.revision, reason: "結束查核",
});
```

新增授權使用子案修訂並使其加一。更新必填四個旗標和理由，只增加授權修訂。管理端也可用 `renameSubproject(workspaceId, childId, { name, revision })`、`archiveSubproject(workspaceId, childId, { reason, revision })` 取得最新摘要。

### 預覽與套用子案配給

具名的現屬工作區管理員需有 `binding.manage`。以空陣列預覽，可讀取需求、缺件及可選的當地發布版本 `publications`。由管理員選定發布後，使用同一份輸入及預覽雜湊確認。需求名不可重複，最多 100 項，逐項明確指定 `enabled`。首次啟用會啟動待配置子案。

```js
const query = { projectId: child.id, revision: child.revision, bindings: [] };
const choices = await admin.previewSubprojectBindings(workspaceId, query);
const selected = choices.publications.find(p => p.publicationId === selectedPublicationId);
if (selected) {
  const request = { ...query, bindings: [{ name: "writer", enabled: true,
    publicationId: selected.publicationId, publicationRevision: selected.publicationRevision }] };
  const preview = await admin.previewSubprojectBindings(workspaceId, request);
  // 管理員確認預覽內容後才送出
  const result = await admin.applySubprojectBindings(workspaceId,
    { ...request, previewHash: preview.previewHash });
  console.log(result.revision, result.auditId);
}
```

預覽不寫入。套用不自動重送。409 `revision_conflict` 需重新讀取並預覽，`invalid_state` 先處理需求或資源問題。

單案請求與批次每列都可帶 `accessClient`，省略時預設建立者。指定同工作區已獨立授權的來源時，只能看到該來源與建立者核准需求的交集，兩者配給分開。確認時沿用預覽的來源。

批次用 `previewSubprojectBindingsBatch(workspaceId, { items })`。每批 1–100 個不同子案，每列沿用單案輸入並必填 `activate`。填 false 會停用所選配給，填 true 才依各自的 `enabled` 套用。未選配給與手動暫停維持原狀。`activated` 回報目前實際旗標。

```js
const preview = await admin.previewSubprojectBindingsBatch(workspaceId, { items });
// 先逐列檢查錯誤及預覽內容，再由管理員確認
if (confirmed && preview.results.every(row => row.result)) {
  const batch = await admin.applySubprojectBindingsBatch(workspaceId, {
    batchId: preview.batchId,
    items: items.map((item, i) => ({ ...item, previewHash: preview.results[i].result.previewHash })),
  });
  const failed = batch.results.filter(row => row.error);
  // 只對 failed 中的子案重讀修訂、修正問題並重新預覽
}
```

HTTP 200 仍可能部分失敗。依每列的 `index` 和 `projectId` 核對 `result` 或 `error`。成功列修訂加一並附 `auditId`，重送可能回 `revision_conflict`。不可見列回 `project_inaccessible`。

從儲存庫根目錄執行 [範例](../../examples/subproject/node/README.md)。SDK 測試讀取 [建立與握手樣本](../../integration/testdata/subproject/cases.json)、[SP2 共用樣本](../../integration/testdata/subproject/sp2.json)及 [SP3 共用樣本](../../integration/testdata/subproject/sp3.json)。建置預設使用儲存庫的 `contracts/`，跨工作樹驗證可將 `CORGI_CONTRACTS_DIR` 設為含 openapi-v1.json、openapi-consumer-registration.json 及 consumer-manifest.schema.json 的同版契約目錄絕對路徑。

單案配給的 `publications` 只列當地 Agent。受管 Agent 隨發布版本回傳 `providerId` 和 `modelId`，供管理員在核准前核對。Group 不可作為子案配給目標。

### 固定 Agent 任務成功費預算

以具名管理員的登入工作階段讀取母案當月預算，再用讀到的版本設定硬上限。GET 需要 Workspace 的 `cost.read`，母案跨工作區彙總另需該 Workspace 的 `budget.write`。PUT 需要具名人員同時具備 Workspace 的 `cost.read` 與 `budget.write`，原因不可空白，最多 256 字。版本衝突回 409，請重讀並核對變更。

```ts
const subject = { scope: "parent", subject_id: parentId, period: "month", currency: "TWD" } as const;
const current = await admin.getTaskBudget(workspace, subject);
const saved = await admin.putTaskBudget(workspace, {
  ...subject, mode: "hard", limit_minor: "10000",
  expected_version: current.version, reason: "核定母案月額度",
});
```

- `scope` 選 `workspace`、`key`、`parent` 或 `child`，`subject_id` 依序填工作區 ID、來源 Key lineage、母案 ID 或子案 ID。母案池含母案自身，子案只計當地持有期間。只回彙總，明細查 `/v1/admin/costs`。主體 ID 須符合 `^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`。SDK 會在送出前拒絕非法 ID、超過 9223372036854775807 的上限及含空字元的原因。
- UTC 日或月（`day`、`month`）預設查當期，GET 可用 `at`（RFC3339 字串） 查歷史。幣別為三碼大寫英文字母。上限、已結算與預留金額均為最小貨幣單位的十進位字串，不換匯，與模型 micros 預算及遠端計量分開。
- 未設定時 `mode=none`、`limit_minor="0"`、`version=0`。`shadow` 只告警。`hard` 超額時原生 `messages:send` 回 409 `task_budget_exhausted`，缺價或幣別不符回 403 `task_price_unavailable`。A2A 兩者均回 403，由 `details` 的 `reason` 區分。從 `CorgiApiError.code` 讀取錯誤碼，SDK 不重試，也不改變連線或 Agent 啟停狀態。

### 重新開啟子案與查詢任務（SP7）

保留母案、外部 ID、需求名及 taskId。以原主體重新連線後，即使目前不能送新件，也能請 Gateway 依現權查核原任務。使用需求名（例如 writer），不需發布別名或 SDK 記憶體中的配給。見[跨程序範例](../../examples/subproject/node/README.md)。

```js
const child = parent.subprojectRef(externalProjectId);
try {
  const task = await child.getTask("writer", taskId);
  if (task.executionReceipt) {
    await child.verifyReceipt("writer", taskId, task.executionReceipt);
  }
  const { skills } = await child.getTaskResources("writer", taskId);
  // 以核准清單核對 skills 的版本、manifestSha256 和每個 files[].sha256。
} finally {
  await child.close();
}
```

- `getTask` 需 read。`cancelTask("writer", taskId)` 需 cancel，重複取消終態回原狀態，取消中為 cancelling。兩者直接回 NativeTask。沒有 read 時不提供 output 或 executionReceipt。
- `invoke("writer", { input, consumerTools: [{ name: "count", execution: "consumer" }] })` 回 { task }。原生 sendMessage、streamMessage 同樣可宣告，預設省略。遇 input_required 且有 toolCall 時，消費端核准 name、驗證 arguments、依 toolCallId 去重並自行執行及稽核。禁止夾帶秘密，子案無直接核銷與租約。
- 具 resume 權限時用 `child.submitToolResult("writer", taskId, { toolCallId, messageId, status: "completed", output })` 回填並取得 NativeTask。失敗用 failed。完全相同的回填可重送，衝突回 409 tool_result_conflict，未核准回 403 tool_not_allowed。
- 回條與技能證據各自需要 read。verifyReceipt 直接送出整份回條，成功回 true，無效或過期分別回 403 receipt_invalid、410 receipt_expired。採認前還要核對結果 SHA-256 與 resultDigest，缺回條不可推定節點已完成。技能缺證或摘要不符回 409 resource_load_unverified、resource_digest_mismatch。
- 任務方法末參數可傳 { signal }。POST 不自動重送。CorgiApiError 保留 statusCode、code 與 traceId。403 project_inaccessible 或 task_action_denied 表示需檢查授權，404 task_not_found 涵蓋錯案、錯名及非本人任務，409 task_binding_changed 或 task_project_transferred 時停止輪詢，不改送到新目標。

#### 子案串流

`child.streamMessage(name, request, opts?)` 與 `invoke` 共用需求名、配給檢查及工具宣告。第一次迭代時才向正式子案送出 `POST messages:stream`，不自動重送。每個事件的 `task` 都是 NativeTask，依狀態可含 toolCall、output 或 executionReceipt。

```js
const request = { input: "統計筆數", consumerTools: [{ name: "count", execution: "consumer" }] };
for await (const { task } of child.streamMessage("writer", request, { signal })) {
  if (task.status === "input_required" && task.toolCall) {
    // 交由消費端驗權、去重與執行，完成後用 submitToolResult 回填。
    break;
  }
}
```

可省略 `{ signal }`。中止訊號或關閉子案參照會停止串流。若要取消 Gateway 任務，另呼叫 `cancelTask`。

### 跨工作區移轉子案

消費端沿用原母案 Key、母案和外部 ID。保持同一個 `parent.subprojectRef(externalProjectId)`，待決期間仍可執行。接受後呼叫 `await child.status()` 讀取目前詳情。修訂改變時 SDK 會丟棄舊快照與 ETag，在原參照重新握手並恢復心跳。詳情本身不延長心跳證據，304 也不延長。舊查詢可能收到 `stale_snapshot`，可重查狀態。

子案在 `PENDING_CONFIGURATION` 時不能送件。目標管理員重新配給並啟用後，重查狀態並確認 writer 可用，再呼叫 `child.invoke("writer", request)`。移回原工作區也要重新配給。SDK 不會重送先前的業務請求。明拒優先於衍生及獨立授權，失權時停止使用快照。Key 輪替後請為新 Key 建立獨立 Client。最後一個參照 `close()` 後停止追蹤。完整操作見 [SP4 範例](../../examples/subproject/node/README.md)。

管理端使用 `@whippet/corgi-sdk/admin`。以下 source、target 分別是兩端具名工作區管理員的 CorgiAdminClient。每次操作都會由 Gateway 重驗權限。

```ts
import { randomUUID } from "node:crypto";
import type { SubprojectTransferRequest } from "@whippet/corgi-sdk/admin";

const preview = await source.previewSubprojectTransfer("alpha", childId);
if (!preview.targets.includes("beta")) throw Error("目標無法接收");
const request: SubprojectTransferRequest = {
  targetWorkspaceId: "beta", reason: "交由營運團隊管理",
  epoch: preview.epoch, revision: preview.revision, acceptImmediately: false,
};
const options = { idempotencyKey: randomUUID() };
const pending = await source.requestSubprojectTransfer("alpha", childId, request, options);

const { transfers } = await target.listSubprojectTransfers("beta");
const item = transfers.find(t => t.transferId === pending.transferId && t.status === "pending");
if (!item) throw Error("請重新查詢移轉狀態");
const decision = { epoch: item.epoch, revision: item.revision, reason: "確認接管" };
await target.acceptSubprojectTransfer("beta", item.transferId, decision);
```

- `acceptImmediately` 必填。兼任兩端管理員且目標列在 `canAcceptImmediately` 才能傳 true。申請必填非空白的單一 Idempotency-Key。逾時後若要重送，使用原鍵與原內容。所有移轉 POST 都不自動重試。
- 目標可改用 `rejectSubprojectTransfer("beta", transferId, decision)`，來源可用 `cancelSubprojectTransfer("alpha", transferId, decision)`。理由須含非空白字元，最多 500 字。重送決定須同人、同動作、同理由、同版本。
- POST 直接回傳 `SubprojectTransfer`，其中 epoch 和 revision 保留申請時的值。目標從清單中取得 accepted 的 projectId，再用當期修訂預覽、配給與啟用。更名、封存權都重設為關閉。
- 本機參數錯誤拋出 TypeError。Gateway 錯誤可讀 `CorgiApiError.statusCode` 與 `code`。409 `revision_conflict` 要重讀再確認，`idempotency_conflict` 要核對原申請內容，`invalid_state` 要檢查待決紀錄。401 請重新登入，403 請檢查管理權，404 `project_inaccessible` 可能是錯端、越界或舊投影。
