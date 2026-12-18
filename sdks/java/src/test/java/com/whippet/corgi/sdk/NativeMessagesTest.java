package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.sun.net.httpserver.*;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.*;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.FutureTask;
import java.util.concurrent.TimeUnit;
import org.junit.jupiter.api.*;
import static org.junit.jupiter.api.Assertions.*;

@Timeout(10)
class NativeMessagesTest {
    private static final String ID = "prj_019b4a2e-7c12-7000-8000-123456789abc";
    private static final String BASE = "/api/v1/projects/" + ID + "/messages:";
    private static final String TASK = """
            {"taskId":"t1","contextId":"c1","status":"working","output":{"count":2}}""";
    private final HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
    private final List<JsonNode> bodies = new CopyOnWriteArrayList<>();
    private final List<String> paths = new CopyOnWriteArrayList<>();
    private volatile int revision = 7;
    private volatile String actions = "\"discover\",\"invoke\",\"resume\"";
    private volatile String response = TASK;
    private volatile int status = 200;
    private volatile boolean recover;
    private final List<Long> arrivals = new CopyOnWriteArrayList<>();

    NativeMessagesTest() throws IOException {
        server.createContext("/", this::serve);
        server.start();
    }

    @AfterEach void stop() { server.stop(0); }

    private CorgiClient connect() throws InterruptedException {
        return connect(RetryPolicy.defaults());
    }

    private CorgiClient connect(RetryPolicy policy) throws InterruptedException {
        var options = new Corgi.Options("http://127.0.0.1:" + server.getAddress().getPort() + "/api",
                "example", List.of("demo")).allowInsecureHttp(true).retryPolicy(policy);
        var client = Corgi.connect(options);
        assertTrue(client.project().waitUntilReady(Duration.ofSeconds(3)));
        return client;
    }

    private void serve(HttpExchange ex) throws IOException {
        try (ex) {
            String path = ex.getRequestURI().toString();
            boolean snapshot = path.endsWith("/availability");
            boolean hello = snapshot || path.equals("/api/v1/handshake");
            boolean stream = path.equals(BASE + "stream");
            String type = stream ? "text/event-stream" : "application/json";
            var headers = ex.getRequestHeaders();
            if (!hello) {
                paths.add(path);
                bodies.add(HttpTransport.createObjectMapper().readTree(ex.getRequestBody()));
            }
            boolean read = path.contains("/tasks/") && !path.endsWith(":cancel");
            if (!(snapshot || read ? "GET" : "POST").equals(ex.getRequestMethod()) || !"Bearer example".equals(headers.getFirst("Authorization"))
                    || headers.containsKey("A2A-Version") || !type.equals(headers.getFirst("Accept"))
                    || !"application/json".equals(headers.getFirst("Content-Type"))) {
                ex.sendResponseHeaders(400, -1);
                return;
            }
            int code = hello ? 200 : status;
            if (!hello && recover) {
                arrivals.add(System.nanoTime());
                if (arrivals.size() == 1) return; // Lose the response after receiving the POST.
                if (arrivals.size() == 2 || arrivals.size() == 3) {
                    boolean limited = arrivals.size() == 2;
                    code = limited ? 429 : 502;
                    ex.getResponseHeaders().set("Retry-After", limited ? "0" : "1");
                    response = """
                            {"error":{"code":"%s","retryable":true,"retryAfter":%d}}"""
                            .formatted(limited ? "rate_limited" : "transport_error", limited ? 1 : 0);
                } else response = TASK;
            }
            var sampled = java.time.Instant.now().truncatedTo(java.time.temporal.ChronoUnit.SECONDS);
            String result = hello ? """
                    {"protocolVersion":"1.0","supported":["agent_bindings"],"negotiated":["agent_bindings"],
                     "workspace":{"id":"W","name":"Demo"},"apiKey":{"name":"K"},
                     "projects":[{"index":0,"id":"%s","slug":"demo","name":"Demo","accessClient":"ac_demo",
                     "permissions":{"access":true,"actions":[%s]},"revision":%d,"available":true,"missing":[],
                     "agents":[{"name":"reader","enabled":true,"bindingId":"bind_%d","bindingRevision":%d,
                     "registration":"enabled","available":true,"online":"online","ready":true,
                     "observedAt":"%s","onlineValidUntil":"%s","statusValidUntil":"%s"}]}],"errors":[]}
                    """.formatted(ID, actions, revision, revision, revision, sampled,
                            sampled.plusSeconds(30), sampled.plusSeconds(90)) : response;
            if (snapshot) {
                ex.getResponseHeaders().set("ETag", "v" + revision);
                result = HttpTransport.createObjectMapper().readTree(result).at("/projects/0").toString();
            }
            byte[] data = result.getBytes(StandardCharsets.UTF_8);
            ex.getResponseHeaders().set("Content-Type", type);
            ex.sendResponseHeaders(code, data.length);
            ex.getResponseBody().write(data);
        }
    }

