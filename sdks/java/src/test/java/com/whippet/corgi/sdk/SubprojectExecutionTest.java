package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.*;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.sun.net.httpserver.*;
import com.whippet.corgi.sdk.admin.CorgiAdminClient;
import com.whippet.corgi.sdk.admin.CorgiAdminClient.BindingPlan;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.file.Path;
import java.time.*;
import java.util.*;
import java.util.concurrent.*;
import org.junit.jupiter.api.*;
import static org.junit.jupiter.api.Assertions.*;

@Timeout(15)
class SubprojectExecutionTest {
    private final ObjectMapper mapper = HttpTransport.createObjectMapper();
    private final Path samples = Path.of(System.getProperty("subproject.samples", "../../integration/testdata/subproject"));
    private final JsonNode wire = mapper.readTree(samples.resolve("cases.json").toFile()).required("wire");
    private final JsonNode sp2 = mapper.readTree(samples.resolve("sp2.json").toFile()).required("wire");
    private final JsonNode sp3 = mapper.readTree(samples.resolve("sp3.json").toFile()).required("wire");
    private final String id = wire.at("/childHello/response/projects/0/id").asText();
    private final HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
    private final String endpoint = "http://127.0.0.1:" + server.getAddress().getPort();
    private final ExecutorService pool = Executors.newCachedThreadPool();
    private final List<Call> calls = new CopyOnWriteArrayList<>();
    private record Call(String method, String path, String token, JsonNode body) {}
    private final CountDownLatch started = new CountDownLatch(1), release = new CountDownLatch(1);
    private final CountDownLatch detailStarted = new CountDownLatch(1), releaseDetail = new CountDownLatch(1);
    private volatile boolean block, blockDetail;
    private volatile String validator;
    private volatile JsonNode hello = wire.get("childHello"), detail = wire.get("detail"),
            send = sp2.get("send"), availability = sp2.get("partialAvailability");
    private CorgiClient client;

    SubprojectExecutionTest() throws IOException {
        server.setExecutor(pool);
        server.createContext("/", this::serve);
        server.start();
    }

    private void serve(HttpExchange exchange) throws IOException {
        try (exchange) {
            String path = exchange.getRequestURI().toString();
            var body = mapper.readTree(exchange.getRequestBody());
            calls.add(new Call(exchange.getRequestMethod(), path,
                    exchange.getRequestHeaders().getFirst("Authorization"), body));
            JsonNode sample;
            String external = body.at("/projects/0/subproject/externalProjectId").asText();
            if (path.equals("/v1/handshake")) {
                String ref = body.at("/projects/0/ref").asText();
                sample = ref.equals("testing") ? wire.get("parentHello") : ref.equals(id) ? sp2.get("directHello") : hello;
            } else if (path.endsWith("/availability")) {
                validator = exchange.getRequestHeaders().getFirst("If-None-Match");
                sample = availability;
                if (path.contains(wire.at("/parentHello/response/projects/0/id").asText())) {
                    var parent = mapper.createObjectNode();
                    parent.set("response", wire.at("/parentHello/response/projects/0"));
                    sample = parent;
                }
                exchange.getResponseHeaders().set("ETag", "\"snapshot\"");
                if (block && path.equals(sp2.at("/partialAvailability/path").asText())) {
                    started.countDown();
                    try { release.await(); } catch (InterruptedException e) { return; }
                }
            } else if (path.endsWith("/messages:send")) sample = send;
            else if (path.endsWith("/messages:stream")) {
                byte[] data = ("data: " + send.get("response") + "\n\n").getBytes(java.nio.charset.StandardCharsets.UTF_8);
                exchange.getResponseHeaders().set("Content-Type", "text/event-stream");
                exchange.sendResponseHeaders(200, data.length);
                exchange.getResponseBody().write(data);
                return;
            } else if (path.contains("/requirements/")) sample = send;
            else if (path.endsWith("/archive")) sample = sp3.get("archive");
            else if (path.endsWith("/status-query")) sample = sp3.get("batch");
            else if (exchange.getRequestMethod().equals("PATCH")) sample = sp3.get("rename");
            else if (path.endsWith("/preview")) sample = sp2.get("preview");
            else if (path.endsWith("/apply")) sample = sp2.get("apply");
            else if (path.contains("/subprojects?")) sample = wire.get("list");
            else {
                sample = detail;
                if (blockDetail) {
                    detailStarted.countDown();
                    try { releaseDetail.await(); } catch (InterruptedException e) { return; }
                }
            }
            if (sample.path("http").asInt() == 304) {
                exchange.sendResponseHeaders(304, -1);
                return;
            }
            var response = sample.get("response").deepCopy();
            if (external.startsWith("case-"))
                ((ObjectNode) response.at("/projects/0")).put("id", childId(Integer.parseInt(external.substring(5))));
            // HttpServer supplies the current Date. Preserve the sample's relative evidence lifetime.
            for (var agent : response.has("projects") ? response.at("/projects/0/agents") : response.path("agents")) {
                var now = Instant.now().truncatedTo(java.time.temporal.ChronoUnit.SECONDS);
                ((ObjectNode) agent).put("observedAt", now.toString()).put("onlineValidUntil", now.plusSeconds(10).toString())
                        .put("statusValidUntil", now.plusSeconds(10).toString());
            }
            var bytes = mapper.writeValueAsBytes(response);
            exchange.sendResponseHeaders(sample.path("http").asInt(200), bytes.length);
            exchange.getResponseBody().write(bytes);
        }
    }

