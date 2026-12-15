# Corgi Java SDK

已接上 [Manifest 1.0 與註冊協定](../../docs/requirements/consumer-registration/interfaces.md)。CR3 支援原生送件、串流和固定配給版續行。Gateway 須支援物件陣列握手及專案下的 `messages:send`、`messages:stream`。獨立 A2A 直連另有入口。

Java 17 以上，Maven 座標為 `com.whippet.corgi:corgi-sdk:0.1.0-SNAPSHOT`。使用 JDK HttpClient 和 Jackson。Corgi 多專案模式、標準 A2A 1.0 直連、管理面各有獨立入口。

## 離線驗證 Project Manifest 1.0

從儲存庫根目錄執行以下範例。三種來源都不需要端點或憑證。

```java
import com.whippet.corgi.sdk.*;
import com.fasterxml.jackson.databind.node.JsonNodeFactory;
import java.nio.file.Path;
import java.util.Set;

var root = Path.of("integration/testdata/consumer-registration");
var yaml = Corgi.validate(new ManifestInput.File(root.resolve("first.yaml")));
var json = Corgi.validate(new ManifestInput.File(root.resolve("first.json")));
if (!yaml.manifestHash().equals(json.manifestHash())) throw new AssertionError();

var doc = JsonNodeFactory.instance.objectNode().put("manifestVersion", "1.0")
        .put("project", "accounting").put("namespace", "erp");
doc.putArray("skills").addObject().put("name", "check").put("file", "skills/check.md");
var local = Corgi.validate(new ManifestInput.Document(doc, root));
var projectRequest = local.handshakeProject("manifest");
var registration = local.registration(Set.of(local.resources().get(0))); // 假設握手指明缺這一筆
```

- `.yaml`、`.yml` 使用 SnakeYAML Engine 2，其餘副檔名用嚴格 JSON。程式宣告用 Jackson ObjectNode，小數請直接用 BigDecimal。Agent 的 required 預設 true。驗證使用隨 SDK 打包的[結構契約](../../contracts/consumer-manifest.schema.json)與 Draft 2020-12，Schema 僅可參照文件內片段。
- 原檔、展開及正規化各限 2 MiB，正文 32 KiB，最多 100 個 Agent、200 個 Skill、50 個 Harness。file 以清單目錄為根，程式宣告有 file 時必須指定根目錄。只讀根目錄內的 UTF-8 一般檔案，保留換行。macOS 用 JNA 呼叫系統開檔，其餘平台需支援 SecureDirectoryStream，無安全開檔能力時拒絕。
- `document()` 回傳展開後的副本。`canonical()` 回傳 cr-json-1 清單摘要的輸入。`handshakeProject("manifest")` 或 `"hybrid"` 只附需求和索引，`registration(missing)` 只對符合種類、名稱、摘要的缺件附正文。兩者都只建立資料，不發送請求。請勿記錄正文或補送資料。
- 驗證失敗拋出 `ManifestException`（CorgiApiException，ConfigurationError、invalid_manifest，不重試）。身分、Project ID 與 Slug 一致性、版本解析、配給與授權留給 Gateway 判定。
- 執行 `mvn -f sdks/java/pom.xml -Dtest=ConsumerRegistrationTest,ManifestTest test` 驗證共用向量與檔案邊界。

## 用 Workspace API Key 比對與申請

以下範例在可拋出 `InterruptedException` 的方法內執行。先依環境調整 Manifest 的 Project，將端點和 Key 從外部注入。

```java
import com.whippet.corgi.sdk.*;
import java.nio.file.Path;
import java.util.List;

String endpoint = System.getenv("CORGI_ENDPOINT");
String key = System.getenv("CORGI_API_KEY");
var input = new ManifestInput.File(Path.of("corgi.yaml"));
var options = new Corgi.Options(endpoint, key, input);
PlanResult plan = Corgi.plan(options);
for (var handshake : plan.projects()) {
    var project = handshake.project();
    for (var agent : project.agents())
        System.out.println(agent.name() + " " + agent.reason());
}

// 確認要申請後才執行
RegistrationResult result = Corgi.register(options);
for (var application : result.registrations()) {
    System.out.println(application.registrationId());
    for (var item : application.items())
        System.out.println(item.name() + " " + item.status() + " " + item.actionRequired());
}
```

