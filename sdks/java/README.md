# Corgi Java SDK

[消費端註冊目標契約](../../docs/requirements/consumer-registration/sdk.md)與[心跳時間線](../../docs/requirements/consumer-registration/heartbeat.md)供開發驗證。已提供離線 Manifest 驗證。現行連線仍使用原握手與心跳，尚未切換固定配給版本。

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

## 用 Workspace API Key 連線

宿主服務啟動時建立一個長期使用的 Client，結束服務時關閉。以下範例在可拋出 `InterruptedException` 的方法內執行。

```java
import com.whippet.corgi.sdk.*;
import java.time.Duration;
import java.util.List;

var options = new Corgi.Options("https://gateway.example.invalid",
        System.getenv("CORGI_API_KEY"), List.of("hr-service", "finance"));
try (CorgiClient client = Corgi.connect(options);
     var subscription = client.subscribe(change ->
             System.out.println(change.type() + " " + change.projectId() + " " + change.after().state()))) {
    ProjectClient hr = client.project("hr-service");
    AgentClient hiring = hr.agent("recruitment");
    if (hiring.waitUntilReady(Duration.ofSeconds(3))) {
        try {
            SendMessageResponse result = hiring.send("請摘要職缺");
        } catch (ProjectUnavailableException | AgentUnavailableException local) {
            // 快照可能在等待完成後失效。這次嘗試在本機擋下。
        } catch (CorgiApiException remote) {
            // 依 getStatusCode()、getCode() 處理 Gateway 拒絕或傳輸失敗。
        }
    }
    ProjectClient extra = client.projects().open("operations");
}
```

- `connect` 驗證端點、非空 Key、至少一個合法 Slug 或 `prj_<UUID>`，立即回傳。預設要求 HTTPS，僅在本機測試時設定 `allowInsecureHttp(true)`。每個專案各送一次單項 `POST /v1/handshake`，成功後以正式 ID 讀取 `GET /v1/projects/{id}/availability`。HTTP 200 中的項目錯誤仍代表拒絕。
- `project(ref)` 只查本機。ID 和 Slug 解析到同一專案時共用狀態。只有一個專案時可用 `client.project()` 或 `client.agent(alias)`。多專案須明選，沒有自動改送。Agent 和 Group 都用 `project.agent(alias)`。
- `client.projects().list(cursor)` 分頁查詢有權存取的專案，不自動加入。握手通過後，`project.info()` 取得摘要，`project.listAgents()` 和 `project.listAgents(page.getNextCursor())` 列出可探索目標。沒有 discover 但有 invoke 時，背景以 `?alias=` 個別確認已知目標，不用空清單推斷停用。
- `status()`、`isAvailable()` 不發 HTTP。`waitUntilReady(Duration)` 逾時或終止回傳 false，只結束這次等待。專案 AVAILABLE 仍須另查目標。狀態的 enabled 是自身開關，available() 是當下可用性。Group 的合格成員判斷由 Gateway 提供。
- `subscribe` 收到 `project.statusChanged`、`agent.statusChanged`，先專案再別名。事件提供 projectId、alias、before、after、reason、revision、observedAt。取消時呼叫訂閱的 `close()`。Client 關閉會停止檢查、釋放等待者並捨棄排隊中的通知。
- 單一專案失權後可用 `projects().open(ref)` 重驗。共用 Key 過期或收到 401 時，關閉 Client 並用新憑證重新連線。Corgi 模式禁止用 RequestOptions 覆寫身分。請勿記錄 Key、原始回應或訊息內容。

### 排程與重試

| Options 設定 | 預設值 | 行為 |
| --- | --- | --- |
| interval | 30 秒 | 每專案獨立更新，`project.refresh()` 可要求背景檢查 |
| timeout | 5 秒 | 每次握手或快照的完整請求期限 |
| ttl | 90 秒 | 以單調時鐘計算，過期阻擋新工作，更新成功才恢復 |
| backoff(start, cap) | 5 秒、60 秒 | 暫時失敗依 5、10、20、40、60 秒退避，採用較長的 Retry-After |
| retryPolicy | 最多 4 次嘗試 | 僅一般 GET 和具固定 messageId 的送件，初次後至多重試 3 次 |

