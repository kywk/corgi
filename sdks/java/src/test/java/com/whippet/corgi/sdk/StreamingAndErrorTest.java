package com.whippet.corgi.sdk;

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
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.*;

class StreamingAndErrorTest {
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
    void streamMessageParsesInitialTaskArtifactUpdateAndStatusUpdate() throws Exception {
        AtomicReference<String> seenAccept = new AtomicReference<>();
        server.createContext("/agents/notes/http/message:stream", exchange -> {
            seenAccept.set(exchange.getRequestHeaders().getFirst("Accept"));
            String sse = """
                    : keep-alive

                    data: {"task":{"id":"t-1","contextId":"c-1","status":{"state":"TASK_STATE_WORKING"}}}

                    data: {"artifactUpdate":{"taskId":"t-1","contextId":"c-1","lastChunk":true,"artifact":{"artifactId":"art-1","parts":[{"data":{"summary":"done"}}]}}}

                    data: {"statusUpdate":{"taskId":"t-1","contextId":"c-1","status":{"state":"TASK_STATE_COMPLETED"}}}

                    """;
            byte[] bytes = sse.getBytes(StandardCharsets.UTF_8);
            exchange.getResponseHeaders().add("Content-Type", "text/event-stream");
            exchange.sendResponseHeaders(200, bytes.length);
            try (OutputStream os = exchange.getResponseBody()) {
                os.write(bytes);
            }
        });

        A2aClient client = A2aClient.builder().token("tok").allowInsecureHttp(true).build();
        List<StreamEvent> events = new ArrayList<>();
        try (EventStream stream = client.fromHttpBaseUrl(baseUrl + "/agents/notes/http").streamMessage(SendMessageRequest.ofData(Map.of("text", "hi")))) {
            for (StreamEvent ev : stream) {
                events.add(ev);
            }
        }

        assertEquals("text/event-stream", seenAccept.get());
        assertEquals(3, events.size());
        assertEquals(StreamEvent.Kind.TASK, events.get(0).getKind());
        assertEquals("t-1", events.get(0).getTask().getId());

        assertEquals(StreamEvent.Kind.ARTIFACT_UPDATE, events.get(1).getKind());
        assertEquals("art-1", events.get(1).getArtifactUpdate().getArtifact().getArtifactId());
        assertEquals("done", events.get(1).getArtifactUpdate().getArtifact().getParts().get(0).getData().get("summary"));
        assertEquals(Boolean.TRUE, events.get(1).getArtifactUpdate().getLastChunk());

        assertEquals(StreamEvent.Kind.STATUS_UPDATE, events.get(2).getKind());
        assertEquals(TaskState.TASK_STATE_COMPLETED, events.get(2).getStatusUpdate().getStatus().getState());
    }

    @Test
    void subscribeTaskStreamsEventsAndNeverAutoRetriesStream() throws Exception {
        AtomicInteger streamAttempts = new AtomicInteger();
        server.createContext("/agents/notes/http/message:stream", exchange -> {
            streamAttempts.incrementAndGet();
            sendJson(exchange, 503, "{\"error\":{\"code\":\"unavailable\",\"message\":\"busy\"}}");
        });
        server.createContext("/agents/notes/http/tasks/t-9:subscribe", exchange -> {
            String sse = """
                    data: {"task":{"id":"t-9","contextId":"c-9","status":{"state":"TASK_STATE_WORKING"}}}

                    data: {"statusUpdate":{"taskId":"t-9","contextId":"c-9","status":{"state":"TASK_STATE_COMPLETED"}}}

                    """;
            byte[] bytes = sse.getBytes(StandardCharsets.UTF_8);
            exchange.getResponseHeaders().add("Content-Type", "text/event-stream");
            exchange.sendResponseHeaders(200, bytes.length);
            try (OutputStream os = exchange.getResponseBody()) {
                os.write(bytes);
            }
        });

        A2aClient client = A2aClient.builder()
                .token("tok")
                .allowInsecureHttp(true)
                .retryPolicy(RetryPolicy.builder().maxAttempts(3).initialDelay(Duration.ZERO).build())
                .build();

        CorgiApiException ex = assertThrows(
                CorgiApiException.class,
                () -> client.fromHttpBaseUrl(baseUrl + "/agents/notes/http").streamMessage(SendMessageRequest.ofText("hi")));
        assertEquals(503, ex.getStatusCode());
        assertEquals(1, streamAttempts.get(), "streamMessage must never auto-retry");

        List<StreamEvent> subEvents = new ArrayList<>();
        try (EventStream sub = client.fromHttpBaseUrl(baseUrl + "/agents/notes/http").subscribeTask("t-9")) {
            for (StreamEvent ev : sub) {
                subEvents.add(ev);
            }
        }
        assertEquals(2, subEvents.size());
        assertEquals(StreamEvent.Kind.TASK, subEvents.get(0).getKind());
        assertEquals(StreamEvent.Kind.STATUS_UPDATE, subEvents.get(1).getKind());
    }

