# Corgi Java SDK

[取得與 Gateway 同版的 SDK](../../docs/guides/subproject-consumer.md) · [子案範例](../../examples/subproject/java/README.md) · [HTTP 契約](../../contracts/http-v1.md)。子案由母案繼承需求，無須另行註冊 Manifest。

已接上 [Manifest 1.0 與註冊協定](../../docs/requirements/consumer-registration/interfaces.md)。支援背景心跳、熱換版、原生送件、串流和固定配給版續行。Gateway 須支援物件陣列握手、可用性快照及專案下的 `messages:send`、`messages:stream`。獨立 A2A 直連另有入口。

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
- `Options` 建立時會驗證並保存 Manifest。檔案異動後請明確呼叫 reloadManifest。請勿記錄正文、完整封包或憑證。

## 背景連線與來源

```java
var declared = new Corgi.Project(input, Corgi.Source.MANIFEST, Corgi.Registration.VERIFY_ONLY);
var multi = new Corgi.Options(endpoint, key, declared, new Corgi.Project("operations"));
try (CorgiClient client = Corgi.connect(multi);
     var events = client.subscribe(change ->
             System.out.println(change.projectId() + " " + change.type()))) {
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

`connect` 完成本機驗證即回傳，各專案獨立背景握手。AUTO 依缺件或可申請的未配給需求補送，已受理後不在每次更新重送。以 `project.plan()` 查看最近比對，以 `project.registration()` 查看自動申請回覆。空專案可連線成功。Project 可用、已核准、別名存在都不代表 SDK 能送件。Agent 的 `isAvailable()` 檢查最新有效快照的配給、available、在線政策和 invoke 權限。待審、缺版、停用或快照過期都不能送新件。

單專案可省略選取，多專案用 `client.project(ref)`。相同探索專案的 ID 和 Slug 共用狀態。可用 `client.projects().open(ref)` 加入探索專案或重驗遭拒的專案。401 或 Key 過期會清除全部專案快照，需換 Key 重新連線。預設要求 HTTPS，僅測試時使用 `allowInsecureHttp(true)`。

## 子專案建立與查詢

沿用母案 Workspace Key 和 `discover`。管理員另須為該母案的 Access Client 開放建立權，預設關閉。母案握手的 `parentProjectId` 為 null，`permissions().createSubproject()` 回有效建立權。下列操作只取得快照，不啟動子案握手或心跳。

```java
try (var client = Corgi.connect(new Corgi.Options(endpoint, key, List.of("testing")))) {
    var parent = client.project("testing");
    if (!parent.waitUntilAvailable(java.time.Duration.ofSeconds(15))) return;
    String requestId = java.util.UUID.randomUUID().toString();
    var created = parent.createSubproject("WS-001", "結帳流程測試", requestId);
    var found = parent.subproject("WS-001").orElseThrow();
    var detail = parent.getSubproject(found.id());
    for (var agent : detail.agents()) System.out.println(agent.name() + " " + agent.reason());
    var page = parent.listSubprojects(null, Subproject.Status.PENDING_CONFIGURATION, 50, null);
}
```

- 外部 ID 完整符合 `[A-Za-z0-9_.-]{1,128}`，區分大小寫，可為純點號。名稱最多 256 個 UTF-8 位元組。建立只傳外部 ID 和名稱，201 新建與 200 重播都回 `Subproject`。新案為 `PENDING_CONFIGURATION`，未配給的需求可查到 `agent_not_configured`。
- 省略第三個參數時自動產生 UUID。若要跨程序重試，請先保存冪等鍵、母案與原始本文。回應遺失時 SDK 沿用同一鍵和本文，建立與查詢共用 `retryPolicy`，預設最多 4 次嘗試，429 遵守 `Retry-After`。重啟後先用原外部 ID 查詢。結果仍未知時只用原鍵和相同內容重試。
- `listSubprojects()` 預設每頁 50 筆。四個參數依序為外部 ID、狀態、筆數（1–100）、游標，null 表示省略。下一頁沿用相同身分、母案與篩選，傳入 `page.nextCursor()`，null 表示末頁。`subproject(externalProjectId)` 精確查詢，無可見結果回 `Optional.empty()`。`getSubproject(childId)` 只收正式子案 ID。
- `SubprojectException` 繼承 `CorgiApiException`，保留 HTTP 狀態、業務碼、等待時間，以及請求有帶的 `getExternalProjectId()`、`getIdempotencyKey()`。401 停用 Key，403 檢查建立權，404 不區分不存在、錯母案或失權。409 不重試，請分別處理同鍵異內容 `idempotency_conflict`、外部 ID 異名 `external_project_id_conflict`、非法狀態 `invalid_state` 和超額 `subproject_limit_exceeded`。

### 批查、更名與封存

```java
var rows = parent.subprojectStatuses(List.of("WS-001", "missing", "WS-001"));
for (var row : rows) {
    if (row.error() != null) System.out.println(row.index() + " " + row.error().code());
}
var child = rows.get(0).subproject();
if (child != null && child.permissions().rename()) {
    var renamed = parent.renameSubproject(child.id(), "Reviewed", child.revision());
    // 封存不可逆，確認後才呼叫 parent.archiveSubproject(renamed.id(), reason, renamed.revision())
}
```

批查接受 1–100 個外部 ID，依原順序保留重複列，索引從 0 開始。不存在或不可見只回逐列 `project_inaccessible`。三種操作都不新增子案握手或排程，也不自動重送。短期查詢程式可在連線前設定 `options.automaticHeartbeat(false)`，保留初次握手與手動更新，停用週期心跳，預設為 true。

也可用子案參照的 `rename(name, revision)`、`archive(reason, revision)`，尚未連線時先以外部 ID 精確查詢。更名限有權的建立者，封存另需授權，兩者預設關閉。409 `revision_conflict` 須重讀再確認。封存保留外部 ID 與歷史。收到封存或失權結果時清除該子案的可用快照，遲到心跳無法恢復送件。關閉最後一個參照即釋放追蹤。

### 子案心跳與送件

母案握手完成後，以下用同一把 Key 開啟兩案。服務重啟可直接沿用外部 ID。每個參照第一次呼叫 `status()`、`refresh()` 或 `invoke()` 才用 `subproject.parent` 和 `externalProjectId` 握手，僅用 discover。子案不能宣告需求、建立下一層或沿用母案配給。

```java
try (var a = parent.openSubproject("WS-001");
     var b = parent.openSubproject("WS-002")) {
    for (var child : List.of(a, b)) {
        var detail = child.status();
        if (detail.agents().stream().anyMatch(agent -> agent.name().equals("writer") && agent.available())) {
            var request = SendMessageRequest.ofData(java.util.Map.of("note_id", "welcome"));
            var task = child.invoke("writer", request).getTask();
            System.out.println(task.getId());
        }
    }
} catch (SubprojectException e) {
    // 即使剛查到可用，送件時仍可能已撤配。交給管理員確認。
    if (!"agent_not_configured".equals(e.getCode())) throw e;
    System.err.println(e.getExternalProjectId() + " / " + e.getAgentName());
}
```

- `refresh()` 更新執行快照。`status()` 另查詳情，回傳 `Subproject.Detail`，含 `configured`、`available`、`total` 和可見需求。狀態有 ARCHIVED、SUSPENDED、AVAILABLE、PARTIALLY_AVAILABLE、PENDING_CONFIGURATION、UNAVAILABLE。部分可用時逐項判斷。
- 同一 Client 內的相同子案共用一份排程，繼承母案的心跳頻率（預設 10 秒）與排隊設定。以正式 ID 讀取 availability，帶 ETag，不傳 manifestHash。主動更新與進行中的心跳合併，304 不延長證據。最後一個參照 `close()` 即停止追蹤，伺服器配置保留。若另用 `client.projects().open(childId)` 明確開啟，該連線持續到 Client 關閉。輪替 Key 時關閉舊 Client 並重新連線。
- 握手逐案送出，HTTP 200 的 `errors[0]` 仍會拋出例外，保留業務碼與追蹤資訊。子案送件不自動重播。未配給會在本機阻擋（狀態碼 0）或由 Gateway 回 409 `agent_not_configured`，兩者均可讀取外部 ID、需求名稱與 `isRetryable() == false`，不排隊也不轉送母案。

### 依需求名讀回子案任務

HTTP v1、握手 1.0。送件取得當下快照，可能是 `queued`，同一 messageId 重播也可能直接得到 `completed`。保存母案、外部 ID、需求名與 taskId。以同一主體重新連線，等母案可用後即可[在新程序讀回](../../examples/subproject/java/README.md)。不需發布別名、目前可接新件的配給或原 JVM。首次查詢若無正式子案 ID，SDK 以母案 discover 精確查詢並保存 ID。

```java
try (var child = parent.openSubproject("WS-001")) {
    Task task = child.getTask("writer", taskId);
    var receipt = task.getExecutionReceipt();
    if (receipt != null && child.verifyReceipt("writer", taskId, receipt)) {
        // 採認前另比對 receipt.resultDigest() 與實際結果的 SHA-256。
        var resources = child.getTaskResources("writer", taskId);
        for (var skill : resources.skills()) {
            System.out.println(skill.name() + " " + skill.version());
        }
    }
}
```

- 查詢、回條與載入證據需 read。取消用 `child.cancelTask("writer", taskId)`，需 cancel，回傳 Task。執行中可能回 cancelling，已終態重送維持原狀。沒有 read 時不提供 output 或回條。只有可內嵌的單一文字或資料結果才有 output。
- 回條可省略。查核傳送完整原物件，含 nodeId、attemptId、整數 leaseVersion、RFC 3339 時間與小寫十六進位 resultDigest。無效或過期分別回 403 `receipt_invalid`、410 `receipt_expired`。載入證據可獨立查詢，請比對管理員核准的版本、manifestSha256 與 files 中的 path、sha256。缺證或不符回 409 `resource_load_unverified`、`resource_digest_mismatch`。
- 五個任務端點均不自動重送。捕捉 `SubprojectException` 查看 getStatusCode()、getCode()、getTraceId()。403 `project_inaccessible`、`task_action_denied` 表示不可見或缺權。404 `task_not_found` 不區分錯名、跨案、他人任務或不存在。409 `task_project_transferred`、`task_binding_changed` 表示移轉或換配給，請停止輪詢，不改投新目標。

### 消費端工具

原生 invoke 和 streamMessage 預設省略工具。只宣告已核准工具，SDK 固定送出 execution=consumer。以下假設服務已實作 executeOnce，依任務與呼叫 ID 驗權、去重、執行及稽核。

```java
var request = SendMessageRequest.builder().data(java.util.Map.of("note", "welcome"))
        .consumerTools(List.of(new ConsumerTool("lookup"))).build();
