# Corgi Node.js SDK

[消費端註冊目標契約](../../docs/requirements/consumer-registration/sdk.md)與[心跳時間線](../../docs/requirements/consumer-registration/heartbeat.md)供開發驗證。已提供離線 Manifest 驗證。連線仍使用現行握手，尚未切換到固定配給版本與 10 秒心跳。

適用於 Node.js 20 以上的服務端。套件同時提供 ESM、CommonJS 和 TypeScript 宣告。開發時在本目錄執行 `npm ci` 和 `npm test`。若從原始碼安裝，先執行 `npm run build`。測試會讀取儲存庫的 `integration/testdata/availability/cases.json` 並啟動本機 HTTP 測試伺服器。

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

## 連線與送件

Corgi 模式以 Workspace API Key 連線。每個專案獨立握手。可以混用 Slug 和正式 ID。建立連線只同步檢查參數，授權或網路失敗反映在個別專案狀態。請讓服務共用一個長生命週期的 Client，結束時再關閉。

```js
import {
  Corgi, ProjectUnavailableError, AgentUnavailableError, CorgiApiError,
} from "@whippet/corgi-sdk";

const client = Corgi.connect({
  endpoint: process.env.CORGI_ENDPOINT,
  apiKey: process.env.CORGI_API_KEY,
  projects: ["demo-a", "demo-b"],
});
const project = client.project("demo-a");
const agent = project.agent("summary"); // Group 也使用相同入口
const off = client.on("agent.statusChanged", ({ projectId, alias, current, reason }) => {
  console.info(projectId, alias, current, reason);
});

export async function summarize(text) {
  if (!project.isAvailable()) return project.status();
  if (!agent.isAvailable()) return agent.status();
  try {
    return await agent.send(text);
  } catch (error) {
    if (error instanceof ProjectUnavailableError || error instanceof AgentUnavailableError)
      return error.status;
    if (error instanceof CorgiApiError) {
      // 狀態查詢與送件之間仍可能剛好停用
      console.warn(error.statusCode, error.code);
    }
    throw error;
  }
}

export async function shutdown() {
  off();
  await client.close();
}
```

CommonJS 可用 `const { Corgi } = require("@whippet/corgi-sdk")`。原本的全域別名與目錄入口已移除。Corgi 模式每次握手只送一個專案，綁定後一律以正式 ID 呼叫。憑證不能單次覆寫。

- `client.project(ref)` 只查本機。只有一個專案時可省略 ref。多專案必須指定，即使只剩一個可用也不會自動轉送。
- `client.projects.list(cursor?)` 只列可選專案。使用 `const p = client.projects.open("demo-c")` 加入，立即取得物件。用 `await p.waitUntilReady({ timeout: 5000 })` 等待，逾時只取消該等待。Agent 也提供相同的等待方法。
- `await p.summary()` 取得摘要，`await p.listAgents(cursor?)` 傳回 `items` 與 `nextCursor`。沒有 discover 時，取得已知別名物件後由背景精確查詢。專案可用不代表 Agent 可用。
- `status()` 傳回 `state`、`reason`、`revision` 和已知的 `enabled`。本機查詢不發 HTTP。只有專案與目標均為 AVAILABLE 時才送出新工作。已受理任務的查詢、訂閱、取消與下載仍交由 Gateway 驗權。
- `project.statusChanged` 先於受影響的 `agent.statusChanged`。事件含 projectId、選填 alias、previous、current、reason、revision、observedAt（Unix 毫秒）。取消訂閱或重複 close 均安全。
- 專案遭拒時可明確呼叫 `projects.open(ref)` 重新握手。共用 Key 過期或收到 401 時全部停用，請關閉舊 Client，換有效 Key 重新 connect。關閉會取消背景請求、清除計時器與訂閱，並拒絕尚未完成的等待。

### 時間與重試

連線參數以毫秒為單位，必須為正數。預設 `intervalMs=30000`、`timeoutMs=5000`、`ttlMs=90000`、`backoffMs=5000`、`maxBackoffMs=60000`。暫時失敗依序等待 5、10、20、40、60 秒，遵守更長的 Retry-After。成功即回到正常週期。單調時鐘達到有效期限時本機立即擋下新工作。

背景排程不疊加傳輸重試，恢復後不重播遭拒的工作。一般 GET 和固定 messageId 的 sendMessage 遇到暫時網路錯誤、429 或 502–504 時，初次請求後最多再試 3 次，可用 `retryPolicy.maxRetries` 調低。SDK 會為缺少 messageId 的訊息產生 UUID，重試沿用相同 ID 和路徑。串流與管理寫入不自動重送。

### A2A 任務

```js
const task = await agent.sendAndWait(
  { message: { parts: [{ text: "整理摘要" }] } },
  { timeoutMs: 30000, signal: AbortSignal.timeout(35000) },
);
if (task.status.state === "TASK_STATE_INPUT_REQUIRED") {
  await agent.resumeInput(task.id, task.contextId, { text: "一段即可" });
}
```

另提供 `discoverCard()`、`sendMessage(req)`、`getTask(id)`、`listTasks(query)`、`cancelTask(id)` 與 `downloadArtifact(signedUrl)`。串流使用 `for await (const event of agent.streamMessage(req))`，斷線後先查任務，再以 `subscribeTask(id)` 訂閱未終止的任務。下載驗證同源並保留簽章查詢參數。

## 獨立標準 A2A

對接其他 A2A 1.0 HTTP+JSON 服務可使用獨立 Client。此入口沒有 Corgi 握手、專案目錄或狀態排程。支援 StaticTokenProvider、OAuthClientCredentialsProvider 與單次 token 或 tokenProvider。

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
