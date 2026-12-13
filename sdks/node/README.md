# Corgi Node.js / TypeScript SDK（`@whippet/corgi-sdk`）

`@whippet/corgi-sdk` 是專為 **Web 後端消費端** 設計的官方 Node.js / TypeScript SDK（支援 Node.js 20+、**零 runtime 第三方依賴**、同時提供 ESM／CJS 與完整 `.d.ts` 型別定義）。

設計定位遵循 [ADR-0007](../../docs/adr/0007-web-consumer-sdks.md)：
- **執行面核心（`@whippet/corgi-sdk`）**：以標準 A2A 1.0 `HTTP+JSON` 與 `Authorization: Bearer` 為主，同時提供選用的 `/v1/agents` 目錄、受保護大檔簽章下載、固定 `messageId` 冪等重試、429 `Retry-After` 退避、SSE 串流解析與 OAuth 自動續期。並保留 `fromCardUrl()` / `fromHttpBaseUrl()`，不綁定 Corgi 目錄即可抽換至其他 A2A 1.0 相容服務。
- **管理面隔離（`@whippet/corgi-sdk/admin`）**：將消費端授權綁定（`consumers`）、Project Key 生命週期（`keys`）與正式環境核發申請（`key-requests`）獨立放在 `./admin` 子入口，不混入日常執行期呼叫路徑。

## 系統需求與安裝

- Node.js `>= 20.0.0`（使用內建 `fetch`、`crypto.randomUUID`、`URL`、`AbortSignal`）
- 零 runtime 相依套件

```bash
npm install @whippet/corgi-sdk
```

於本倉庫本地開發建置與測試：

```bash
cd sdks/node
npm run typecheck
npm run build
npm test
```

## 快速上手（執行面）

### 1. 使用 Project Key 或 OAuth 服務憑證

```ts
import {
  CorgiClient,
  OAuthClientCredentialsProvider,
  StaticTokenProvider,
} from "@whippet/corgi-sdk";

// 方式 A：使用 Project Key
const keyClient = new CorgiClient({
  baseUrl: "https://gateway.example.invalid/corgi",
  tokenProvider: new StaticTokenProvider(process.env.CORGI_PROJECT_KEY!),
});

// 方式 B：使用 OAuth 2.0 client_credentials（自動快取、到期前 30 秒續期、併發共用單一請求）
const oauthClient = new CorgiClient({
  baseUrl: "https://gateway.example.invalid/corgi",
  tokenProvider: new OAuthClientCredentialsProvider({
    tokenUrl: "https://idp.example.invalid/oauth/token",
    clientId: process.env.OAUTH_CLIENT_ID!,
    clientSecret: process.env.OAUTH_CLIENT_SECRET!,
    scope: ["discover", "invoke", "read", "resume", "cancel"],
    audience: "agent-gateway",
  }),
});
```

### 2. 送件、輪詢與補件（`sendAndWait` / `resumeInput`）

```ts
const agent = oauthClient.agent("notes-summary");

// 送件並輪詢至終態或中斷態（INPUT_REQUIRED / AUTH_REQUIRED）
const task = await agent.sendAndWait({
  message: {
    parts: [{ data: { text: "請整理週五會議紀錄" } }],
  },
  configuration: { returnImmediately: true },
});

if (task.status.state === "TASK_STATE_INPUT_REQUIRED") {
  // 沿用原 taskId 與 contextId，SDK 會自動產生新的 UUID v4 messageId
  const resumed = await agent.resumeInput(task.id, task.contextId, {
    text: "補充說明：限制一段摘要",
  });
  console.log(resumed.task?.status.state);
} else if (task.status.state === "TASK_STATE_COMPLETED") {
  console.log(task.artifacts);
}
```

### 3. 不依賴 `/v1/agents` 目錄的直連方式（保留抽換後路）

```ts
const portableClient = new CorgiClient({
  tokenProvider: new StaticTokenProvider(process.env.ACCESS_TOKEN!),
});

// 由完整 Agent Card URL 探索（自動驗證同源與 HTTPS）
const fromCard = portableClient.fromCardUrl(
  "https://gateway.example.invalid/corgi/agents/notes-summary/.well-known/agent-card.json",
);
const card = await fromCard.discoverCard();

// 或直接指定已核准的 HTTP+JSON 基底 URL
const direct = portableClient.fromHttpBaseUrl(
  "https://gateway.example.invalid/corgi/agents/notes-summary/http",
);
```