Task task = child.invoke("writer", request).getTask();
var call = task.getToolCall();
if ("input_required".equals(task.getState()) && call != null && "lookup".equals(call.name())) {
    var output = executeOnce(task.getId(), call.toolCallId(), call.arguments());
    var result = new ToolResult(call.toolCallId(), java.util.UUID.randomUUID().toString(), "completed", output);
    task = child.submitToolResult("writer", task.getId(), result);
}
```

串流用 try-with-resources 關閉 `child.streamMessage("writer", request)`，從事件 getTask() 取相同欄位。回填需 resume，失敗用 failed。保存完整回填，重送須沿用 messageId 與所有內容。未宣告回 403 `tool_not_allowed`，衝突或非等待中回 409 `tool_result_conflict`。回填只代表消費端陳述。帳密由消費端保管，禁止夾帶秘密。子案不開放直接核銷、租約、註冊或工作流。

### 跨工作區移轉後繼續送件

沿用原 Client、母案 Key、外部 ID 和已開啟的 `SubprojectClient`。申請待決時原配給仍有效。接受後用 `child.status()` 主動確認，或等心跳更新。移轉到目標端與移回來源端都會先進入 `PENDING_CONFIGURATION`。管理員重新配給並啟用後，確認 writer 的 `available()` 為 true 才呼叫 `child.invoke("writer", request)` 送新件。既有 A2A 歷史查詢依原任務 ID 與當下讀權處理。需求名查詢仍受上述移轉限制。

SDK 分別檢查詳情與 availability 修訂。若兩次讀取間配給已變更，立即停用舊配給並清除 ETag。詳情顯示可用時會再取執行快照。遲到的舊修訂可能回 `invalid_response`，可重新查狀態。失權時丟棄快照，單案明拒優先於衍生與獨立授權。請勿自動重送業務請求。

[可執行範例](../../examples/subproject/java/README.md)包含建立、重送、雙案部分啟用與跨區往返。

## 心跳、等待與換版

用以下方式讓宿主服務管理 Client 的生命週期。程式啟動時產生一次隨機 UUID，省略 observe 或傳入 null ID 就不回報個體。名稱及版本限 1–64 個 ASCII 英數、點、底線或連字號。

```java
var spec = new Corgi.Project(input, Corgi.Source.MANIFEST, Corgi.Registration.AUTO)
        .withProfile(Corgi.Profile.STANDARD)
        .withDispatch(Corgi.Dispatch.REQUIRE_ONLINE);