    private String childId(int index) { return id.substring(0, id.length() - 4) + "%04x".formatted(index); }

    private ProjectClient parent() throws InterruptedException {
        client = Corgi.connect(new Corgi.Options(endpoint, "fixture", List.of("testing"))
                .allowInsecureHttp(true).clock(Clock.fixed(Instant.parse("2026-01-01T00:00:00Z"), ZoneOffset.UTC)));
        assertTrue(client.waitUntilAvailable(Duration.ofSeconds(3)));
        return client.project();
    }

    @AfterEach void stop() {
        releaseDetail.countDown();
        release.countDown();
        if (client != null) client.close();
        server.stop(0);
        pool.shutdownNow();
    }

    private void matches(int index, JsonNode sample, String token) {
        var call = calls.get(index);
        assertEquals(sample.path("method").asText(), call.method());
        assertEquals(sample.path("path").asText(), call.path());
        assertEquals("Bearer " + token, call.token());
        if (sample.has("body")) assertEquals(sample.get("body"), call.body());
    }

    @Test void ac08DiscoverRefreshAndInvoke() throws Exception {
        var parent = parent();
        try (var child = parent.openSubproject("WS-001")) {
            var request = SendMessageRequest.ofText("測試");
            request.setMessage(request.getMessage().withMessageId("sample-1"));
            assertEquals(Subproject.Status.PENDING_CONFIGURATION, child.status().status());
            matches(1, hello, "fixture");
            var denied = assertThrows(SubprojectException.class, () -> child.invoke("writer", request));
            assertEquals("agent_not_configured", denied.getCode());
            assertEquals("WS-001", denied.getExternalProjectId());
            assertEquals("writer", denied.getAgentName());
            assertEquals(0, denied.getStatusCode());
            assertFalse(denied.isRetryable());
            assertEquals(3, calls.size());
            detail = sp2.get("partialDetail");
            assertEquals(Subproject.Status.PARTIALLY_AVAILABLE, child.status().status());
            matches(3, availability, "fixture");
            assertEquals("task_example", child.invoke("writer", request).getTask().getId());
            matches(5, send, "fixture");
            send = wire.get("agent_not_configured");
            var stale = assertThrows(SubprojectException.class, () -> child.invoke("writer", request));
            matches(6, send, "fixture");
            assertEquals(409, stale.getStatusCode());
            assertEquals("agent_not_configured", stale.getCode());
            assertFalse(stale.isRetryable());
            assertEquals("trace_example", stale.getTraceId());
            assertEquals(2, calls.stream().filter(c -> c.path.endsWith("/messages:send")).count());
        }
    }

    private void reply(int http, Object response) {
        send = mapper.valueToTree(Map.of("http", http, "response", response));
    }