- `plan` 僅執行單項 `POST /v1/handshake`，每個 Project 一次，沒有背景排程。握手要求 `agent_bindings`，選用 `incremental_sync`。結果依輸入排列，保留 workspace、apiKey、協商能力、正式 ID、可空的 slug、accessClient、permissions、逐項狀態、missing 與 errors。未回傳的宣告保留為 unassigned。
- `register` 要求每個 Project 都有非空宣告且允許申請。它會先重新比對，再以正式 ID 呼叫 `POST /v1/projects/{id}/registrations`。每次都附原 Project、完整需求與資源索引，只有 missing 中種類、名稱、摘要都吻合的項目才附正文和行為。201 新建及 200 沿用都回傳申請結果。請一併檢查 `items()` 和 `errors()`，待審或遭拒的項目不可執行。
- `Options` 建立時會驗證並保存 Manifest。檔案異動後請重新建立設定。請勿記錄正文、完整封包或憑證。

## 背景連線與來源

```java
var declared = new Corgi.Project(input, Corgi.Source.MANIFEST, Corgi.Registration.VERIFY_ONLY);
var multi = new Corgi.Options(endpoint, key, declared, new Corgi.Project("operations"));
try (CorgiClient client = Corgi.connect(multi);
     var events = client.subscribe(change ->
             System.out.println(change.projectId() + " " + change.after().state()))) {
    var project = client.project(declared.ref());
    // 宿主服務持有 client 直到關閉。以下本機查詢可能早於首次握手完成。
    project.plan().ifPresent(h -> System.out.println(h.project().accessClient()));
    project.registration().ifPresent(r -> System.out.println(r.registrationId()));
    project.lastError().ifPresent(e -> System.out.println(e.getCode()));
    var status = project.agent("invoice-reader").status();
}
```

| 設定 | 行為 |
| --- | --- |
| `new Corgi.Options(endpoint, key, List.of("operations"))` | 預設 DISCOVER，需 discover，僅取得獲授權的配給 |
| `new Corgi.Options(endpoint, key, input)` | 預設 MANIFEST、AUTO，無 discover 只比對宣告，禁止列舉或別名探查 |
| `new Corgi.Project(input, Corgi.Source.HYBRID, Corgi.Registration.AUTO)` | 需 discover，合併宣告與探索結果，同名異版報 version_conflict |
| `Corgi.Registration.VERIFY_ONLY` | 僅比對，不自動申請，明確 register 在網路請求前拋出 ConfigurationError |

`connect` 完成本機驗證即回傳，各專案獨立背景握手。AUTO 依缺件或可申請的未配給需求補送，已受理後不在每次更新重送。以 `project.plan()` 查看最近比對，以 `project.registration()` 查看自動申請回覆。空專案可連線成功。Project 可用、已核准、別名存在都不代表 SDK 能送件。Agent 的 `isAvailable()` 檢查最新有效握手的配給、available 和 invoke 權限。待審、缺版、停用或快照過期都不能送新件。

單專案可省略選取，多專案用 `client.project(ref)`。相同探索專案的 ID 和 Slug 共用狀態。可用 `client.projects().open(ref)` 加入探索專案或重驗遭拒的專案。401 或 Key 過期會清除全部專案快照，需換 Key 重新連線。預設要求 HTTPS，僅測試時使用 `allowInsecureHttp(true)`。

## 原生送件、串流與續行

以握手中的需求名稱選取 Agent。以下是兩筆獨立工作，分別使用文字和物件輸入。請在可拋出 InterruptedException 和 IOException 的方法內執行。