    @Test void sendPinsTaskAcrossRefreshAndAgentHandles() throws Exception {
        try (var client = connect()) {
            var agent = client.agent("reader");
            assertTrue(agent.isAvailable());
            var task = agent.send("摘要").getTask();
            assertEquals("working", task.getState());
            assertEquals("t1", task.getId());
            assertEquals("摘要", bodies.get(0).path("input").asText());
            assertEquals(5, bodies.get(0).size());
            refresh(client);
            var other = client.project(ID).agent("reader");
            assertThrows(CorgiApiException.class, () -> other.resumeInput("t1", "wrong", Map.of()));
            assertThrows(CorgiApiException.class, () -> other.resumeInput("unknown", "c1", Map.of()));
            other.resumeInput(task.getId(), task.getContextId(), Map.of("ok", true));
            assertEquals(List.of(BASE + "send", BASE + "send"), paths);
            for (var body : bodies) {
                assertEquals("reader", body.path("name").asText());
                assertEquals("bind_7", body.path("bindingId").asText());
                assertEquals(7, body.path("bindingRevision").asInt());
                UUID.fromString(body.path("messageId").asText());
            }
            assertTrue(bodies.get(1).at("/input/ok").asBoolean());
            assertEquals("c1", bodies.get(1).path("contextId").asText());
            assertEquals("t1", bodies.get(1).path("taskId").asText());
        }
    }

    @Test void noAliasFallbackOrCredentialOverride() throws Exception {
        actions = "\"discover\"";
        try (var client = connect()) {
            var agent = client.agent("reader");
            var req = SendMessageRequest.ofText("hello");
            assertThrows(CorgiApiException.class, () -> agent.sendAndWait(req));
            assertThrows(CorgiApiException.class, () -> agent.streamMessage(req));
            assertThrows(CorgiApiException.class, () -> agent.resumeInput("t", "c", Map.of()));
            assertThrows(AgentUnavailableException.class, () -> client.agent("alias").send("no"));
            assertThrows(IllegalArgumentException.class, () -> agent.sendMessage(req, RequestOptions.withToken("override")));
            assertTrue(paths.isEmpty());
        }
    }

    @Test void streamDecodesTasksAndPinsContinuation() throws Exception {
        response = ": comment\n\ndata: " + TASK + "\n\ndata: " + TASK.replace("working", "completed")
                .replace("{\"count\":2}", "\"done\"") + "\n\n";
        try (var client = connect()) {
            var agent = client.agent("reader");
            var request = SendMessageRequest.ofData(Map.of("x", 1));
            request.getMessage().setMessageId("order:1");
            try (var stream = agent.streamMessage(request)) {
                var events = stream.iterator();
                var first = events.next();
                assertEquals(StreamEvent.Kind.TASK, first.getKind());
                assertEquals(2, first.getTask().getOutput().path("count").asInt());
                assertEquals("done", events.next().getTask().getOutput().asText());
                assertFalse(events.hasNext());
            }
            assertEquals("order:1", bodies.get(0).path("messageId").asText());
            assertEquals(1, bodies.get(0).at("/input/x").asInt());
            var resume = SendMessageRequest.ofText("more");
            resume.getMessage().setTaskId("t1");
            resume.getMessage().setContextId("c1");
            assertEquals("completed", agent.sendAndWait(resume).getState());
            assertEquals(7, bodies.get(1).path("bindingRevision").asInt());
            assertEquals(List.of(BASE + "stream", BASE + "stream"), paths);
        }
    }

