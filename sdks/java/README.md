# Corgi Java SDK

Corgi Web 後端消費端官方 Java SDK（`com.whippet.corgi:corgi-sdk`），針對 Java 17+ 設計，提供標準 **A2A 1.0 HTTP+JSON** 執行面封裝與嚴格隔離的 **管理面（`com.whippet.corgi.sdk.admin`）** 治理用戶端。

## 設計特色

- **極簡依賴**：直接使用 JDK 標準庫 `java.net.http.HttpClient`，僅引入 Jackson（`jackson-databind`、`jackson-datatype-jsr310`）處理 JSON 與時間型別。
- **保留抽換後路**：執行面除支援 Corgi 的 `/v1/agents` 目錄與 `agent(alias)` 外，亦可透過 `fromCardUrl(...)` 或 `fromHttpBaseUrl(...)` 直接綁定任何標準 A2A 1.0 服務。
- **安全預設**：
  - 預設 `HttpClient.Redirect.NEVER`，禁止自動跟隨 HTTP 重導向。
  - 預設強制 HTTPS，且驗證 Agent Card 介面與大檔下載網址必須與信任基底同源（scheme + host + port、禁止 `userInfo`）。本地測試可顯式設定 `allowInsecureHttp(true)`。
- **冪等重試與兩層錯誤模型**：
  - `sendMessage` 未指定 `messageId` 時自動產生 UUID v4，並在該次呼叫重試中固定重用。
  - 僅對 `GET` 與具固定 `messageId` 的 `sendMessage` 在 `429`（遵守整數秒 `Retry-After`）、`502`/`503`/`504` 或暫時性連線錯誤時重試；絕不對 `400`/`401`/`403`/`404`/`409` 或 A2A `-32602` 重試；串流不自動重送。
  - 統一拋出 unchecked `CorgiApiException`，同時解析 Corgi `{"error":{"code","message"}}` 與 A2A 錯誤回應。

## 安裝（Maven）

需要 Java 17 或更新版本：

```xml
<dependency>
    <groupId>com.whippet.corgi</groupId>
    <artifactId>corgi-sdk</artifactId>
    <version>0.1.0-SNAPSHOT</version>
</dependency>
```

## 快速上手（執行面）

### 1. 使用 Project Key 或靜態權杖送件與等待結果

```java
import com.whippet.corgi.sdk.*;
import java.util.Map;

CorgiClient client = CorgiClient.builder()
        .baseUrl("https://gateway.example.invalid/corgi")
        .token(System.getenv("CORGI_ACCESS_TOKEN"))
        .build();

// 探索授權目錄（選用）
AgentListPage page = client.listAgents();

// 綁定發布別名並送件等待
AgentClient agent = client.agent("notes-summary");
Task task = agent.sendAndWait(SendMessageRequest.ofData(Map.of("text", "週五完成報告")));

if (TaskState.TASK_STATE_INPUT_REQUIRED.equals(task.getState())) {
    // 補件續行：沿用原 taskId + contextId，自動產生新 messageId
    SendMessageResponse resumed = agent.resumeInput(
            task.getId(),
            task.getContextId(),
            Map.of("text", "補充資訊：限一段"));
    task = resumed.getTask();
}
```

### 2. 不依賴 `/v1/agents` 的標準 A2A 1.0 綁定

```java
CorgiClient portable = CorgiClient.builder()
        .token(System.getenv("CORGI_ACCESS_TOKEN"))
        .build();

// 從名片 URL 探索（自動驗證同源與 HTTPS）
AgentClient byCard = portable.fromCardUrl(
        "https://gateway.example.invalid/corgi/agents/notes-summary/.well-known/agent-card.json");
AgentCard card = byCard.discoverCard();

// 或直接綁定可信 HTTP+JSON 基底（略過讀名片）
AgentClient byHttp = portable.fromHttpBaseUrl(
        "https://gateway.example.invalid/corgi/agents/notes-summary/http");
```

### 3. SSE 串流與任務訂閱