var config = new Corgi.Options(endpoint, key, spec)
        .observe("billing", "1.0", java.util.UUID.randomUUID());
var limit = java.time.Duration.ofSeconds(15);
try (var client = Corgi.connect(config)) {
    var reader = client.agent("invoice-reader");
    try (var sub = reader.subscribe(event ->
            System.out.println(event.type() + " " + event.after().online()))) {
        if (!client.waitUntilAvailable(limit)) {
            for (var item : client.project().status().unavailableItems())
                System.out.println(item.name() + " " + item.reason());
        }
        if (reader.waitUntilReady(limit)) System.out.println(reader.capabilities().values());
        // 宿主收到設定更新通知時執行，重新載入檔案。
        Diff diff = client.reloadManifest(input, ReloadMode.WHEN_APPROVED);
        client.refresh();
        System.out.println(diff.desiredHash() + " " + reader.info().pendingApproval());
    }
}
```

- Client、Project、Agent 的 `status()` 都只讀本機。Client 的 items 是各專案，Project 的 items 是各需求。用 `unavailableItems()`、`notReadyItems()` 找出尚未達標的必要項目。整體等待只含 required 需求，沒有必要需求時仍等身分與比對成功。逾時、關閉或確定無法恢復回 false，可查 `lastError()`。等待遭中斷會拋出 InterruptedException。
- `isOnline()` 僅在 online 為真。確認離線為 offline，失去證據為 unknown。`waitUntilAvailable` 允許忙碌但仍可排隊。`waitUntilReady` 要求在線且可立即執行。預設 REQUIRE_ONLINE，改 ALLOW_QUEUE 仍須快照明示 allowQueue 和 available。額滿、撤銷或快照逾期都會阻擋送件。
- [心跳時間線](../../docs/requirements/consumer-registration/heartbeat.md)以 STANDARD 10 秒、REALTIME 5 秒或 BACKGROUND 30 秒為基準，抖動 ±10%。失敗退避 5、10、20、40、60 秒，遵守服務端下限與 Retry-After。一次失敗為 DEGRADED，超過連線期限為 DISCONNECTED。健康證據最多 30 秒，快照最多 90 秒，均扣除往返時間。
- `refresh()` 等待同一專案共用的更新，失敗拋出 CorgiApiException，換版或關閉取消進行中的更新。DISCOVER 使用 GET，304 只更新通訊時間。有宣告時用 POST availability/query 傳名稱、需求摘要及指定版，HYBRID 加入探索。沒有 Agent 的 Manifest 無法組成合法 Query，改以唯讀握手重驗，不重送申請。
- 訂閱回傳可關閉的物件。背景事件有 connectionChanged、projectStatusChanged、agentStatusChanged、registrationChanged、bindingChanged，以及 online、offline、available、unavailable。只在狀態變動時通知，事件含時間與前後快照，第一次觀測的 before 可為 null。回呼在獨立執行緒依序執行。
- `project.reloadManifest(input)` 預設 WHEN_APPROVED，單專案可直接呼叫 Client。先離線驗證，失敗保留原設定。Diff 列出摘要與新增、變更、移除的名稱，資源索引改變時列入所有共同需求。每個需求獨立切換，透過 `info()` 查看 activeRevision、desiredRevision、pendingApproval。尚未取得新版版號時 desiredRevision 可為 null。等待期間分輪查詢新舊 Manifest，每輪至多一次，原證據過期仍須停止送件。IMMEDIATE 立即停止使用舊需求，待審期間不降版。切換不重播工作。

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

- `send`、`sendMessage` 以 Workspace Key 呼叫 `POST /v1/projects/{正式 ID}/messages:send`。SDK 原子擷取同一份快照的 name、bindingId、bindingRevision，有 Manifest 時附 manifestHash。input 限單一文字或物件，不接受 A2A 組態、多段內容或單次權杖覆寫。省略 messageId 會產生 UUID。
- `streamMessage` 使用 `messages:stream`，每筆 SSE data 是一個 Task。用 `getId()`、`getContextId()`、`getState()` 和 `getOutput()` 取得原生欄位。status 保留服務端字串。`sendAndWait` 讀到串流結束並回傳最後一筆 Task，空串流拋出 missing_task。關閉串流會停止讀取，關閉 Client 也會釋放原生串流。
- 用原專案、原身分與送件時的需求名建立的 `agent` 查詢或取消串流任務。`agent.getTask(taskId)` 需 read，呼叫 `GET /v1/projects/{project}/requirements/{name}/tasks/{taskId}`。`agent.cancelTask(taskId)` 需 cancel，以 POST 向同一路徑加上 `:cancel` 送出 `{}`，不自動重試。兩者直接回傳 `Task`，取消中可能回 `cancelling`。關閉串流不會取消任務。失敗時可從 `CorgiApiException` 取得錯誤碼與 traceId。獨立 A2A 仍使用代理的 HTTP 介面。
- 收到要求補件的任務時，在同一 Client 的同一專案與需求呼叫 `agent.resumeInput(task.getId(), task.getContextId(), data)`，data 為 Map。串流補件可在 request.getMessage() 設定原 taskId 和 contextId。兩者都需 resume 權限，使用原配給 ID 和版本。提供 contextId 但省略 taskId 會建立新工作，Gateway 重新驗證相容性。
- 每個專案在記憶體各保留最近 10,000 筆任務和明確指定的訊息識別碼。重連或紀錄淘汰後，未知任務拒絕續行。相同 messageId 重送須維持主體、輸入、Context 和配給版，由 Gateway 最終驗證。SDK 不會改用發布別名。遇 version_mismatch 或 resource_revoked 時停止使用該版，確認管理決策後再送新工作。

[可執行範例](examples/NativeMessages.java) 使用 DISCOVER，需 discover，送件另需 invoke。從儲存庫根目錄執行，先從外部注入 CORGI_ENDPOINT 與 CORGI_API_KEY，將 demo、reader 換成已授權專案和需求。send 和 stream 會送出新工作。get 和 cancel 使用串流印出的任務 ID。範例假設應用程式以 input_required 表示待補件，設定 CORGI_EXAMPLE_ANSWER 才會在 send 模式補送 answer。

```sh
cd sdks/java
mvn compile dependency:build-classpath -Dmdep.outputFile=target/classpath
java -cp "target/classes:$(cat target/classpath)" examples/NativeMessages.java send demo reader "摘要"
java -cp "target/classes:$(cat target/classpath)" examples/NativeMessages.java stream demo reader "摘要"
java -cp "target/classes:$(cat target/classpath)" examples/NativeMessages.java get demo reader TASK_ID
java -cp "target/classes:$(cat target/classpath)" examples/NativeMessages.java cancel demo reader TASK_ID
```

### 重試、取消與錯誤

- `timeout` 預設及上限為 5 秒。顯式 plan 和 register 的握手和申請各最多嘗試 3 次，`maxAttempts(1)` 關閉重試。暫時傳輸錯誤及可重試的 429、502–504 使用相同身分與內容，退避預設 5、10 秒，與 Retry-After 及錯誤內的 retryAfter 秒數取最大值。可用 `backoff(start, cap)` 調整。一般讀取和原生非串流送件另用 `retryPolicy`。
- `messages:send`（含補件）遇暫時網路中斷或可重試的 429、502–504，預設初次後最多再試 3 次。退避依序為 200、400、800 毫秒，每次與標頭 `Retry-After`、正文 `error.retryAfter` 秒數取最長。用 `options.retryPolicy(RetryPolicy.noRetry())` 可一併關閉送件與讀取重試。
- 每次重試沿用原憑證、專案及完整請求本文，包含自動產生或指定的 messageId、Context、輸入、配給 ID 和版本。執行緒中斷、關閉 Client、權限失效、衝突、撤銷或退避期間換版都會停止重試。串流（含 `sendAndWait`）與取消操作不自動重送，握手或心跳更新也不會觸發重送。
- `CorgiApiException` 提供 `getCategory()`、`getCode()`、`getMessage()`、`getReasons()`、`getActionRequired()`、`getTraceId()`、`isRetryable()`、`getRetryAfter()`（Duration）。可用 `getProblem()` 讀取原始結構化問題。
- 中斷 plan、register 或等待的執行緒會拋出 InterruptedException。取消等待不會關閉 Client。關閉 Client 會取消背景請求、重試與訂閱，已建立的申請仍由 Gateway 保存。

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

### 子專案政策

管理清單的選填欄位 `latestRejection` 只向可調整政策的工作區管理員提供最近一筆仍保留的建立拒絕時間 `at`（UTC）與錯誤碼 `code`。欄位省略時不能推定從未遭拒。

使用具名管理會話。查詢需 `settings.read`，兩項變更限具 `project.write` 的工作區管理員。使用正式母案 ID。以下分別調整母案設定與來源 Client 速率，兩項寫入獨立生效。

```java
var overview = admin.listSubprojects(ws, project);
var source = overview.clients().stream().filter(c -> c.accessClient().equals("ac_erp"))
        .findFirst().orElseThrow();