    @Test void readAndCancelUseStreamRequirementAndOriginalIdentity() throws Exception {
        actions = "\"discover\",\"invoke\",\"read\",\"cancel\"";
        try (var client = connect()) {
            var agent = client.agent("reader");
            response = "data: " + TASK + "\n\n";
            String id;
            try (var stream = agent.streamMessage(SendMessageRequest.ofText("draft"))) {
                id = stream.iterator().next().getTask().getId();
            }
            response = TASK;
            var task = agent.getTask(id);
            assertEquals("c1", task.getContextId());
            assertEquals(2, task.getOutput().path("count").asInt());
            response = TASK.replace("working", "cancelling");
            assertEquals("cancelling", agent.cancelTask(id).getState());
            assertThrows(IllegalArgumentException.class, () -> agent.cancelTask(id, RequestOptions.withToken("other")));
            var path = "/api/v1/projects/" + ID + "/requirements/reader/tasks/t1";
            assertEquals(List.of(BASE + "stream", path, path + ":cancel"), paths);
            assertTrue(bodies.get(1).isMissingNode());
            assertEquals("{}", bodies.get(2).toString());
        }
    }

    @Test void nativeTaskRejectsWrongIdentityAndPreservesGatewayError() throws Exception {
        try (var client = connect()) {
            var agent = client.agent("reader");
            assertEquals("invalid_response", assertThrows(CorgiApiException.class,
                    () -> agent.getTask("other")).getCode());
            status = 404;
            response = """
                    {"error":{"code":"task_not_found","message":"missing","retryable":false,"traceId":"tr1"}}""";
            var error = assertThrows(CorgiApiException.class, () -> agent.cancelTask("other"));
            assertEquals(404, error.getStatusCode());
            assertEquals("task_not_found", error.getCode());
            assertEquals("tr1", error.getTraceId());
            assertEquals(2, paths.size());
        }
    }

    @Test void retriesSamePayloadAndHonorsBothDelaySources() throws Exception {
        try (var client = connect()) {
            recover = true;
            var req = SendMessageRequest.ofData(Map.of("input", List.of(1, 2)));
            req.getMessage().setContextId("c1");
            assertEquals("t1", client.agent("reader").sendMessage(req).getTask().getId());
            assertEquals(Collections.nCopies(4, BASE + "send"), paths);
            UUID.fromString(bodies.get(0).path("messageId").asText());
            assertEquals("c1", bodies.get(0).path("contextId").asText());
            assertEquals(Collections.nCopies(4, bodies.get(0)), bodies);
            for (int i = 2; i <= 3; i++)
                assertTrue(arrivals.get(i) - arrivals.get(i - 1) >= TimeUnit.SECONDS.toNanos(1));
        }
    }