時間參數使用正值 `Duration`。背景檢查不疊加傳輸重試。429、502、503、504 或暫時網路失敗才重試安全操作，固定正式 ID 與 messageId。400、401、403、404、409、預算拒絕、串流與管理寫入不自動重送。恢復檢查不會補送遭拒業務。

`sendMessage(SendMessageRequest.ofData(...))`、`sendAndWait`、`streamMessage`、`resumeInput` 受兩層狀態限制。暫停時原任務仍可依權限使用 `getTask`、`listTasks`、`subscribeTask`、`cancelTask` 和 `downloadArtifact`。名片須指向同一專案和別名的 HTTP 介面。串流使用 try-with-resources 關閉。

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

`ProjectGrant.actions` 與 OAuth 動作清單可包含 `requestAgent`、`registerSkill`、`registerHarness`。依需求分別授予申請 Agent、註冊 Skill 或註冊 Harness 權限。現行連線可接受握手回傳的`projects[].accessClient` 與新增動作，仍依原有 discover、invoke 權限執行。

管理路徑以 `/v1/admin/workspaces/{workspace}` 為前綴。使用具名後臺身分，與消費端 Key 分離。

- `listKeys`、`getKey`、`updateKey` 管理 `/api-keys`。`UpdateKeyRequest` 的 `grants` 傳 Java `null` 會省略欄位，保留授權。提供清單則整份替換。每個 projectId 只出現一次，createSubproject 固定 false。Java 的 `ProjectGrant.validate` 要求至少一列啟用。若要撤回全部專案授權，請以具名管理會話直接 [PATCH](../../contracts/http-v1.md#消費端治理管理路由) 傳目前 `revision` 和 `"grants":[]`。HTTP 本文不可傳 `"grants":null`。OAuth 登錄仍用專案下的 `putConsumer`，與 Key 授權分開。
- 正式環境以 `createKeyRequest` 申請，`listKeyRequests(ws, status, cursor)` 查同 Workspace 的 `/key-requests`。第二人使用 `approveKeyRequest` 或 `rejectKeyRequest`。輪替、暫停、恢復、撤銷分別用 `rotateKey`、`suspendKey`、`resumeKey`、`revokeKey`。
- 正式領取由具 `key.issue` 的原申請人使用核准單 ID 呼叫 `POST /key-requests/{request_id}/issue`，帶最新 Workspace `revision`。例如 `IssuedKey issued = requester.issueKeyRequest(ws, approved.id(), revision);`，將 `issued.getToken()` 直接存入機密儲存服務，勿記錄明文。成功回 201，非申請人回 404，重複領取回 409。回應遺失時先查申請狀態，勿自動重送。
- 待交接的 Key 由具 `key.issue` 的接手人以自己的身分呼叫 `POST /api-keys/{lineage}/claim`，帶最新 Workspace `revision`。例如 `ApiKey key = successor.claimKey(ws, lineageId, revision, "ops");`，核對 `key.owner()`。最後一個參數傳 `null`會保留原團隊。成功回 200，僅回傳更新後的 Key，不含 token。
- 專案開關使用 `projectAvailability`、`setProjectAvailability`。Agent 與 Group 共用 publication 開關。所有寫入使用目前 revision，遇 409 應重讀差異再決定，SDK 不覆寫。

## 驗證

從儲存庫根目錄執行 `mvn -f sdks/java/pom.xml test`。JUnit 使用 loopback HTTP 伺服器和 [B0 樣本](../../integration/testdata/availability/cases.json) 驗證 AT-31、32、33、35，以及管理契約與標準 A2A。實際 Gateway 授權與跨語言整合另由 B4 驗收。

Corgi 模式只接受同源、同部署前綴的 `/artifacts/download`，且查詢字串必須含唯一的 `project`，值為目前專案正式 ID。將 Gateway 提供的簽章網址原樣傳入，勿自行組合或替換參數。