var policy = admin.updateSubprojectPolicy(ws, project, new CorgiAdminClient.SubprojectPolicy(
        overview.revision(), 120, source.accessClient(), true));
var rate = admin.updateSubprojectRateLimit(ws, source.accessClient(),
        new CorgiAdminClient.SubprojectRatePolicy(source.revision(), 15));
```

清單不分頁，含 `activeCount`、`pendingCount` 與各案時間，未使用的 `lastUsedAt` 為 null。母案未封存上限預設 100，來源 Client 跨 Key、跨母案每 60 秒預設可新增 10 筆，兩者皆須正整數。只改上限時最後兩欄同傳 null，只改建立權時上限傳 null。修訂初始為 1，寫入回 `revision` 和 `auditId`。409 先重讀確認，不自動重送。

### 固定 Agent 任務成功費預算

以具名管理員的登入工作階段讀取母案當月預算，再用讀到的版本設定硬上限。GET 需要 Workspace 的 `cost.read`，母案跨工作區彙總另需該 Workspace 的 `budget.write`。PUT 需要具名人員同時具備 Workspace 的 `cost.read` 與 `budget.write`，原因不可空白，最多 256 字。版本衝突回 409，請重讀並核對變更。

```java
var query = new CorgiAdminClient.TaskBudgetQuery("parent", parentId, "month", "TWD", null);
var current = admin.getTaskBudget(ws, query);
var saved = admin.putTaskBudget(ws, new CorgiAdminClient.PutTaskBudgetRequest(
        query.scope(), query.subjectId(), query.period(), query.currency(),
        "hard", "10000", current.version(), "核定母案月額度"));