    private void taskCall(String method, String suffix, Object body) {
        var call = calls.get(calls.size() - 1);
        assertEquals(method, call.method());
        assertEquals("/v1/projects/" + id + "/requirements/writer/tasks/task_example" + suffix, call.path());
        assertEquals("Bearer fixture", call.token());
        if (body == null) assertTrue(call.body().isMissingNode());
        else assertEquals(mapper.valueToTree(body), call.body());
    }

    @Test void toolsAndEvidenceSurviveNewClient() throws Exception {
        var tool = Map.of("toolCallId", "call1", "name", "lookup", "arguments", Map.of("index", 3));
        var taskId = "task_example";
        reply(200, Map.of("taskId", taskId, "contextId", "ctx_example", "status", "input_required", "toolCall", tool));
        try (var child = parent().openSubproject("WS-001")) {
            child.refresh();
            child.refresh();
            var req = SendMessageRequest.builder().data(Map.of("note", "test"))
                    .consumerTools(List.of(new ConsumerTool("lookup"))).build();
            var tools = mapper.valueToTree(List.of(Map.of("name", "lookup", "execution", "consumer")));
            var call = child.invoke("writer", req).getTask().getToolCall();
            assertEquals("lookup", call.name());
            assertEquals(3, call.arguments().get("index").asInt());
            assertEquals(tools, calls.get(calls.size() - 1).body().get("consumerTools"));
            try (var stream = child.streamMessage("writer", req)) {
                assertEquals(call, stream.iterator().next().getTask().getToolCall());
                assertEquals(tools, calls.get(calls.size() - 1).body().get("consumerTools"));
            }
        }
        client.close();
        calls.clear();
        ((ObjectNode) wire.at("/list/response/subprojects/0")).put("id", id).put("externalProjectId", "WS-001");
        try (var child = parent().openSubproject("WS-001")) {
            assertEquals("call1", child.getTask("writer", taskId).getToolCall().toolCallId());
            taskCall("GET", "", null);
            assertEquals(1, calls.stream().filter(c -> c.path.equals("/v1/handshake")).count());
            String digest = "ab".repeat(32);
            var sp7 = mapper.readTree(samples.resolve("sp7.json").toFile()).required("wire");
            var receipt = sp7.at("/verify/body");
            reply(200, sp7.at("/completed/response"));
            var result = new ToolResult("call1", "msg1", "completed", Map.of("value", 7));
            var done = child.submitToolResult("writer", taskId, result);
            taskCall("POST", "/tool-results", Map.of("toolCallId", "call1", "messageId", "msg1",
                    "status", "completed", "output", Map.of("value", 7)));
            assertEquals("fixture result", done.getOutput().get("summary").asText());
            for (int i = 0; i < 2; i++) {
                assertEquals("completed", child.cancelTask("writer", taskId).getState());
                taskCall("POST", ":cancel", Map.of());
            }
            reply(200, Map.of("valid", true));
            assertTrue(child.verifyReceipt("writer", taskId, done.getExecutionReceipt()));
            taskCall("POST", "/receipt:verify", receipt);
            var skill = Map.of("name", "notes", "version", "1", "loaded", true, "manifestSha256", digest,
                    "files", List.of(Map.of("path", "references/a.md", "sha256", digest)));
            reply(200, Map.of("skills", List.of(skill)));
            var loaded = child.getTaskResources("writer", taskId).skills().get(0);
            taskCall("GET", "/resources", null);
            assertEquals("1", loaded.version());
            assertEquals(new TaskResources.File("references/a.md", digest), loaded.files().get(0));
            reply(200, Map.of("valid", false));
            assertEquals("invalid_response", assertThrows(SubprojectException.class,
                    () -> child.verifyReceipt("writer", taskId, done.getExecutionReceipt())).getCode());
            reply(200, Map.of("valid", "true"));
            assertEquals("invalid_response", assertThrows(SubprojectException.class,
                    () -> child.verifyReceipt("writer", taskId, done.getExecutionReceipt())).getCode());
        }
    }

