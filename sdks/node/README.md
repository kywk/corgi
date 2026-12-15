# Corgi Node.js SDK

[消費端註冊目標契約](../../docs/requirements/consumer-registration/sdk.md)與[心跳時間線](../../docs/requirements/consumer-registration/heartbeat.md)供開發驗證。CR2 已支援離線驗證、握手與註冊。Corgi 模式暫時封鎖業務送件，固定配給執行、Availability 心跳與換版待後續批次整合。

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
const off = client.on("agent.statusChanged", ({ alias, reason }) => console.log(alias, reason));
// 服務執行中可隨時讀本機狀態
export function progress() {
  return { project: project.status(), agent: agent.status() };
}
export async function shutdown() {
  off();
  await client.close();
}
```

CommonJS 可用 `const { Corgi } = require("@whippet/corgi-sdk")`。單專案可直接 `client.agent(name)`，多專案必須明選。ID 與 Slug 解析為同一專案時共用狀態。Project 的 status().project 保存握手投影，status().receipt 保存補送結果。Agent 的 status() 保留名稱、required、requirementHash、配給版本、registration、item 及原因。未回傳的宣告仍可按名稱取得，預設 unassigned。

本批 Project 可連線不代表 Agent 可以送件。Agent 的 isAvailable() 固定為 false。新件、續行與串流都在本機拒絕，絕不改用發布別名。既有任務的查詢、訂閱、取消與下載仍由 Gateway 驗權。Client、Project 和 Agent 的 waitUntilAvailable、waitUntilReady 接受 `{ timeout, signal? }`，逾時回 false，取消等待回 AbortError，不會中斷連線。必要需求未可用時整體等待不成功。CR2 不會背景刷新審核進度，請重新 plan 取得最新結果。

### 錯誤、重試與關閉

控制請求每次預設逾時 `timeoutMs=5000`，最多 `maxAttempts=3` 次，設 1 關閉重試。暫時網路錯誤、429 和 502–504 依 `backoffMs=5000` 倍增，最長 `maxBackoffMs=60000`，與 Retry-After 及回應 retryAfter 取較長時間。重試固定身分、路徑和內容。取消會停止網路請求與後續重試，已受理申請仍保留。

`CorgiApiError` 提供 category、code、message、reasons、actionRequired、traceId、retryable 與 retryAfter（秒）。檢查 HTTP 200 中的 errors 及逐項狀態。背景錯誤見 Project 的 status().error。共用 Key 過期或收到 401 時清除所有專案投影，換 Key 後重新連線。close() 取消背景作業、等待與訂閱，可重複呼叫。請勿記錄請求正文或憑證。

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