```

- `scope` 選 `workspace`、`key`、`parent` 或 `child`，`subject_id` 依序填工作區 ID、來源 Key lineage、母案 ID 或子案 ID。母案池含母案自身，子案只計當地持有期間。只回彙總，明細查 `/v1/admin/costs`。主體 ID 須符合 `^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`。SDK 會在送出前拒絕非法 ID、超過 9223372036854775807 的上限及含空字元的原因。
- UTC 日或月（`day`、`month`）預設查當期，GET 可用 `at`（`Instant`，當期傳 `null`） 查歷史。幣別為三碼大寫英文字母。上限、已結算與預留金額均為最小貨幣單位的十進位字串，不換匯，與模型 micros 預算及遠端計量分開。
- 未設定時 `mode=none`、`limit_minor="0"`、`version=0`。`shadow` 只告警。`hard` 超額時原生 `messages:send` 回 409 `task_budget_exhausted`，缺價或幣別不符回 403 `task_price_unavailable`。A2A 兩者均回 403，由 `details` 的 `reason` 區分。從 `CorgiApiException.getCode()` 讀取錯誤碼，SDK 不重試，也不改變連線或 Agent 啟停狀態。

### 子案移轉管理

兩端各用具名 Workspace 管理員的 `CorgiAdminClient`，每端均須具備工作區 `project.write`。以下以當期子案正式 ID 預覽、申請，再由目標端獨立查詢並接受。

```java
var preview = source.previewSubprojectTransfer("alpha", childId);
var request = new CorgiAdminClient.TransferRequest("beta", "交由營運團隊管理",
        preview.epoch(), preview.revision(), false);