### 4. OAuth 委派使用者權杖（Per-Request Override）

當產品後端以 OAuth `authorization_code` 代表登入使用者呼叫時，可於單次呼叫覆寫 `token` 或 `tokenProvider`：

```ts
const result = await agent.sendAndWait(
  {
    message: { parts: [{ data: { text: "整理我的個人筆記" } }] },
  },
  {
    token: userAccessToken,
    signal: AbortSignal.timeout(30_000),
  },
);
```

### 5. SSE 串流與斷線重訂（`streamMessage` / `subscribeTask`）

```ts
for await (const event of agent.streamMessage({
  message: { parts: [{ data: { text: "即時摘要" } }] },
})) {
  if (event.kind === "task") {
    console.log("accepted:", event.task.id);
  } else if (event.kind === "artifactUpdate") {
    console.log("artifact:", event.artifactUpdate.artifact);
  } else if (event.kind === "statusUpdate") {
    console.log("state:", event.statusUpdate.status.state);
  }
}

// 若串流中斷，先 getTask() 確認尚未終止，再呼叫 subscribeTask()
const latest = await agent.getTask("task-01");
if (latest.status.state === "TASK_STATE_WORKING") {
  for await (const event of agent.subscribeTask(latest.id)) {
    console.log(event.kind);
  }
}
```

### 6. 下載受保護大檔（`downloadArtifact`）

```ts
// 自動驗證同源與 HTTPS、保留簽章查詢參數、附帶單一 Authorization: Bearer 且不跟隨重導向
const file = await agent.downloadArtifact(signedDownloadUrl);
console.log(file.contentType, file.contentDisposition, file.data.byteLength);
```

## 管理面子模組（`@whippet/corgi-sdk/admin`）

管理操作與執行面嚴格隔離，僅應於管理腳本或治理後端匯入：

```ts
import { CorgiAdminClient } from "@whippet/corgi-sdk/admin";

const admin = new CorgiAdminClient({
  baseUrl: "https://gateway.example.invalid/corgi",
  origin: "https://admin.example.invalid",
});

// 使用 LDAP 或 bootstrap token 登入（自動保存 gateway_admin_session Cookie）
await admin.loginWithLdap(process.env.ADMIN_USER!, process.env.ADMIN_PASS!);

// 登錄或更新消費端授權
await admin.putConsumer("ws-notes", "pr-notes", "notes-web", {
  issuer: "https://idp.example.invalid",
  client_id: "notes-web",
  enabled: true,
  actions: ["discover", "invoke", "read", "resume", "cancel"],
  targets: ["notes-summary"],
});

// 核發非正式環境 Project Key（一次性 token 請立即安全保存）
const issued = await admin.createKey("ws-notes", "pr-notes", {
  name: "notes-qa",
  environment: "non_prod",
  owner_actor_id: "ldap:alice",
  owning_team: "notes",
});

// 正式環境 Key 申請 → 審核 → 申請人領取
const req = await admin.createKeyRequest("ws-notes", "pr-notes", {
  name: "notes-prod",
  environment: "prod",
  owner_actor_id: "ldap:alice",
  owning_team: "notes",
});

await admin.logout();
```

## 安全護欄、重試與錯誤處理

- **HTTPS 與同源驗證**：預設僅允許 `https://`（測試環境可顯式傳入 `allowInsecureHttp: true`），拒絕含內嵌帳密的 URL，並強制驗證 Agent Card 介面 URL 與大檔下載 URL 同源。
- **禁止自動重導向**：所有請求一律使用 `redirect: "manual"`，遇到 3xx 直接拋出 `CorgiApiError`（`code: "redirect_not_allowed"`）。
- **嚴格冪等重試**：僅對 `GET` 與帶固定 `messageId` 的 `sendMessage` 於 `429`（遵守整數秒 `Retry-After`）、`502`/`503`/`504` 或暫時性網路錯誤重試（預設最多 3 次、指數退避）。絕不對 `400`/`401`/`403`/`404`/`409` 或 A2A `-32602` 重試，亦不對串流自動重送。
- **統一錯誤模型（`CorgiApiError`）**：同時解析 Corgi Gateway `{"error":{"code","message"}}` 與 A2A 錯誤格式，提供 `statusCode`、`code`、`message`、`retryAfterSeconds`、`retryable`、`rawBody`、`rpcCode`。
