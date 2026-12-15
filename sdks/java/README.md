# Corgi Java SDK

已接上 [Manifest 1.0 與註冊協定](../../docs/requirements/consumer-registration/interfaces.md)。需要支援物件陣列握手的 Gateway。CR2 可比對、申請及查看進度。固定配給版送件尚未接上，Corgi 模式會在本機阻擋新任務、續行與串流，獨立 A2A 直連仍可使用。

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

`connect` 完成本機驗證即回傳，各專案獨立背景握手。AUTO 依缺件或可申請的未配給需求補送，已受理後不在每次更新重送。以 `project.plan()` 查看最近比對，以 `project.registration()` 查看自動申請回覆。空專案可連線成功。Project 可用、已核准、別名存在都不代表 SDK 能送件。CR2 的 Agent `isAvailable()` 一律為 false，`waitUntilReady` 不會把待審需求當成成功。

單專案可省略選取，多專案用 `client.project(ref)`。相同探索專案的 ID 和 Slug 共用狀態。可用 `client.projects().open(ref)` 加入探索專案或重驗遭拒的專案。401 或 Key 過期會清除全部專案快照，需換 Key 重新連線。預設要求 HTTPS，僅測試時使用 `allowInsecureHttp(true)`。

### 重試、取消與錯誤

- `timeout` 預設每次請求 5 秒。握手和申請各最多嘗試 3 次，`maxAttempts(1)` 關閉重試。暫時傳輸錯誤及可重試的 429、502–504 使用相同身分與內容，退避預設 5、10 秒，與 Retry-After 及錯誤內的 retryAfter 秒數取最大值。可用 `backoff(start, cap)` 調整。一般讀取另用 `retryPolicy`。
- `CorgiApiException` 提供 `getCategory()`、`getCode()`、`getMessage()`、`getReasons()`、`getActionRequired()`、`getTraceId()`、`isRetryable()`、`getRetryAfter()`（Duration）。可用 `getProblem()` 讀取原始結構化問題。
- 中斷 plan、register 或等待的執行緒會拋出 InterruptedException。取消等待不會關閉 Client。關閉 Client 會取消背景請求、重試與訂閱，已建立的申請仍由 Gateway 保存。
- CR2 暫以握手更新狀態，`interval` 預設 30 秒、`ttl` 預設 90 秒，`project.refresh()` 可要求更新。新版 availability 心跳、完整等待與換版見 [CR4 計畫](../../docs/requirements/consumer-registration/plan.md)。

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

從儲存庫根目錄執行 `mvn -f sdks/java/pom.xml test`。JUnit 使用 loopback HTTP 伺服器和 [B0 樣本](../../integration/testdata/availability/cases.json) 驗證物件握手、逐項申請、重試取消、管理契約與標準 A2A。實際 Gateway 授權與跨語言去重另行驗收。

Corgi 模式只接受同源、同部署前綴的 `/artifacts/download`，且查詢字串必須含唯一的 `project`，值為目前專案正式 ID。將 Gateway 提供的簽章網址原樣傳入，勿自行組合或替換參數。