```java
try (EventStream stream = agent.streamMessage(SendMessageRequest.ofData(Map.of("text", "摘要這份文件")))) {
    for (StreamEvent event : stream) {
        switch (event.getKind()) {
            case TASK -> System.out.println("Task: " + event.getTask().getId());
            case ARTIFACT_UPDATE -> System.out.println("Artifact: " + event.getArtifactUpdate().getArtifact().getArtifactId());
            case STATUS_UPDATE -> System.out.println("State: " + event.getStatusUpdate().getStatus().getState());
            case MESSAGE -> System.out.println("Message received");
        }
    }
}

// 斷線重連時先以 getTask 確認未終止，再呼叫 subscribeTask(taskId)
try (EventStream sub = agent.subscribeTask("task-123")) {
    for (StreamEvent event : sub) {
        // 處理事件
    }
}
```

### 4. 大檔下載

```java
ArtifactDownload download = agent.downloadArtifact(signedDownloadUrl);
byte[] bytes = download.getData();
String contentType = download.getContentType();
String disposition = download.getContentDisposition();
```

### 5. OAuth 憑證與委派權杖

- **服務對服務（`client_credentials`）**：使用執行緒安全的 `OAuthClientCredentialsProvider`，內建快取並於到期前 30 秒自動續期。

```java
TokenProvider oauth = OAuthClientCredentialsProvider.builder()
        .tokenUrl("https://idp.example/oauth/token")
        .clientId("notes-web")
        .clientSecret(System.getenv("OAUTH_CLIENT_SECRET"))
        .scope("discover invoke read resume cancel")
        .build();

CorgiClient client = CorgiClient.builder()
        .baseUrl("https://gateway.example.invalid/corgi")
        .tokenProvider(oauth)
        .build();
```

- **使用者委派（`authorization_code`）**：透過 `RequestOptions` 覆寫單次請求的 Bearer 權杖與逾時。

```java
TaskListPage tasks = agent.listTasks(
        ListTasksQuery.builder().contextId("chat-1").pageSize(20).build(),
        RequestOptions.builder()
                .token(userDelegatedAccessToken)
                .timeout(Duration.ofSeconds(15))
                .build());
```

## 管理面（`com.whippet.corgi.sdk.admin`）

管理面 API 與執行面嚴格隔離，專供自動化佈建、消費端登錄與 Project Key 治理使用，支援 Bearer 憑證或 Session Cookie（自動擷取並附帶 `gateway_admin_session`）。

```java
import com.whippet.corgi.sdk.admin.*;
import java.util.List;

CorgiAdminClient admin = CorgiAdminClient.builder()
        .baseUrl("https://gateway.example.invalid/corgi")
        .origin("https://admin.example.invalid")
        .build();

// LDAP 或 Bootstrap Token 登入，自動保存 gateway_admin_session Cookie
AdminSession session = admin.loginWithLdap("operator", System.getenv("ADMIN_PASSWORD"));

// 登錄或更新消費端授權
ConsumerView consumer = admin.putConsumer(
        "ws-notes",
        "pr-notes",
        "notes-web",
        ConsumerGrant.builder()
                .issuer("https://idp.example")
                .clientId("notes-web")
                .enabled(true)
                .actions(List.of("discover", "invoke", "read", "resume", "cancel"))
                .targets(List.of("notes-summary"))
                .build());

// 非正式環境核發與輪替 Project Key
IssuedKey issued = admin.createKey("ws-notes", "pr-notes", CreateKeyRequest.builder()
        .name("notes-dev")
        .environment("non_prod")
        .ownerActorId("actor-1")
        .owningTeam("notes")
        .build());
String oneTimeToken = issued.getToken();

// 正式環境 Key 申請、核准與領取
KeyRequest req = admin.createKeyRequest("ws-notes", "pr-notes", CreateKeyRequestInput.builder()
        .name("notes-prod")
        .environment("prod")
        .ownerActorId("actor-1")
        .owningTeam("notes")
        .description("Production backend key")
        .build());

admin.logout();
```

## 測試與驗證

```bash
cd sdks/java
mvn test
```

使用 JUnit 5 與 JDK 內建 `com.sun.net.httpserver.HttpServer` 驗證所有執行面與管理面契約、同源與重導向拒絕、`429 Retry-After`、固定 `messageId` 去重重試、SSE 串流與訂閱、OAuth 自動續期、委派權杖與兩層錯誤解析。