    @Test
    void parsesCorgiAndA2AErrorsAndNeverRetriesNonRetryableCodes() {
        AtomicInteger calls400 = new AtomicInteger();
        AtomicInteger calls401 = new AtomicInteger();
        AtomicInteger calls403 = new AtomicInteger();
        AtomicInteger calls404 = new AtomicInteger();
        AtomicInteger calls409 = new AtomicInteger();
        AtomicInteger callsInvalidParams = new AtomicInteger();

        server.createContext("/agents/err/http/tasks/t400", ex -> {
            calls400.incrementAndGet();
            sendJson(ex, 400, "{\"error\":{\"code\":\"invalid_request\",\"message\":\"bad field\"}}");
        });
        server.createContext("/agents/err/http/tasks/t401", ex -> {
            calls401.incrementAndGet();
            sendJson(ex, 401, "{\"error\":{\"code\":\"credential_suspended\",\"message\":\"key suspended\"}}");
        });
        server.createContext("/agents/err/http/tasks/t403", ex -> {
            calls403.incrementAndGet();
            sendJson(ex, 403, "{\"error\":{\"code\":\"forbidden\",\"message\":\"missing action\"}}");
        });
        server.createContext("/agents/err/http/tasks/t404", ex -> {
            calls404.incrementAndGet();
            sendJson(ex, 404, "{\"error\":{\"code\":\"not_found\",\"message\":\"task missing\"}}");
        });
        server.createContext("/agents/err/http/tasks/t409", ex -> {
            calls409.incrementAndGet();
            sendJson(ex, 409, "{\"error\":{\"code\":\"invalid_state\",\"message\":\"already finished\"}}");
        });
        server.createContext("/agents/err/http/message:send", ex -> {
            callsInvalidParams.incrementAndGet();
            sendJson(ex, 400, "{\"jsonrpc\":\"2.0\",\"error\":{\"code\":-32602,\"message\":\"messageId content mismatch\"}}");
        });

        A2aClient client = A2aClient.builder()
                .token("tok")
                .allowInsecureHttp(true)
                .retryPolicy(RetryPolicy.builder().maxAttempts(3).initialDelay(Duration.ZERO).build())
                .build();
        AgentClient agent = client.fromHttpBaseUrl(baseUrl + "/agents/err/http");

        CorgiApiException e400 = assertThrows(CorgiApiException.class, () -> agent.getTask("t400"));
        assertEquals(400, e400.getStatusCode());
        assertEquals("invalid_request", e400.getCode());
        assertFalse(e400.isRetryable());
        assertEquals(1, calls400.get());

        CorgiApiException e401 = assertThrows(CorgiApiException.class, () -> agent.getTask("t401"));
        assertEquals("credential_suspended", e401.getCode());
        assertFalse(e401.isRetryable());
        assertEquals(1, calls401.get());

        CorgiApiException e403 = assertThrows(CorgiApiException.class, () -> agent.getTask("t403"));
        assertEquals("forbidden", e403.getCode());
        assertEquals(1, calls403.get());

        CorgiApiException e404 = assertThrows(CorgiApiException.class, () -> agent.getTask("t404"));
        assertEquals("not_found", e404.getCode());
        assertEquals(1, calls404.get());

        CorgiApiException e409 = assertThrows(CorgiApiException.class, () -> agent.getTask("t409"));
        assertEquals("invalid_state", e409.getCode());
        assertEquals(1, calls409.get());

        CorgiApiException eA2A = assertThrows(
                CorgiApiException.class,
                () -> agent.sendMessage(SendMessageRequest.ofText("conflict")));
        assertEquals(400, eA2A.getStatusCode());
        assertEquals("-32602", eA2A.getCode());
        assertFalse(eA2A.isRetryable());
        assertTrue(eA2A.getRawBody().contains("-32602"));
        assertEquals(1, callsInvalidParams.get());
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