```java
try (var client = Corgi.connect(options)) {
    var agent = client.agent("invoice-reader");
    if (!agent.waitUntilReady(java.time.Duration.ofSeconds(15))) return;
    Task task = agent.send("列出缺少的欄位").getTask();
    System.out.println(task.getState());
    var output = task.getOutput(); // Jackson JsonNode，沒有 output 時為 null

    var request = SendMessageRequest.ofData(java.util.Map.of("invoice", "example"));
    request.getMessage().setMessageId("invoice-example-1"); // 每筆新工作使用不同識別碼
    try (var stream = agent.streamMessage(request)) {
        for (var event : stream) System.out.println(event.getTask().getState());
    }
}
```

- `send`、`sendMessage` 以 Workspace Key 呼叫 `POST /v1/projects/{正式 ID}/messages:send`。SDK 擷取同一份握手的 name、bindingId、bindingRevision，有 Manifest 時附 manifestHash。input 限單一文字或物件，不接受 A2A 組態、多段內容或單次權杖覆寫。省略 messageId 會產生 UUID。
- `streamMessage` 使用 `messages:stream`，每筆 SSE data 是一個 Task。用 `getId()`、`getContextId()`、`getState()` 和 `getOutput()` 取得原生欄位。status 保留服務端字串。`sendAndWait` 讀到串流結束並回傳最後一筆 Task，空串流拋出 missing_task。關閉串流會停止讀取，關閉 Client 也會釋放原生串流。
- 收到要求補件的任務時，在同一 Client 的同一專案與需求呼叫 `agent.resumeInput(task.getId(), task.getContextId(), data)`，data 為 Map。串流補件可在 request.getMessage() 設定原 taskId 和 contextId。兩者都需 resume 權限，使用原配給 ID 和版本。提供 contextId 但省略 taskId 會建立新工作，Gateway 重新驗證相容性。
- 每個專案在記憶體各保留最近 10,000 筆任務和明確指定的訊息識別碼。重連或紀錄淘汰後，未知任務拒絕續行。相同 messageId 重送須維持主體、輸入、Context 和配給版，由 Gateway 最終驗證。SDK 不會改用發布別名。遇 version_mismatch 或 resource_revoked 時停止使用該版，確認管理決策後再送新工作。
- CR3 的等待沿用握手可送件判斷。即使 ready 為 false，available 仍可能允許排隊。完整的立即執行等待和心跳留待 CR4。

[可執行範例](examples/NativeMessages.java) 使用 DISCOVER，需 discover 和 invoke。從儲存庫根目錄執行，先從外部注入 CORGI_ENDPOINT 與 CORGI_API_KEY，將 demo、reader 換成已授權專案和需求。每次執行都會送出新工作。範例假設應用程式以 input_required 表示待補件，設定 CORGI_EXAMPLE_ANSWER 才會在 send 模式補送 answer。

```sh
cd sdks/java
mvn compile dependency:build-classpath -Dmdep.outputFile=target/classpath
java -cp "target/classes:$(cat target/classpath)" examples/NativeMessages.java send demo reader "摘要"
java -cp "target/classes:$(cat target/classpath)" examples/NativeMessages.java stream demo reader "摘要"
```

### 重試、取消與錯誤