    @Test void taskBudgetDenialsPreserveAgentAndA2aReason() throws Exception {
        try (var client = connect()) {
            var agent = client.agent("reader");
            for (String code : List.of("task_budget_exhausted", "task_price_unavailable")) {
                paths.clear();
                status = code.equals("task_budget_exhausted") ? 409 : 403;
                response = """
                        {"error":{"code":"%s","retryable":true}}""".formatted(code);
                var error = assertThrows(CorgiApiException.class, () -> agent.send("x"));
                assertEquals(code, error.getCode());
                assertEquals(status, error.getStatusCode());
                assertFalse(error.isRetryable());
                assertEquals(List.of(BASE + "send"), paths);
                assertTrue(agent.isAvailable());

                var a2a = CorgiApiException.fromHttpResponse(403, """
                        {"error":{"code":403,"details":[{"reason":"%s"},{"reason":"PERMISSION_DENIED"}]}}
                        """.formatted(code), null, HttpTransport.createObjectMapper());
                assertEquals(code, a2a.getCode());
                assertFalse(a2a.isRetryable());
            }
        }
    }

    @Test void boundsRetriesAndNeverReplaysStreamOrPermanentErrors() throws Exception {
        try (var client = connect(RetryPolicy.builder().initialDelay(Duration.ZERO).build())) {
            var agent = client.agent("reader");
            status = 504;
            response = "{}";
            var req = SendMessageRequest.ofText("x");
            req.getMessage().setMessageId("fixed");
            assertThrows(CorgiApiException.class, () -> agent.sendMessage(req));
            assertEquals(Collections.nCopies(4, BASE + "send"), paths);
            assertEquals("fixed", bodies.get(3).path("messageId").asText());
            assertThrows(CorgiApiException.class, () -> agent.sendAndWait(req));
            assertEquals(BASE + "stream", paths.get(4));
            response = """
                    {"error":{"code":"transport_error","retryable":false}}""";
            assertFalse(assertThrows(CorgiApiException.class, () -> agent.send("x")).isRetryable());
            status = 409;
            response = """
                    {"error":{"code":"idempotency_conflict","retryable":true}}""";
            assertThrows(CorgiApiException.class, () -> agent.send("x"));
            status = 503;
            response = """
                    {"error":{"code":"resource_revoked","retryable":true}}""";
            assertThrows(CorgiApiException.class, () -> agent.send("x"));
            assertFalse(agent.isAvailable());
            assertEquals(8, paths.size());
        }
    }

    @Test void interruptCloseAndBindingChangeStopBackoff() throws Exception {
        status = 503;
        response = """
                {"error":{"code":"transport_error","retryAfter":60}}""";
        for (String reason : List.of("interrupted", "closed", "version_mismatch")) {
            paths.clear();
            try (var client = connect()) {
                var agent = client.agent("reader");
                var send = new FutureTask<>(() -> assertThrows(CorgiApiException.class, () -> agent.send("x")));
                var thread = new Thread(send);
                thread.start();
                try {
                    // The HTTP response wait can also be TIMED_WAITING. Close only during backoff.
                    while (thread.getState() != Thread.State.TIMED_WAITING
                            || Arrays.stream(thread.getStackTrace()).noneMatch(frame ->
                                    frame.getClassName().equals(ProjectClient.class.getName())
                                            && frame.getMethodName().equals("awaitRetry"))) Thread.sleep(5);
                    switch (reason) {
                        case "interrupted" -> thread.interrupt();
                        case "closed" -> client.close();
                        default -> refresh(client);
                    }
                    assertEquals(reason, send.get(2, TimeUnit.SECONDS).getCode());
                    assertEquals(List.of(BASE + "send"), paths);
                } finally {
                    thread.interrupt();
                }
            }
        }
    }

    @Test void disabledRetriesAndRevocationInvalidatesBinding() throws Exception {
        try (var client = connect(RetryPolicy.noRetry())) {
            var agent = client.agent("reader");
            status = 503;
            response = """
                    {"error":{"code":"transport_error","message":"busy","retryable":true,"traceId":"tr1"}}""";
            assertTrue(assertThrows(CorgiApiException.class, () -> agent.send("x")).isRetryable());
            status = 409;
            response = """
                    {"error":{"code":"version_mismatch","message":"expired","retryable":false,"traceId":"tr2"}}""";
            var error = assertThrows(CorgiApiException.class, () -> agent.streamMessage(SendMessageRequest.ofText("x")));
            assertEquals("tr2", error.getTraceId());
            assertEquals("version_mismatch", agent.status().reason());
            assertThrows(AgentUnavailableException.class, () -> agent.send("blocked"));
            assertEquals(List.of(BASE + "send", BASE + "stream"), paths);
        }
    }