var pending = source.requestSubprojectTransfer("alpha", childId, request, requestId);
var item = target.listSubprojectTransfers("beta").stream()
        .filter(t -> t.transferId().equals(pending.transferId())).findFirst().orElseThrow();
var decision = new CorgiAdminClient.TransferDecision(item.epoch(), item.revision(), "確認接管");
var accepted = target.acceptSubprojectTransfer("beta", item.transferId(), decision);
```

- 從 `targets()` 選目標。最後一個布林值必填，false 等待決定，true 限 `canAcceptImmediately()` 內的工作區。申請鍵沿用 Java 建案規則，建議傳 UUID 字串。逾時重送須保留原鍵與本文。理由須含非空白字元，最多 500 字。
- 目標可改用 `rejectSubprojectTransfer`，來源可用 `cancelSubprojectTransfer`，參數依序為操作端工作區、移轉 ID 與決定。所有 POST 回 `Transfer`，保留申請時的 epoch 和 revision。待決的 decisionReason 為空字串。相同操作者以相同決定、理由和版本重送可取得原結果。
- 目標從清單中取得 `TransferStatus.ACCEPTED` 的 `projectId()`，以現行單案或批次 API 重新配給。更名與封存權重設為關閉。
- 透過 `CorgiApiException.getStatusCode()` 和 `getCode()` 區分錯誤。409 `revision_conflict` 需重讀確認，`idempotency_conflict` 檢查同鍵異內容，`invalid_state` 檢查既有申請。401 重新登入，403 確認管理權，404 `project_inaccessible` 包含錯端與舊投影。SDK 不自動重送決定。

### 子案授權與管理操作

使用獨立的 `CorgiAdminClient`。母案的 `subprojectAccessImpact(ws, parentId, accessClient)` 回傳逐案的衍生、獨立與明拒狀態。子案用 `listSubprojectAccess(ws, childId)` 查詢完整 Grant。

```java
var grant = admin.createSubprojectAccess(ws, childId, new CorgiAdminClient.CreateGrant(
        ws, "ac_audit", childRevision, true, false, false, false, "核准查核"));