    @Test void taskErrorsPreserveReasonWithoutReplayOrRedirect() throws Exception {
        try (var child = parent().openSubproject("WS-001")) {
            child.refresh();
            for (String code : List.of("project_inaccessible", "task_action_denied", "task_not_found",
                    "task_project_transferred", "task_binding_changed", "tool_result_conflict", "tool_not_allowed",
                    "receipt_invalid", "receipt_expired", "resource_load_unverified", "resource_digest_mismatch",
                    "rate_limited")) {
                int http = switch (code) {
                    case "task_not_found" -> 404;
                    case "receipt_expired" -> 410;
                    case "project_inaccessible", "task_action_denied", "tool_not_allowed", "receipt_invalid" -> 403;
                    case "rate_limited" -> 429;
                    default -> 409;
                };
                reply(http, Map.of("error", Map.of("code", code, "message", "Denied", "traceId", "trace_example",
                        "retryable", http == 429, "actionRequired", "consumer")));
                int before = calls.size();
                var error = assertThrows(SubprojectException.class, () -> {
                    if (code.startsWith("resource")) child.getTaskResources("writer", "task_example");
                    else if (code.startsWith("receipt")) child.verifyReceipt("writer", "task_example",
                            new ExecutionReceipt("r", "task_example", "n", "a", 1, "a".repeat(64),
                                    "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z"));
                    else if (code.startsWith("tool")) child.submitToolResult("writer", "task_example",
                            new ToolResult("call1", "msg1", "failed", "denied"));
                    else child.cancelTask("writer", "task_example");
                });
                assertEquals(before + 1, calls.size());
                assertEquals(code, error.getCode());
                assertEquals(http, error.getStatusCode());
                assertEquals("trace_example", error.getTraceId());
                assertEquals("writer", error.getAgentName());
            }
            reply(200, Map.of("taskId", "other", "contextId", "ctx", "status", "completed"));
            assertEquals("invalid_response", assertThrows(SubprojectException.class,
                    () -> child.getTask("writer", "task_example")).getCode());
        }
    }

    @Test void transientFailureDoesNotReplayChildMessage() throws Exception {
        try (var child = parent().openSubproject("WS-001")) {
            child.refresh();
            child.refresh();
            send = wire.get("rate_limited");
            var error = assertThrows(SubprojectException.class,
                    () -> child.invoke("writer", SendMessageRequest.ofText("x")));
            assertEquals(429, error.getStatusCode());
            assertEquals(1, calls.stream().filter(c -> c.path.endsWith("/messages:send")).count());
        }
    }

    @Test void ac09HundredListedThreeTrackedAndLastLeaseStops() throws Exception {
        var parent = parent();
        var rows = ((ObjectNode) wire.at("/list/response")).putArray("subprojects");
        for (int i = 0; i < 100; i++) {
            var row = (ObjectNode) wire.at("/createWorkspace/response").deepCopy();
            rows.add(row.put("id", childId(i)).put("externalProjectId", "case-" + i));
        }
        int base = client.scheduler.getQueue().size();
        var children = parent.listSubprojects(null, null, 100, null).subprojects().stream()
                .map(item -> parent.openSubproject(item.externalProjectId())).toList();
        assertEquals(100, children.size());
        assertEquals(base, client.scheduler.getQueue().size());
        for (int i = 0; i < 3; i++) children.get(i).refresh();
        assertEquals(4, client.status().items().size());
        assertEquals(5, calls.size());
        try (var extra = parent.openSubproject("case-0")) {
            assertThrows(SubprojectException.class, () -> extra.invoke("writer", SendMessageRequest.ofText("x")));
            children.forEach(SubprojectClient::close);
            assertEquals(2, client.status().items().size());
            assertEquals(5, calls.size());
        }
        assertEquals(1, client.status().items().size());
        assertEquals(base, client.scheduler.getQueue().size());
        assertThrows(IllegalStateException.class, children.get(0)::refresh);
    }