    @Test void rejectsInvalidInputsAndChangingStreamIdentity() throws Exception {
        try (var client = connect()) {
            var agent = client.agent("reader");
            var bad = SendMessageRequest.ofText("x");
            bad.getMessage().setMessageId("a b");
            assertThrows(IllegalArgumentException.class, () -> agent.sendMessage(bad));
            bad.getMessage().setMessageId("ok");
            bad.getMessage().setParts(List.of(Part.text("x"), Part.text("y")));
            assertThrows(IllegalArgumentException.class, () -> agent.streamMessage(bad));
            response = "data: " + TASK + "\n\ndata: " + TASK.replace("t1", "t2") + "\n\n";
            try (var stream = agent.streamMessage(SendMessageRequest.ofText("a"))) {
                var iter = stream.iterator();
                iter.next();
                assertEquals("invalid_response", assertThrows(CorgiApiException.class, iter::next).getCode());
                assertFalse(iter.hasNext());
            }
            assertEquals(List.of(BASE + "stream"), paths);
        }
    }

    @Test void clientCloseReleasesOpenNativeStream() throws Exception {
        response = "data: " + TASK + "\n\n";
        try (var client = connect(); var stream = client.agent("reader").streamMessage(SendMessageRequest.ofText("x"))) {
            client.close();
            assertFalse(stream.iterator().hasNext());
            assertThrows(ProjectUnavailableException.class, () -> client.agent("reader").send("late"));
        }
    }

    @Test void invokeDoesNotGrantResumeAndExplicitIdsCannotSwitchVersions() throws Exception {
        actions = "\"discover\",\"invoke\"";
        try (var client = connect()) {
            var agent = client.agent("reader");
            var req = SendMessageRequest.ofText("first");
            req.getMessage().setMessageId("external-id");
            agent.sendMessage(req);
            var changed = SendMessageRequest.ofText("different");
            changed.getMessage().setMessageId("external-id");
            assertEquals("version_mismatch", assertThrows(CorgiApiException.class,
                    () -> agent.sendMessage(changed)).getCode());
            assertEquals("permission_denied", assertThrows(AgentUnavailableException.class,
                    () -> agent.resumeInput("t1", "c1", Map.of())).getCode());
            refresh(client);
            assertEquals("version_mismatch", assertThrows(CorgiApiException.class,
                    () -> agent.sendMessage(req)).getCode());
            assertEquals(List.of(BASE + "send"), paths);
        }
    }

    private void refresh(CorgiClient client) throws InterruptedException {
        revision = 8;
        client.project().refresh();
        assertEquals(8, client.project().plan().orElseThrow().project().revision());
    }

    @Test void explicitManifestWorksWithoutDiscovery() throws Exception {
        actions = "\"invoke\"";
        var doc = HttpTransport.createObjectMapper().createObjectNode()
                .put("manifestVersion", "1.0").put("project", "demo").put("namespace", "demo");
        doc.putArray("agents").addObject().put("name", "reader").put("bindingId", "bind_7")
                .put("bindingRevision", 7);
        var input = new ManifestInput.Document(doc, null);
        var opts = new Corgi.Options("http://127.0.0.1:" + server.getAddress().getPort() + "/api",
                "example", input).allowInsecureHttp(true);
        try (var client = Corgi.connect(opts)) {
            assertTrue(client.agent("reader").waitUntilReady(Duration.ofSeconds(3)));
            client.agent("reader").send("x");
            assertEquals(Corgi.validate(input).manifestHash(), bodies.get(0).path("manifestHash").asText());
            assertEquals(List.of(BASE + "send"), paths);
        }
    }
}