- `timeout` 預設每次請求 5 秒。握手和申請各最多嘗試 3 次，`maxAttempts(1)` 關閉重試。暫時傳輸錯誤及可重試的 429、502–504 使用相同身分與內容，退避預設 5、10 秒，與 Retry-After 及錯誤內的 retryAfter 秒數取最大值。可用 `backoff(start, cap)` 調整。一般讀取和原生非串流送件另用 `retryPolicy`。
- `messages:send`（含補件）遇暫時網路中斷或可重試的 429、502–504，預設初次後最多再試 3 次。退避依序為 200、400、800 毫秒，每次與標頭 `Retry-After`、正文 `error.retryAfter` 秒數取最長。用 `options.retryPolicy(RetryPolicy.noRetry())` 可一併關閉送件與讀取重試。
- 每次重試沿用原憑證、專案及完整請求本文，包含自動產生或指定的 messageId、Context、輸入、配給 ID 和版本。執行緒中斷、關閉 Client、權限失效、衝突、撤銷或退避期間換版都會停止重試。串流（含 `sendAndWait`）與取消操作不自動重送，握手或心跳更新也不會觸發重送。
- `CorgiApiException` 提供 `getCategory()`、`getCode()`、`getMessage()`、`getReasons()`、`getActionRequired()`、`getTraceId()`、`isRetryable()`、`getRetryAfter()`（Duration）。可用 `getProblem()` 讀取原始結構化問題。
- 中斷 plan、register 或等待的執行緒會拋出 InterruptedException。取消等待不會關閉 Client。關閉 Client 會取消背景請求、重試與訂閱，已建立的申請仍由 Gateway 保存。
- CR3 暫以握手更新狀態，`interval` 預設 30 秒、`ttl` 預設 90 秒，`project.refresh()` 可要求更新。新版 availability 心跳、完整等待與換版見 [CR4 計畫](../../docs/requirements/consumer-registration/plan.md)。

## 獨立標準 A2A 1.0

```java
var portable = A2aClient.builder().token(System.getenv("A2A_TOKEN")).build();
AgentClient byCard = portable.fromCardUrl("https://agent.example.invalid/.well-known/agent-card.json");
AgentCard card = byCard.discoverCard();
AgentClient direct = portable.fromHttpBaseUrl("https://agent.example.invalid/http");
try (EventStream stream = direct.streamMessage(SendMessageRequest.ofText("摘要"))) {
    for (StreamEvent event : stream) {
        // 處理任務、訊息、成果或狀態事件
    }
}
```

直連不握手，也不提供 Corgi 可用性。可改由 `tokenProvider(OAuthClientCredentialsProvider.builder()...build())` 提供服務憑證，或用 `RequestOptions.withToken(...)` 委派單次呼叫。預設禁止自動重新導向，名片與下載驗證 HTTPS 及同源。

## 管理面