    @Test void scheduledAndManualRefreshShareRequest() throws Exception {
        client = Corgi.connect(new Corgi.Options(endpoint, "fixture",
                new Corgi.Project("testing").withProfile(Corgi.Profile.REALTIME))
                .allowInsecureHttp(true).clock(Clock.fixed(Instant.parse("2026-01-01T00:00:00Z"), ZoneOffset.UTC)));
        assertTrue(client.waitUntilAvailable(Duration.ofSeconds(3)));
        try (var child = client.project().openSubproject("WS-001")) {
            child.refresh();
            block = true;
            assertTrue(started.await(8, TimeUnit.SECONDS));
            CompletableFuture<Void> manual;
            synchronized (client) { manual = client.project(id).requestRefresh(); }
            release.countDown();
            manual.get(2, TimeUnit.SECONDS);
            assertTrue(client.project(id).agent("writer").isAvailable());
            assertEquals(1, calls.stream().filter(c -> c.path.equals(availability.path("path").asText())).count());
        }
    }

    @Test void sixStatesAndRevocationWithoutParentFallback() throws Exception {
        var parent = parent();
        try (var child = parent.openSubproject("WS-001")) {
            for (var state : Subproject.Status.values()) {
                if (state == Subproject.Status.ARCHIVED) continue;
                detail = sp2.get("partialDetail").deepCopy();
                ((ObjectNode) detail.get("response")).put("status", state.name());
                assertEquals(state, child.status().status());
            }
            detail = wire.get("detail");
            assertEquals("invalid_response", assertThrows(SubprojectException.class, child::status).getCode());
            availability = sp2.get("project_inaccessible");
            assertEquals("project_inaccessible", assertThrows(SubprojectException.class, child::refresh).getCode());
            assertTrue(client.project(id).plan().isEmpty());
            assertTrue(parent.isAvailable());
            assertThrows(SubprojectException.class, () -> child.invoke("writer", SendMessageRequest.ofText("x")));
            assertTrue(calls.stream().noneMatch(c -> c.path.endsWith("/messages:send")));
        }
    }

    @Test void archivedDetailStopsTrackingEvenWhenLastHeartbeatWasAvailable() throws Exception {
        var parent = parent();
        try (var child = parent.openSubproject("WS-001")) {
            child.refresh();
            detail = sp2.get("partialDetail").deepCopy();
            ((ObjectNode) detail.get("response")).put("status", "ARCHIVED");
            assertEquals(Subproject.Status.ARCHIVED, child.status().status());
            assertTrue(client.project(id).plan().isEmpty());
            assertThrows(SubprojectException.class, () -> child.invoke("writer", SendMessageRequest.ofText("x")));
        }
        assertEquals(1, client.status().items().size());
    }

    @Test void archiveInvalidatesSharedLeasesAndDiscardsLateHeartbeat() throws Exception {
        var parent = parent();
        try (var a = parent.openSubproject("WS-001"); var b = parent.openSubproject("WS-001")) {
            a.refresh();
            b.refresh();
            var child = client.project(id);
            assertTrue(child.agent("writer").isAvailable());
            assertEquals(2, a.rename("更名", 1).revision());
            block = true;
            var pending = pool.submit(() -> { b.refresh(); return null; });
            assertTrue(started.await(2, TimeUnit.SECONDS));
            assertEquals(Subproject.Status.ARCHIVED, a.archive("完成", 2).status());
            release.countDown();
            assertThrows(ExecutionException.class, () -> pending.get(2, TimeUnit.SECONDS));
            assertTrue(child.plan().isEmpty());
            assertThrows(SubprojectException.class, () -> b.invoke("writer", SendMessageRequest.ofText("x")));
            assertTrue(parent.isAvailable());
            assertTrue(calls.stream().noneMatch(c -> c.path.endsWith("/messages:send")));
        }
        assertEquals(1, client.status().items().size());
    }

    @Test void revisedAvailabilityAndHiddenRowInvalidateOnlySelectedChild() throws Exception {
        var parent = parent();
        try (var child = parent.openSubproject("hidden")) {
            child.refresh();
            child.refresh();
            assertTrue(client.project(id).agent("writer").isAvailable());
            availability = availability.deepCopy();
            ((ObjectNode) availability.get("response")).put("revision", 10).put("available", false);
            child.refresh();
            assertEquals(10, client.project(id).plan().orElseThrow().project().revision());
            assertFalse(client.project(id).agent("writer").isAvailable());
            parent.subprojectStatuses(List.of("WS-001", "hidden", "WS-001"));
            assertTrue(client.project(id).plan().isEmpty());
            assertThrows(SubprojectException.class, child::refresh);
            assertTrue(parent.isAvailable());
        }
        assertEquals(1, client.status().items().size());
    }