// 工作完成後撤回獨立授權
admin.updateSubprojectAccess(ws, childId, grant.grantId(), new CorgiAdminClient.UpdateGrant(
        grant.revision(), false, false, false, false, "結束查核"));
```

新增使用子案修訂並將其加一。更新使用授權修訂，僅增加授權修訂。四個旗標依序為 independent、denied、rename、archive，每次完整傳入。明拒優先，關閉獨立授權仍可能保有衍生存取。管理員另可用 `renameSubproject(ws, childId, name, revision)` 與 `archiveSubproject(ws, childId, reason, revision)`，成功回最新摘要。

### 單案配給與啟用

在子案現屬工作區使用有 `binding.manage` 的具名工作區管理員會話。先以空清單預覽，從 `publications()` 選當地已啟用版本，依子案需求名稱提出變更。以下的 `revision` 取自管理清單的子案列。

```java
var initial = admin.previewSubprojectBindings(ws, new CorgiAdminClient.BindingPlan(childId, revision, List.of()));
var pub = initial.publications().stream().filter(p -> p.alias().equals("compose")).findFirst().orElseThrow();
var change = new CorgiAdminClient.BindingChange("writer", pub.publicationId(), pub.publicationRevision(), true);
var plan = new CorgiAdminClient.BindingPlan(childId, revision, List.of(change));
var preview = admin.previewSubprojectBindings(ws, plan);
// 顯示 proposed 與 missing，待管理員確認後才執行
var applied = admin.applySubprojectBindings(ws, plan, preview.previewHash());
System.out.println(applied.auditId());
```

每次限一案、最多 100 個需求。確認時變更清單不可空，首次明確設定 `enabled=true` 才啟用新案。409 `revision_conflict` 須重讀並再次確認，`invalid_state` 先檢查需求及當地資源。

### 批次配給與獨立來源

單案與批次共用 `BindingPlan`。省略第四個參數時配置建立者。傳入 `new CorgiAdminClient.BindingPlan(childId, revision, changes, "ac_audit")` 可為同工作區已獨立授權的另一來源配置，只能看到該來源與建立者核准需求的交集，配給分開保存。

```java
var items = List.of(new CorgiAdminClient.BatchItem(planA, true),
                    new CorgiAdminClient.BatchItem(planB, false));