僅有 `settings.read` 時，Key 清單回傳[遮罩摘要](../../contracts/http-v1.md#管理清單的唯讀欄位)。若 `key.lineageId() == null`，僅顯示名稱、狀態與可見專案。不可將列 ID 當成譜系或用空的動作與目標覆寫授權。

```java
import com.whippet.corgi.sdk.admin.*;
import java.util.List;

var admin = CorgiAdminClient.builder().baseUrl("https://gateway.example.invalid")
        .origin("https://admin.example.invalid").build();
admin.loginWithLdap("operator", System.getenv("ADMIN_PASSWORD"));
try {
    String ws = System.getenv("WORKSPACE_ID");
    String project = System.getenv("PROJECT_ID");
    var grant = new ProjectGrant(project, true, List.of("discover", "invoke"), List.of("summary"), false);
    var request = new CreateKeyRequest("notes", "摘要服務", null, "non_prod", "owner", "team",
            List.of(grant), admin.listKeys(ws).revision(), null, null, null, null);
    IssuedKey issued = admin.createKey(ws, request);
    // 將 issued.getToken() 交給機密儲存服務，僅提供一次。
    var current = admin.publicationAvailability(ws, project, "summary");
    admin.setPublicationAvailability(ws, project, "summary", false, current.revision());
} finally {
    admin.logout();
}
```

### Access Client 與共用身分

新建 Key、申請 Key 或登錄 OAuth consumer 時，省略 `accessClient` 會建立獨立身分。只有明確指定相同 ID 才共用註冊與配給。Key 與 Access Client 的授權取交集。任務與成本仍依憑證譜系及主體隔離。

`CreateKeyRequest`、`ApiKey`、`KeyRequest` 建構子最後新增 `String accessClient`。傳 `null` 會省略這個欄位。核發後用 `issued.getKey().accessClient()` 查詢，申請與 Key 詳情都可讀取 `accessClient()`。OAuth 使用 `ConsumerGrant.builder().accessClient(id)` 明選，從 `ConsumerView.getAccessClient()` 讀回，與身分提供者的 `client_id` 分開。

以下範例在已登入的管理會話中，讀取 Workspace 的 `GET /access-clients`，再用 `PUT /access-clients/{accessClient}` 完整更新指定身分。送出前請確認整份 grants，遇 409 先重讀。

```java
var clients = admin.listAccessClients(ws);
String id = System.getenv("ACCESS_CLIENT_ID");
var current = clients.items().stream().filter(c -> c.accessClient().equals(id))
        .findFirst().orElseThrow();
var saved = admin.putAccessClient(ws, id, new CorgiAdminClient.AccessClientUpdate(
        "摘要服務", current.enabled(), current.grants(), clients.revision()));
var shared = new CreateKeyRequest("notes", "摘要服務", null, "non_prod", "owner", "team",
        List.of(grant), saved.revision(), null, null, null, saved.accessClient());
```

`ProjectGrant.actions` 與 OAuth 動作清單可包含 `requestAgent`、`registerSkill`、`registerHarness`。依需求分別授予申請 Agent、註冊 Skill 或註冊 Harness 權限。握手依 `projects[].accessClient` 核對身分，並檢查各專案的動作交集。

管理路徑以 `/v1/admin/workspaces/{workspace}` 為前綴。使用具名後臺身分，與消費端 Key 分離。

- `listKeys`、`getKey`、`updateKey` 管理 `/api-keys`。`UpdateKeyRequest` 的 `grants` 傳 Java `null` 會省略欄位，保留授權。提供清單則整份替換。每個 projectId 只出現一次，createSubproject 固定 false。Java 的 `ProjectGrant.validate` 要求至少一列啟用。若要撤回全部專案授權，請以具名管理會話直接 [PATCH](../../contracts/http-v1.md#消費端治理管理路由) 傳目前 `revision` 和 `"grants":[]`。HTTP 本文不可傳 `"grants":null`。OAuth 登錄仍用專案下的 `putConsumer`，與 Key 授權分開。
- 正式環境以 `createKeyRequest` 申請，`listKeyRequests(ws, status, cursor)` 查同 Workspace 的 `/key-requests`。第二人使用 `approveKeyRequest` 或 `rejectKeyRequest`。輪替、暫停、恢復、撤銷分別用 `rotateKey`、`suspendKey`、`resumeKey`、`revokeKey`。
- 正式領取由具 `key.issue` 的原申請人使用核准單 ID 呼叫 `POST /key-requests/{request_id}/issue`，帶最新 Workspace `revision`。例如 `IssuedKey issued = requester.issueKeyRequest(ws, approved.id(), revision);`，將 `issued.getToken()` 直接存入機密儲存服務，勿記錄明文。成功回 201，非申請人回 404，重複領取回 409。回應遺失時先查申請狀態，勿自動重送。
- 待交接的 Key 由具 `key.issue` 的接手人以自己的身分呼叫 `POST /api-keys/{lineage}/claim`，帶最新 Workspace `revision`。例如 `ApiKey key = successor.claimKey(ws, lineageId, revision, "ops");`，核對 `key.owner()`。最後一個參數傳 `null`會保留原團隊。成功回 200，僅回傳更新後的 Key，不含 token。
- 專案開關使用 `projectAvailability`、`setProjectAvailability`。Agent 與 Group 共用 publication 開關。所有寫入使用目前 revision，遇 409 應重讀差異再決定，SDK 不覆寫。

## 驗證

從儲存庫根目錄執行 `mvn -f sdks/java/pom.xml test`。JUnit 使用 loopback HTTP 伺服器和 [B0 樣本](../../integration/testdata/availability/cases.json) 驗證物件握手、逐項申請、固定版本續行、原生串流、重試取消、管理契約與標準 A2A。實際 Gateway 授權與跨語言去重另行驗收。

Corgi 模式只接受同源、同部署前綴的 `/artifacts/download`，且查詢字串必須含唯一的 `project`，值為目前專案正式 ID。將 Gateway 提供的簽章網址原樣傳入，勿自行組合或替換參數。