    @Test void coalesceAndDiscardLateAvailabilityOnClose() throws Exception {
        var parent = parent();
        var first = parent.openSubproject("WS-001");
        var second = parent.openSubproject("WS-001");
        first.refresh();
        var old = client.project(id);
        block = true;
        var pending = pool.submit(() -> { first.refresh(); return null; });
        assertTrue(started.await(2, TimeUnit.SECONDS));
        synchronized (client) {
            assertSame(old.requestRefresh(), old.requestRefresh());
        }
        second.close();
        first.close();
        release.countDown();
        assertThrows(ExecutionException.class, () -> pending.get(2, TimeUnit.SECONDS));
        assertEquals(Status.Connection.CLOSED, old.status().connection());
        assertTrue(old.plan().isEmpty());
        assertEquals(1, calls.stream().filter(c -> c.path.endsWith("/availability")).count());
        try (var reopened = parent.openSubproject("WS-001")) {
            reopened.refresh();
            assertNotSame(old, client.project(id));
            assertFalse(client.project(id).isAvailable());
        }
    }

    @Test void ac01RejectWrongParentAndPreserveIndexedHandshakeError() throws Exception {
        var parent = parent();
        ((ObjectNode) hello.at("/response/projects/0")).put("parentProjectId", childId(99));
        try (var child = parent.openSubproject("WS-001")) {
            assertEquals("project_inaccessible", assertThrows(SubprojectException.class, child::refresh).getCode());
        }
        hello = sp2.get("mixedVisibility").deepCopy();
        var response = (ObjectNode) hello.get("response");
        response.putArray("projects");
        ((ObjectNode) response.at("/errors/0")).put("index", 0);
        try (var child = parent.openSubproject("hidden")) {
            var error = assertThrows(SubprojectException.class, child::refresh);
            assertEquals("hidden", error.getExternalProjectId());
            assertEquals(200, error.getStatusCode());
            assertEquals("project_inaccessible", error.getCode());
            assertEquals(0, error.getProblem().index());
            assertEquals("trace_example", error.getTraceId());
            assertTrue(parent.isAvailable());
        }
    }

    @Test void rejectInjectedCreationAndMixedSelectorError() throws Exception {
        var parent = parent();
        ((ObjectNode) hello.at("/response/projects/0/permissions")).put("createSubproject", true);
        try (var child = parent.openSubproject("WS-001")) {
            assertEquals("project_inaccessible", assertThrows(SubprojectException.class, child::refresh).getCode());
        }
        hello = wire.get("mixedSelector");
        try (var child = parent.openSubproject("WS-001")) {
            var error = assertThrows(SubprojectException.class, child::refresh);
            assertEquals(400, error.getStatusCode());
            assertEquals("invalid_request", error.getCode());
            assertEquals("consumer", error.getActionRequired());
            assertEquals("trace_example", error.getTraceId());
        }
    }

    @Test void directIdAndSelectorShareOneHeartbeat() throws Exception {
        var parent = parent();
        var direct = client.projects().open(id);
        direct.refresh();
        matches(1, sp2.get("directHello"), "fixture");
        try (var child = parent.openSubproject("WS-001")) {
            child.refresh();
            assertEquals(2, client.status().items().size());
            assertEquals(parent.id(), direct.plan().orElseThrow().project().parentProjectId());
        }
        assertTrue(direct.plan().isPresent());
    }

    @Test void independentSourceIsExplicitOnSinglePreviewAndApply() throws Exception {
        var admin = CorgiAdminClient.builder().baseUrl(endpoint).allowInsecureHttp(true).token("admin").build();
        var original = mapper.treeToValue(sp2.at("/preview/body"), BindingPlan.class);
        var plan = new BindingPlan(id, original.revision(), original.bindings(), "ac_audit");
        var preview = admin.previewSubprojectBindings("demo", plan);
        admin.applySubprojectBindings("demo", plan, preview.previewHash());
        for (int i = 0; i < 2; i++) {
            var expected = (ObjectNode) sp2.get(i == 0 ? "preview" : "apply").deepCopy();
            ((ObjectNode) expected.get("body")).put("accessClient", "ac_audit");
            matches(i, expected, "admin");
        }
        assertThrows(IllegalArgumentException.class, () -> new BindingPlan(id, 1, List.of(), ""));
    }

