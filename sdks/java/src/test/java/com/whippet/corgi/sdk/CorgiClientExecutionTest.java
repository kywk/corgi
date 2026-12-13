package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.*;

class CorgiClientExecutionTest {
    private static final ObjectMapper MAPPER = HttpTransport.createObjectMapper();

    private HttpServer server;
    private String baseUrl;

    @BeforeEach
    void setUp() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.start();
        baseUrl = "http://127.0.0.1:" + server.getAddress().getPort();
    }

    @AfterEach
    void tearDown() {
        if (server != null) {
            server.stop(0);
        }
    }

    @Test
    void enforcesHttpsByDefault() {
        IllegalArgumentException ex = assertThrows(
                IllegalArgumentException.class,
                () -> CorgiClient.builder().baseUrl("http://gateway.example.invalid").token("tok").build());
        assertTrue(ex.getMessage().contains("HTTPS"));
    }

    @Test
    void listAgentsPaginatesWithCursorAndBearer() {
        List<String> seenQueries = new CopyOnWriteArrayList<>();
        List<String> seenAuth = new CopyOnWriteArrayList<>();
        server.createContext("/v1/agents", exchange -> {
            seenQueries.add(exchange.getRequestURI().getRawQuery());
            seenAuth.add(exchange.getRequestHeaders().getFirst("Authorization"));
            String query = exchange.getRequestURI().getRawQuery();
            String body = (query == null)
                    ? "{\"items\":[{\"alias\":\"notes-summary\",\"card_url\":\"" + baseUrl
                            + "/agents/notes-summary/.well-known/agent-card.json\"}],\"next_cursor\":\"page-2\"}"
                    : "{\"items\":[{\"alias\":\"doc-draft\",\"card_url\":\"" + baseUrl
                            + "/agents/doc-draft/.well-known/agent-card.json\"}]}";
            sendJson(exchange, 200, body);
        });

        CorgiClient client = CorgiClient.builder()
                .baseUrl(baseUrl)
                .token("service-key-1")
                .allowInsecureHttp(true)
                .build();

        AgentListPage first = client.listAgents();
        assertEquals(1, first.getItems().size());
        assertEquals("notes-summary", first.getItems().get(0).getAlias());
        assertEquals("page-2", first.getNextCursor());

        AgentListPage second = client.listAgents(first.getNextCursor());
        assertEquals(1, second.getItems().size());
        assertEquals("doc-draft", second.getItems().get(0).getAlias());
        assertNull(second.getNextCursor());

        assertEquals(List.of("Bearer service-key-1", "Bearer service-key-1"), seenAuth);
        assertNull(seenQueries.get(0));
        assertEquals("cursor=page-2", seenQueries.get(1));
    }

    @Test
    void discoverCardSendsNoA2AVersionAndValidatesSameOrigin() {
        AtomicReference<String> seenA2AVersion = new AtomicReference<>();
        AtomicReference<String> seenAccept = new AtomicReference<>();
        AtomicReference<String> seenAuth = new AtomicReference<>();

        server.createContext("/agents/notes/.well-known/agent-card.json", exchange -> {
            seenA2AVersion.set(exchange.getRequestHeaders().getFirst("A2A-Version"));
            seenAccept.set(exchange.getRequestHeaders().getFirst("Accept"));
            seenAuth.set(exchange.getRequestHeaders().getFirst("Authorization"));
            String card = """
                    {
                      "name": "Notes Summary",
                      "capabilities": {"streaming": true},
                      "supportedInterfaces": [
                        {"url": "%s/agents/notes/a2a", "protocolBinding": "JSONRPC", "protocolVersion": "1.0"},
                        {"url": "%s/agents/notes/http", "protocolBinding": "HTTP+JSON", "protocolVersion": "1.0"}
                      ]
                    }
                    """.formatted(baseUrl, baseUrl);
            sendJson(exchange, 200, card);
        });

        CorgiClient client = CorgiClient.builder()
                .token("svc-token")
                .allowInsecureHttp(true)
                .build();

        AgentClient agent = client.fromCardUrl(baseUrl + "/agents/notes/.well-known/agent-card.json");
        AgentCard card = agent.discoverCard();

        assertEquals("Notes Summary", card.getName());
        assertTrue(card.getCapabilities().isStreaming());
        assertEquals(baseUrl + "/agents/notes/http", agent.getHttpBaseUri().toString());
        assertNull(seenA2AVersion.get(), "discoverCard must NOT send A2A-Version header");
        assertEquals("application/json", seenAccept.get());
        assertEquals("Bearer svc-token", seenAuth.get());
    }

    @Test
    void discoverCardRejectsCrossOriginAndUserInfoInterfaces() {
        server.createContext("/agents/evil/.well-known/agent-card.json", exchange -> {
            String card = """
                    {
                      "name": "Evil",
                      "supportedInterfaces": [
                        {"url": "http://evil.example:9999/http", "protocolBinding": "HTTP+JSON", "protocolVersion": "1.0"}
                      ]
                    }
                    """;
            sendJson(exchange, 200, card);
        });
        server.createContext("/agents/userinfo/.well-known/agent-card.json", exchange -> {
            String card = """
                    {
                      "name": "UserInfo",
                      "supportedInterfaces": [
                        {"url": "http://user:pass@127.0.0.1:%d/agents/userinfo/http", "protocolBinding": "HTTP+JSON", "protocolVersion": "1.0"}
                      ]
                    }
                    """.formatted(server.getAddress().getPort());
            sendJson(exchange, 200, card);
        });

        CorgiClient client = CorgiClient.builder().token("tok").allowInsecureHttp(true).build();

        AgentClient evil = client.fromCardUrl(baseUrl + "/agents/evil/.well-known/agent-card.json");
        assertThrows(SecurityException.class, evil::discoverCard);

        AgentClient userInfo = client.fromCardUrl(baseUrl + "/agents/userinfo/.well-known/agent-card.json");
        assertThrows(IllegalArgumentException.class, userInfo::discoverCard);
    }

    @Test
    void sendMessageGeneratesFixedUuidAndReusesAcrossRetryAfterAnd503() {
        AtomicInteger attempts = new AtomicInteger();
        List<String> seenMessageIds = new CopyOnWriteArrayList<>();
        List<Duration> slept = new CopyOnWriteArrayList<>();
        AtomicReference<String> seenVersion = new AtomicReference<>();
        AtomicReference<String> seenContentType = new AtomicReference<>();
        AtomicReference<String> seenAccept = new AtomicReference<>();

        server.createContext("/agents/notes/http/message:send", exchange -> {
            int n = attempts.incrementAndGet();
            seenVersion.set(exchange.getRequestHeaders().getFirst("A2A-Version"));
            seenContentType.set(exchange.getRequestHeaders().getFirst("Content-Type"));
            seenAccept.set(exchange.getRequestHeaders().getFirst("Accept"));
            String reqBody = new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8);
            JsonNode root = MAPPER.readTree(reqBody);
            seenMessageIds.add(root.path("message").path("messageId").asText());

            if (n == 1) {
                exchange.getResponseHeaders().add("Retry-After", "2");
                sendJson(exchange, 429, "{\"error\":{\"code\":\"rate_limited\",\"message\":\"slow down\"}}");
                return;
            }
            if (n == 2) {
                sendJson(exchange, 503, "{\"error\":{\"code\":\"unavailable\",\"message\":\"try again\"}}");
                return;
            }
            sendJson(exchange, 200, """
                    {"task":{"id":"task-1","contextId":"ctx-1","status":{"state":"TASK_STATE_COMPLETED"}}}
                    """);
        });

        CorgiClient client = CorgiClient.builder()
                .baseUrl(baseUrl)
                .token("tok")
                .allowInsecureHttp(true)
                .retryPolicy(RetryPolicy.builder().maxAttempts(3).initialDelay(Duration.ofMillis(50)).build())
                .sleeper(slept::add)
                .build();

        SendMessageResponse resp = client.agent("notes").sendMessage(
                SendMessageRequest.ofData(Map.of("text", "hello")));

        assertEquals("task-1", resp.getTask().getId());
        assertEquals(3, attempts.get());
        assertEquals(3, seenMessageIds.size());
        assertDoesNotThrow(() -> UUID.fromString(seenMessageIds.get(0)));
        assertEquals(seenMessageIds.get(0), seenMessageIds.get(1));
        assertEquals(seenMessageIds.get(1), seenMessageIds.get(2));
        assertEquals(Duration.ofSeconds(2), slept.get(0), "429 Retry-After must be respected");
        assertEquals("1.0", seenVersion.get());
        assertEquals("application/a2a+json", seenContentType.get());
        assertEquals("application/a2a+json", seenAccept.get());
    }

    @Test
    void sendAndWaitPollsUntilTerminalOrInputRequiredAndSupportsResumeAndCancel() {
        AtomicInteger pollCount = new AtomicInteger();
        AtomicReference<String> resumedBody = new AtomicReference<>();
        AtomicReference<String> cancelBody = new AtomicReference<>();

        server.createContext("/agents/notes/http/message:send", exchange -> {
            String reqBody = new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8);
            JsonNode node = MAPPER.readTree(reqBody);
            if (node.path("message").hasNonNull("taskId")) {
                resumedBody.set(reqBody);
                sendJson(exchange, 200, """
                        {"task":{"id":"task-42","contextId":"ctx-42","status":{"state":"TASK_STATE_COMPLETED"}}}
                        """);
            } else {
                sendJson(exchange, 200, """
                        {"task":{"id":"task-42","contextId":"ctx-42","status":{"state":"TASK_STATE_SUBMITTED"}}}
                        """);
            }
        });
        server.createContext("/agents/notes/http/tasks/task-42", exchange -> {
            String path = exchange.getRequestURI().getPath();
            if (path.endsWith(":cancel")) {
                cancelBody.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
                sendJson(exchange, 200, """
                        {"id":"task-42","contextId":"ctx-42","status":{"state":"TASK_STATE_CANCELED"}}
                        """);
                return;
            }
            int c = pollCount.incrementAndGet();
            if (c == 1) {
                sendJson(exchange, 200, """
                        {"id":"task-42","contextId":"ctx-42","status":{"state":"TASK_STATE_WORKING"}}
                        """);
            } else {
                sendJson(exchange, 200, """
                        {"id":"task-42","contextId":"ctx-42","status":{"state":"TASK_STATE_INPUT_REQUIRED"}}
                        """);
            }
        });

        List<Duration> pollDelays = new ArrayList<>();
        CorgiClient client = CorgiClient.builder()
                .token("svc-token")
                .allowInsecureHttp(true)
                .pollInterval(Duration.ofMillis(100))
                .sleeper(pollDelays::add)
                .build();

        AgentClient agent = client.fromHttpBaseUrl(baseUrl + "/agents/notes/http");
        Task waiting = agent.sendAndWait(SendMessageRequest.ofData(Map.of("text", "draft")));
        assertEquals(TaskState.TASK_STATE_INPUT_REQUIRED, waiting.getState());
        assertEquals(2, pollCount.get());
        assertEquals(2, pollDelays.size());
        assertTrue(pollDelays.get(1).toMillis() >= pollDelays.get(0).toMillis());

        SendMessageResponse resumed = agent.resumeInput("task-42", "ctx-42", Map.of("text", "extra info"));
        assertEquals(TaskState.TASK_STATE_COMPLETED, resumed.getTask().getState());
        assertNotNull(resumedBody.get());
        assertTrue(resumedBody.get().contains("\"taskId\":\"task-42\""));
        assertTrue(resumedBody.get().contains("\"contextId\":\"ctx-42\""));
        assertTrue(resumedBody.get().contains("\"extra info\""));

        Task canceled = agent.cancelTask("task-42");
        assertEquals(TaskState.TASK_STATE_CANCELED, canceled.getState());
        assertEquals("{}", cancelBody.get());
    }

    @Test
    void listTasksAndPerRequestDelegatedTokenOverride() {
        AtomicReference<String> seenQuery = new AtomicReference<>();
        AtomicReference<String> seenAuth = new AtomicReference<>();

        server.createContext("/agents/notes/http/tasks", exchange -> {
            seenQuery.set(exchange.getRequestURI().getRawQuery());
            seenAuth.set(exchange.getRequestHeaders().getFirst("Authorization"));
            sendJson(exchange, 200, """
                    {
                      "tasks": [{"id":"t-1","contextId":"chat-1","status":{"state":"TASK_STATE_COMPLETED"}}],
                      "nextPageToken": "tok-2",
                      "pageSize": 10,
                      "totalSize": 1
                    }
                    """);
        });

        CorgiClient client = CorgiClient.builder()
                .baseUrl(baseUrl)
                .token("default-service-token")
                .allowInsecureHttp(true)
                .build();

        TaskListPage page = client.agent("notes").listTasks(
                ListTasksQuery.builder()
                        .contextId("chat-1")
                        .status(TaskState.TASK_STATE_COMPLETED)
                        .pageSize(10)
                        .includeArtifacts(true)
                        .build(),
                RequestOptions.withToken("delegated-user-jwt"));

        assertEquals(1, page.getTasks().size());
        assertEquals("tok-2", page.getNextPageToken());
        assertEquals("Bearer delegated-user-jwt", seenAuth.get());
        assertTrue(seenQuery.get().contains("contextId=chat-1"));
        assertTrue(seenQuery.get().contains("status=TASK_STATE_COMPLETED"));
        assertTrue(seenQuery.get().contains("pageSize=10"));
        assertTrue(seenQuery.get().contains("includeArtifacts=true"));
    }

    @Test
    void downloadArtifactValidatesSameOriginPreservesSignatureAndRejectsRedirect() {
        AtomicReference<String> seenQuery = new AtomicReference<>();
        AtomicReference<List<String>> seenAuthHeaders = new AtomicReference<>();

        server.createContext("/artifacts/download", exchange -> {
            seenQuery.set(exchange.getRequestURI().getRawQuery());
            seenAuthHeaders.set(exchange.getRequestHeaders().get("Authorization"));
            exchange.getResponseHeaders().add("Content-Type", "application/pdf");
            exchange.getResponseHeaders().add("Content-Disposition", "attachment; filename=\"report.pdf\"");
            byte[] data = "PDF-BINARY-CONTENT".getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(200, data.length);
            try (OutputStream os = exchange.getResponseBody()) {
                os.write(data);
            }
        });
        server.createContext("/artifacts/redirect", exchange -> {
            exchange.getResponseHeaders().add("Location", "http://evil.example/steal");
            exchange.sendResponseHeaders(302, -1);
            exchange.close();
        });

        CorgiClient client = CorgiClient.builder()
                .baseUrl(baseUrl)
                .token("svc-key")
                .allowInsecureHttp(true)
                .build();
        AgentClient agent = client.agent("notes");

        ArtifactDownload dl = agent.downloadArtifact(
                baseUrl + "/artifacts/download?id=art-1&exp=1700000000&sig=abc123");
        assertArrayEquals("PDF-BINARY-CONTENT".getBytes(StandardCharsets.UTF_8), dl.getData());
        assertEquals("application/pdf", dl.getContentType());
        assertEquals("attachment; filename=\"report.pdf\"", dl.getContentDisposition());
        assertEquals("id=art-1&exp=1700000000&sig=abc123", seenQuery.get());
        assertEquals(List.of("Bearer svc-key"), seenAuthHeaders.get());

        // Cross-origin download must be rejected before any HTTP call
        assertThrows(
                SecurityException.class,
                () -> agent.downloadArtifact("http://other-host.invalid:8080/artifacts/download?sig=abc"));

        // Redirects must never be followed
        CorgiApiException redirectEx = assertThrows(
                CorgiApiException.class,
                () -> agent.downloadArtifact(baseUrl + "/artifacts/redirect?sig=abc"));
        assertEquals(302, redirectEx.getStatusCode());
        assertEquals("redirect_rejected", redirectEx.getCode());
    }

    private static void sendJson(HttpExchange exchange, int status, String json) throws IOException {
        byte[] bytes = json.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().add("Content-Type", "application/json");
        exchange.sendResponseHeaders(status, bytes.length);
        try (OutputStream os = exchange.getResponseBody()) {
            os.write(bytes);
        }
    }
}