var preview = admin.previewSubprojectBindingBatch(ws, items);
// 逐列核對預覽，全部成功且確認後才提交
if (preview.results().stream().allMatch(r -> r.error() == null)) {
    var applied = admin.applySubprojectBindingBatch(ws, items, preview);
    for (var row : applied.results()) {
        if (row.error() != null) System.out.println(row.index() + " " + row.error().code());
    }
}
```

每批 1–100 個不重複的子案，明確指定 `activate`。false 將所選配給存為停用，true 才依各項 enabled 啟用。未選配給與手動暫停維持不變，`activated()` 為目前儲存值。套用沿用預覽的 batchId 與逐列 previewHash。HTTP 200 仍可能部分失敗，成功列修訂加一，失權回 `project_inaccessible`，版本衝突回 `revision_conflict`。僅重讀失敗列並重新預覽、確認，避免重送成功列。完整流程見 [SP3 範例](../../examples/subproject/java/README.md)。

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

從儲存庫根目錄執行 `mvn -f sdks/java/pom.xml test`。JUnit 使用 loopback HTTP 伺服器和可控單調時鐘驗證狀態期限、條件請求、等待取消、換版競態、物件握手、逐項申請、固定版本續行、原生串流、重試取消、管理契約與標準 A2A。實際 Gateway 授權與跨語言去重另行驗收。

Corgi 模式只接受同源、同部署前綴的 `/artifacts/download`，且查詢字串必須含唯一的 `project`，值為目前專案正式 ID。將 Gateway 提供的簽章網址原樣傳入，勿自行組合或替換參數。

單案配給的 `publications` 只列當地 Agent。受管 Agent 隨發布版本回傳 `providerId` 和 `modelId`，供管理員在核准前核對。Group 不可作為子案配給目標。