    @Test void previewThenApply() throws Exception {
        var admin = CorgiAdminClient.builder().baseUrl(endpoint).allowInsecureHttp(true).token("admin").build();
        var plan = mapper.treeToValue(sp2.at("/preview/body"), BindingPlan.class);
        var preview = admin.previewSubprojectBindings("demo", plan);
        matches(0, sp2.get("preview"), "admin");
        assertEquals(plan.bindings().get(0), preview.bindings().get(1).proposed());
        var applied = admin.applySubprojectBindings("demo", plan, preview.previewHash());
        matches(1, sp2.get("apply"), "admin");
        assertEquals(sp2.at("/apply/response/auditId").asText(), applied.auditId());
        assertEquals(preview.previewHash(), applied.previewHash());
        assertEquals("pub_writer", preview.publications().get(0).publicationId());
        assertEquals("provider_local", preview.publications().get(0).providerId());
        assertEquals("writer_model", preview.publications().get(0).modelId());
        assertTrue(applied.bindings().get(1).enabled());
        assertThrows(IllegalArgumentException.class, () -> admin.applySubprojectBindings("demo", plan, ""));
    }

    private void ownership(int revision, String binding) {
        boolean pending = binding == null;
        var snapshot = (ObjectNode) sp2.get("partialAvailability").deepCopy();
        var summary = (ObjectNode) (pending ? wire.get("detail") : sp2.get("partialDetail")).deepCopy();
        var body = (ObjectNode) summary.get("response");
        body.put("revision", revision);
        if (!pending) ((ObjectNode) body.at("/agents/1")).put("bindingId", binding);
        var projection = (ObjectNode) snapshot.get("response");
        projection.put("revision", 100 + revision).put("available", !pending).set("agents", body.get("agents"));
        availability = snapshot;
        detail = summary;
    }

    private void invokeWriter(SubprojectClient child, String binding) throws Exception {
        send = sp2.get("send").deepCopy();
        ((ObjectNode) send.get("response")).put("taskId", "task_" + binding);
        assertEquals("task_" + binding, child.invoke("writer", SendMessageRequest.ofText("x")).getTask().getId());
        assertEquals(binding, calls.get(calls.size() - 1).body.get("bindingId").asText());
    }

    @Test void ac15OriginalLeaseSurvivesBothTransfersAndDropsOldBindings() throws Exception {
        var parent = parent();
        try (var child = parent.openSubproject("WS-001")) {
            child.refresh();
            var original = client.project(id);
            ownership(7, "bind_a1");
            assertEquals(7, child.status().revision());
            invokeWriter(child, "bind_a1");
            assertEquals(7, child.status().revision());
            for (int revision : List.of(8, 10)) {
                ownership(revision, null);
                assertEquals(Subproject.Status.PENDING_CONFIGURATION, child.status().status());
                assertNull(original.status("writer").bindingId());
                var denied = assertThrows(SubprojectException.class,
                        () -> child.invoke("writer", SendMessageRequest.ofText("x")));
                assertEquals("agent_not_configured", denied.getCode());
                assertFalse(denied.isRetryable());
                String next = revision == 8 ? "bind_b2" : "bind_a3";
                ownership(revision + 1, next);
                assertEquals(Subproject.Status.PARTIALLY_AVAILABLE, child.status().status());
                assertSame(original, client.project(id));
                invokeWriter(child, next);
            }
            ownership(7, "bind_a1");
            assertEquals("invalid_response", assertThrows(SubprojectException.class, child::refresh).getCode());
            assertEquals("bind_a3", original.status("writer").bindingId());
            assertEquals(3, calls.stream().filter(c -> c.path.endsWith("/messages:send")).count());
            assertEquals(2, calls.stream().filter(c -> c.path.equals("/v1/handshake")).count());
            assertTrue(calls.stream().allMatch(c -> "Bearer fixture".equals(c.token)));
        }
        assertEquals(1, client.status().items().size());
    }

    @Test void lateDetailCannotRestoreOldOwner() throws Exception {
        try (var child = parent().openSubproject("WS-001")) {
            child.refresh();
            ownership(7, "bind_a1");
            blockDetail = true;
            var old = pool.submit(child::status);
            assertTrue(detailStarted.await(2, TimeUnit.SECONDS));
            blockDetail = false;
            ownership(8, null);
            assertEquals(8, child.status().revision());
            releaseDetail.countDown();
            var failure = assertThrows(ExecutionException.class, () -> old.get(2, TimeUnit.SECONDS));
            assertEquals("invalid_response", ((SubprojectException) failure.getCause()).getCode());
            assertFalse(client.project(id).agent("writer").isAvailable());
        }
    }

    @Test void transferBetweenConditionalHeartbeatAndDetailInvalidatesValidator() throws Exception {
        try (var child = parent().openSubproject("WS-001")) {
            child.refresh();
            ownership(7, "bind_a1");
            child.status();
            ownership(8, null);
            availability = mapper.createObjectNode().put("http", 304);
            assertEquals(8, child.status().revision());
            assertNotNull(validator);
            assertTrue(client.project(id).plan().orElseThrow().project().agents().isEmpty());
            assertFalse(client.project(id).agent("writer").isAvailable());
            var error = assertThrows(SubprojectException.class, () -> child.invoke("writer", SendMessageRequest.ofText("x")));
            assertEquals("agent_not_configured", error.getCode());
            assertThrows(SubprojectException.class, child::refresh);
            assertNull(validator);
            ownership(9, "bind_b2");
            child.status();
            invokeWriter(child, "bind_b2");
        }
    }

    @Test void inFlightHeartbeatCannotRestoreBindingsInvalidatedByDetail() throws Exception {
        try (var child = parent().openSubproject("WS-001")) {
            child.refresh();
            ownership(7, "bind_a1");
            var old = availability;
            ownership(8, null);
            availability = old;
            blockDetail = true;
            var reading = pool.submit(child::status);
            assertTrue(detailStarted.await(2, TimeUnit.SECONDS));
            block = true;
            var heartbeat = pool.submit(() -> { child.refresh(); return null; });
            assertTrue(started.await(2, TimeUnit.SECONDS));
            releaseDetail.countDown();
            assertEquals(8, reading.get(2, TimeUnit.SECONDS).revision());
            release.countDown();
            assertThrows(ExecutionException.class, () -> heartbeat.get(2, TimeUnit.SECONDS));
            assertFalse(client.project(id).agent("writer").isAvailable());
        }
    }

    @Test void deniedLeaseAndRotatedKeyDoNotShareState() throws Exception {
        var parent = parent();
        try (var child = parent.openSubproject("WS-001")) {
            child.refresh();
            ownership(9, "bind_b2");
            child.status();
            detail = wire.get("denied");
            assertEquals("project_inaccessible", assertThrows(SubprojectException.class, child::status).getCode());
            assertTrue(client.project(id).plan().isEmpty());
            assertTrue(parent.isAvailable());
            assertThrows(SubprojectException.class, () -> child.invoke("writer", SendMessageRequest.ofText("x")));
        }
        client.close();
        calls.clear();
        client = Corgi.connect(new Corgi.Options(endpoint, "rotated", List.of("testing"))
                .allowInsecureHttp(true).clock(Clock.fixed(Instant.parse("2026-01-01T00:00:00Z"), ZoneOffset.UTC)));
        assertTrue(client.waitUntilAvailable(Duration.ofSeconds(3)));
        try (var child = client.project().openSubproject("WS-001")) {
            child.refresh();
            ownership(10, null);
            assertEquals(10, child.status().revision());
            assertNull(validator);
            assertTrue(calls.stream().allMatch(c -> "Bearer rotated".equals(c.token)));
            assertFalse(client.project(id).agent("writer").isAvailable());
        }
    }
}
