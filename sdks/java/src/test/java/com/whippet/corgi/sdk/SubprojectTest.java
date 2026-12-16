package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.*;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.sun.net.httpserver.HttpServer;
import com.whippet.corgi.sdk.admin.CorgiAdminClient;
import com.whippet.corgi.sdk.admin.CorgiAdminClient.*;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.file.Path;
import java.time.*;
import java.util.*;
import java.util.concurrent.CopyOnWriteArrayList;
import org.junit.jupiter.api.*;
import static org.junit.jupiter.api.Assertions.*;
import static com.whippet.corgi.sdk.Subproject.Status.PENDING_CONFIGURATION;

@Timeout(12)
class SubprojectTest {
    private final ObjectMapper mapper = HttpTransport.createObjectMapper();
    private final JsonNode wire = mapper.readTree(Path.of("../../integration/testdata/subproject/cases.json")
            .toFile()).get("wire");
    private final Path samples = Path.of(System.getProperty("subproject.samples", "../../integration/testdata/subproject"));
    private final JsonNode sp3 = mapper.readTree(samples.resolve("sp3.json").toFile()).required("wire");
    private final String parentId = wire.at("/parentHello/response/projects/0/id").asText();
    private final String childId = wire.at("/detail/response/id").asText();
    private final String path = "/v1/projects/" + parentId + "/subprojects";
    private final HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
    private final String endpoint = "http://127.0.0.1:" + server.getAddress().getPort();
    private record Call(String method, String uri, String auth, String key, String body) {}
    private final List<Call> calls = new CopyOnWriteArrayList<>();
    private volatile JsonNode reply;
    private volatile boolean drop;
    private CorgiClient client;

    SubprojectTest() throws IOException {
        server.createContext("/", exchange -> {
            try (exchange) {
                var headers = exchange.getRequestHeaders();
                var uri = exchange.getRequestURI().toString();
                var call = new Call(exchange.getRequestMethod(), uri, headers.getFirst("Authorization"),
                        headers.getFirst("Idempotency-Key"),
                        new String(exchange.getRequestBody().readAllBytes(), java.nio.charset.StandardCharsets.UTF_8));
                var sample = reply;
                if (uri.equals("/v1/handshake")) sample = wire.get("parentHello");
                else {
                    calls.add(call);
                    if (drop) {
                        drop = false;
                        return;
                    }
                }
                if (sample.has("responseHeaders"))
                    exchange.getResponseHeaders().set("Retry-After", sample.at("/responseHeaders/Retry-After").asText());
                byte[] bytes = mapper.writeValueAsBytes(sample.get("response"));
                exchange.sendResponseHeaders(sample.path("http").asInt(200), bytes.length);
                exchange.getResponseBody().write(bytes);
            }
        });
        server.start();
    }

    @AfterEach void stop() {
        if (client != null) client.close();
        server.stop(0);
    }

    private ProjectClient connect(RetryPolicy retry) throws InterruptedException {
        client = Corgi.connect(new Corgi.Options(endpoint, "fixture", List.of("testing"))
                .allowInsecureHttp(true).retryPolicy(retry)
                .clock(Clock.fixed(Instant.parse("2026-01-01T00:00:00Z"), ZoneOffset.UTC)));
        assertTrue(client.waitUntilAvailable(Duration.ofSeconds(3)));
        return client.project();
    }

    private Subproject create(ProjectClient project, String sample) throws IOException {
        reply = wire.get(sample);
        var body = reply.get("body");
        var key = reply.at("/headers/Idempotency-Key").textValue();
        var result = project.createSubproject(body.get("externalProjectId").textValue(), body.get("name").asText(), key);
        var call = calls.get(calls.size() - 1);
        assertEquals(path, call.uri());
        assertEquals("POST", call.method());
        assertEquals("Bearer fixture", call.auth());
        assertEquals(key, call.key());
        assertEquals(body, mapper.readTree(call.body()));
        assertEquals(reply.get("response"), mapper.readTree(mapper.writeValueAsBytes(result)));
        return result;
    }

    @Test void createReplayAndRecoverAfterLostResponse() throws Exception {
        var project = connect(RetryPolicy.defaults());
        var first = create(project, "createWorkspace");
        assertEquals(first, create(project, "replay"));
        for (var sample : List.of("createProject", "dot", "doubleDot", "caseDistinct", "maxLength"))
            create(project, sample);
        calls.clear();
        reply = wire.get("replay");
        drop = true;
        assertEquals(first, project.createSubproject(first.externalProjectId(), first.name()));
        assertEquals(2, calls.size());
        assertFalse(calls.get(0).key().isBlank());
        assertEquals(calls.get(0), calls.get(1));
    }

    @Test void conflictIsNotRetriedAndExplicitKeySurvivesDisconnect() throws Exception {
        var project = connect(RetryPolicy.defaults());
        assertThrows(SubprojectException.class, () -> create(project, "idempotency_conflict"));
        assertEquals(1, calls.size());
        drop = true;
        create(project, "replay");
        assertEquals(3, calls.size());
        assertEquals(calls.get(1), calls.get(2));
    }

    @Test void validationBeforeNetwork() throws Exception {
        var project = connect(RetryPolicy.noRetry());
        for (var sample : List.of("empty", "tooLong", "slash", "unicode", "newline", "blankName",
                "missingExternalProjectId", "missingName", "missingKey")) {
            var item = wire.get(sample);
            assertThrows(CorgiApiException.class, () -> project.createSubproject(
                    item.at("/body/externalProjectId").textValue(), item.at("/body/name").textValue(),
                    item.at("/headers/Idempotency-Key").textValue()), sample);
        }
        assertThrows(CorgiApiException.class, () -> project.getSubproject("testing"));
        assertThrows(CorgiApiException.class, () -> project.subproject(null));
        assertThrows(CorgiApiException.class, () -> project.listSubprojects(null, null, 101, null));
        assertTrue(calls.isEmpty());
    }

    @Test void listLookupAndDetail() throws Exception {
        var project = connect(RetryPolicy.noRetry());
        reply = wire.get("list");
        assertEquals("..", project.subproject("..").orElseThrow().externalProjectId());
        assertEquals(new Call("GET", path + "?externalProjectId=..", "Bearer fixture", null, ""), calls.get(0));
        assertThrows(CorgiApiException.class, () -> project.subproject("WS-001"));
        reply = mapper.readTree("{\"response\":{\"subprojects\":[],\"nextCursor\":null}}");
        assertTrue(project.subproject("ws-001").isEmpty());
        assertNull(project.listSubprojects(null, PENDING_CONFIGURATION, 100, "+/=").nextCursor());
        assertEquals(path + "?status=PENDING_CONFIGURATION&limit=100&cursor=%2B%2F%3D", calls.get(3).uri());
        reply = wire.get("detail");
        var detail = project.getSubproject(childId);
        assertEquals(path + "/" + childId, calls.get(4).uri());
        assertEquals(PENDING_CONFIGURATION, detail.status());
        assertEquals(2, detail.agents().size());
        var agent = detail.agents().get(0);
        assertNull(agent.bindingId());
        assertEquals("agent_not_configured", agent.error().code());
        assertFalse(agent.error().retryable());
    }

    @Test void errorsPreserveContextAndChildDenialDoesNotStopParent() throws Exception {
        var project = connect(RetryPolicy.noRetry());
        for (var sample : List.of("wrongParent", "missing", "denied", "otherClient")) {
            reply = wire.get(sample);
            var error = assertThrows(SubprojectException.class, () -> project.getSubproject(childId));
            assertEquals(404, error.getStatusCode());
            assertEquals("project_inaccessible", error.getCode());
        }
        for (var code : List.of("forbidden", "invalid_state", "subproject_limit_exceeded",
                "external_project_id_conflict", "idempotency_conflict", "rate_limited", "credential_suspended")) {
            var error = assertThrows(SubprojectException.class, () -> create(project, code));
            assertEquals(code, error.getCode());
            assertEquals(reply.get("http").asInt(), error.getStatusCode());
            assertEquals("WS-001", error.getExternalProjectId());
            assertEquals(reply.at("/headers/Idempotency-Key").asText(), error.getIdempotencyKey());
            assertEquals(code.equals("rate_limited"), error.isRetryable());
            if (error.isRetryable()) assertEquals(Duration.ofSeconds(12), error.getRetryAfter());
        }
        assertTrue(project.plan().isEmpty());
    }

    @Test void creationRequiresEffectivePermissionButListingStillWorks() throws Exception {
        ((ObjectNode) wire.at("/parentHello/response/projects/0/permissions")).put("createSubproject", false);
        var project = connect(RetryPolicy.defaults());
        assertEquals("forbidden", assertThrows(SubprojectException.class, () -> create(project, "createWorkspace")).getCode());
        assertTrue(calls.isEmpty());
        reply = wire.get("list");
        assertEquals(1, project.listSubprojects().subprojects().size());
    }

    @Test void batchPreservesVisibilityOrderDuplicatesAndHasNoChildTimers() throws Exception {
        ((ObjectNode) wire.at("/parentHello/response/projects/0/permissions")).put("createSubproject", false);
        var parent = connect(RetryPolicy.defaults());
        int timers = client.scheduler.getQueue().size();
        reply = sp3.get("batch").deepCopy();
        var ids = List.of("WS-001", "hidden", "WS-001");
        var rows = parent.subprojectStatuses(ids);
        assertEquals(reply.get("body"), mapper.readTree(calls.get(0).body()));
        assertEquals(path + "/status-query", calls.get(0).uri());
        assertEquals("POST", calls.get(0).method());
        assertNull(calls.get(0).key());
        assertEquals(rows.get(0).subproject(), rows.get(2).subproject());
        assertEquals(2, rows.get(2).index());
        assertNull(rows.get(1).subproject());
        assertEquals("project_inaccessible", rows.get(1).error().code());
        assertThrows(CorgiApiException.class, () -> parent.subprojectStatuses(List.of()));
        assertThrows(CorgiApiException.class, () -> parent.subprojectStatuses(Collections.nCopies(101, "x")));
        assertThrows(CorgiApiException.class, () -> parent.subprojectStatuses(List.of("a/b")));
        assertEquals(1, calls.size());
        var first = (ObjectNode) reply.at("/response/results/0");
        first.put("index", 1);
        assertThrows(CorgiApiException.class, () -> parent.subprojectStatuses(ids));
        var results = ((ObjectNode) reply.get("response")).putArray("results");
        for (int j = 0; j < 100; j++) results.add(first.deepCopy().put("index", j));
        assertEquals(100, parent.subprojectStatuses(Collections.nCopies(100, "WS-001")).size());
        assertEquals(1, client.status().items().size());
        assertEquals(timers, client.scheduler.getQueue().size());
    }

    @Test void revisionedMutationsDoNotStartTrackingOrReplayConflicts() throws Exception {
        var parent = connect(RetryPolicy.defaults());
        reply = sp3.get("rename");
        var renamed = parent.renameSubproject(childId, "更名", 1);
        assertEquals(2, renamed.revision());
        assertEquals("PATCH", calls.get(0).method());
        assertEquals(path + "/" + childId, calls.get(0).uri());
        assertEquals(reply.get("body"), mapper.readTree(calls.get(0).body()));
        reply = sp3.get("stale");
        assertEquals("revision_conflict", assertThrows(SubprojectException.class,
                () -> parent.renameSubproject(childId, "更名", 1)).getCode());
        reply = sp3.get("archive");
        assertEquals(Subproject.Status.ARCHIVED, parent.archiveSubproject(childId, "完成", 2).status());
        assertEquals("POST", calls.get(2).method());
        assertEquals(path + "/" + childId + "/archive", calls.get(2).uri());
        assertEquals(reply.get("body"), mapper.readTree(calls.get(2).body()));
        assertEquals(3, calls.size());
        assertEquals(1, client.status().items().size());
        assertTrue(calls.stream().allMatch(call -> call.key() == null));
    }

    private void matchAdmin(int index) throws IOException {
        var call = calls.get(index);
        assertEquals("Bearer admin", call.auth());
        assertEquals(reply.get("method").asText(), call.method());
        assertEquals(reply.get("path").asText(), call.uri());
        if (reply.has("body")) assertEquals(reply.get("body"), mapper.readTree(call.body()));
    }

    @Test void separateAdminGrantRevisionsImpactAndLifecycle() throws Exception {
        var admin = CorgiAdminClient.builder().baseUrl(endpoint).allowInsecureHttp(true).token("admin").build();
        reply = sp3.get("grantCreate");
        var grant = admin.createSubprojectAccess("demo", childId,
                new CreateGrant("demo", "ac_audit", 3, true, false, false, false, "核准查核"));
        assertEquals(mapper.treeToValue(reply.get("response"), Grant.class), grant);
        matchAdmin(0);
        reply = sp3.get("grantList");
        assertEquals(List.of(grant), admin.listSubprojectAccess("demo", childId));
        matchAdmin(1);
        reply = sp3.get("impact");
        assertEquals(List.of(new GrantImpact(childId, false, true, false)),
                admin.subprojectAccessImpact("demo", parentId, "ac_audit"));
        matchAdmin(2);
        var revoke = new UpdateGrant(grant.revision(), false, false, false, false, "結束查核");
        reply = sp3.get("grantRevoke");
        var revoked = admin.updateSubprojectAccess("demo", childId, grant.grantId(), revoke);
        assertEquals(mapper.treeToValue(reply.get("response"), Grant.class), revoked);
        matchAdmin(3);
        reply = sp3.get("grantStale");
        assertEquals("revision_conflict", assertThrows(CorgiApiException.class,
                () -> admin.updateSubprojectAccess("demo", childId, grant.grantId(), revoke)).getCode());
        matchAdmin(4);
        reply = sp3.get("adminRename");
        assertEquals(2, admin.renameSubproject("demo", childId, "更名", 1).revision());
        matchAdmin(5);
        reply = sp3.get("adminArchive");
        assertEquals(Subproject.Status.ARCHIVED, admin.archiveSubproject("demo", childId, "完成", 2).status());
        matchAdmin(6);
        reply = sp3.get("grantCrossWorkspace");
        assertEquals("project_inaccessible", assertThrows(CorgiApiException.class,
                () -> admin.createSubprojectAccess("demo", childId, new CreateGrant(
                        "other", "ac_audit", 3, true, false, false, false, "核准查核"))).getCode());
        matchAdmin(7);
    }

    @Test void batchWirePreviewAndApply() throws Exception {
        var admin = CorgiAdminClient.builder().baseUrl(endpoint).allowInsecureHttp(true).token("admin").build();
        var items = new ArrayList<BatchItem>();
        reply = sp3.get("batchPreview");
        for (var row : reply.at("/body/items"))
            items.add(new BatchItem(mapper.treeToValue(row, BindingPlan.class), row.get("activate").asBoolean()));
        var preview = admin.previewSubprojectBindingBatch("demo", items);
        matchAdmin(0);
        reply = sp3.get("batchApply");
        var applied = admin.applySubprojectBindingBatch("demo", items, preview);
        matchAdmin(1);
        assertTrue(applied.results().get(0).result().activated());
        assertEquals("project_inaccessible", applied.results().get(1).error().code());
        assertEquals("revision_conflict", applied.results().get(2).error().code());
        assertEquals(2, calls.size());
    }

    @Test void batchActivateAndPartialApplyPreservePerItemFailures() throws Exception {
        var admin = CorgiAdminClient.builder().baseUrl(endpoint).allowInsecureHttp(true).token("admin").build();
        var change = new BindingChange("writer", "pub_writer", 1, true);
        var items = new ArrayList<BatchItem>();
        var results = new ArrayList<BatchRow>();
        var batchId = "batch_" + "a".repeat(43);
        for (int i = 0; i < 20; i++) {
            String id = childId.substring(0, childId.length() - 2) + "%02x".formatted(i);
            items.add(new BatchItem(new BindingPlan(id, 1, List.of(change), i == 0 ? "ac_audit" : null), i != 0));
            results.add(new BatchRow(i, id, new BatchBindingResult(id, 1, "sha256:" + "%064x".formatted(i),
                    List.of(), List.of(), null, false), null));
        }
        assertThrows(IllegalArgumentException.class, () -> admin.previewSubprojectBindingBatch("demo", List.of()));
        assertThrows(IllegalArgumentException.class, () -> admin.previewSubprojectBindingBatch("demo",
                List.of(items.get(0), items.get(0))));
        reply = mapper.valueToTree(Map.of("response", new BindingBatch(batchId, results)));
        var preview = admin.previewSubprojectBindingBatch("demo", items);
        var request = mapper.readTree(calls.get(0).body());
        assertFalse(request.has("batchId"));
        assertEquals("ac_audit", request.at("/items/0/accessClient").asText());
        assertFalse(request.at("/items/1").has("accessClient"));
        assertEquals("false", request.at("/items/0/activate").asText());
        assertEquals("true", request.at("/items/1/activate").asText());
        assertEquals("writer", request.at("/items/1/bindings/0/name").asText());
        for (int i = 0; i < results.size(); i++) {
            var row = results.get(i);
            results.set(i, new BatchRow(i, row.projectId(), i >= 18 ? null :
                    new BatchBindingResult(row.projectId(), 2, row.result().previewHash(), List.of(), List.of(),
                            "audit", i != 0), i < 18 ? null :
                    new BatchError(i == 18 ? "revision_conflict" : "project_inaccessible", "Rejected")));
        }
        reply = mapper.valueToTree(Map.of("response", new BindingBatch(batchId, results)));
        var applied = admin.applySubprojectBindingBatch("demo", items, preview);
        assertEquals(results, applied.results());
        var body = mapper.readTree(calls.get(1).body());
        assertEquals(batchId, body.get("batchId").asText());
        assertEquals("ac_audit", body.at("/items/0/accessClient").asText());
        assertFalse(body.at("/items/1").has("accessClient"));
        for (int i = 0; i < 20; i++)
            assertEquals(preview.results().get(i).result().previewHash(), body.at("/items/" + i + "/previewHash").asText());
        assertEquals(2, calls.size());
    }

    @Test void adminOverviewAndRevisionedPolicyWrites() throws Exception {
        var admin = CorgiAdminClient.builder().baseUrl(endpoint).allowInsecureHttp(true).token("admin").build();
        var row = (ObjectNode) wire.at("/createWorkspace/response").deepCopy();
        row.put("workspaceId", "demo").put("accessClient", "ac_erp")
                .put("createdAt", "2026-01-01T00:00:00Z").putNull("lastUsedAt");
        reply = mapper.readTree("""
                {"response":{"revision":1,"limit":100,"activeCount":1,"pendingCount":1,
                 "latestRejection":{"at":"2026-01-01T00:00:00Z","code":"forbidden"},
                 "clients":[{"accessClient":"ac_erp","name":"ERP","createSubproject":false,"rateLimit":10,"revision":1}],
                 "subprojects":[%s]}}
                """.formatted(row));
        var overview = admin.listSubprojects("demo", parentId);
        String ws = "/v1/admin/workspaces/demo";
        String parent = ws + "/projects/" + parentId;
        assertEquals(new Call("GET", parent + "/subprojects", "Bearer admin", null, ""), calls.get(0));
        assertEquals(100, overview.limit());
        assertEquals("forbidden", overview.latestRejection().code());
        assertEquals(10, overview.clients().get(0).rateLimit());
        assertNull(overview.subprojects().get(0).lastUsedAt());
        assertEquals(childId, overview.subprojects().get(0).id());
        reply = mapper.readTree("{\"response\":{\"revision\":2,\"auditId\":\"audit-1\"}}");
        var result = admin.updateSubprojectPolicy("demo", parentId, new SubprojectPolicy(1, null, "ac_erp", true));
        assertEquals("audit-1", result.auditId());
        assertEquals("PATCH", calls.get(1).method());
        assertEquals(parent + "/subproject-policy", calls.get(1).uri());
        assertEquals(mapper.readTree("{\"revision\":1,\"accessClient\":\"ac_erp\",\"createSubproject\":true}"),
                mapper.readTree(calls.get(1).body()));
        assertEquals(2, admin.updateSubprojectRateLimit("demo", "ac_erp", new SubprojectRatePolicy(1, 20)).revision());
        assertEquals("PATCH", calls.get(2).method());
        assertEquals(ws + "/access-clients/ac_erp/subproject-policy", calls.get(2).uri());
        assertEquals(mapper.readTree("{\"revision\":1,\"rateLimit\":20}"), mapper.readTree(calls.get(2).body()));
        assertThrows(IllegalArgumentException.class, () -> new SubprojectPolicy(1, null, "ac_erp", null));
        assertThrows(IllegalArgumentException.class, () -> new SubprojectPolicy(1, 0, null, null));
        assertThrows(IllegalArgumentException.class, () -> new SubprojectRatePolicy(1, 0));
        reply = wire.get("stale");
        assertEquals("revision_conflict", assertThrows(CorgiApiException.class, () ->
                admin.updateSubprojectPolicy("demo", parentId, new SubprojectPolicy(1, 120, null, null))).getCode());
        assertEquals(4, calls.size());
    }

    @Test void ac14TransferContract() throws Exception {
        var admin = CorgiAdminClient.builder().baseUrl(endpoint).allowInsecureHttp(true).token("admin").build();
        var wire4 = mapper.readTree(samples.resolve("sp4.json").toFile()).required("wire");
        String id = wire4.at("/request/response/transferId").asText();
        for (var entry : wire4.properties()) {
            var name = entry.getKey();
            reply = entry.getValue();
            var body = reply.path("body");
            String key = reply.at("/headers/Idempotency-Key").textValue();
            int before = calls.size();
            java.util.concurrent.Callable<Object> invoke = () -> switch (name) {
                case "preview", "readOnly", "oldProjection" -> admin.previewSubprojectTransfer("alpha", childId);
                case "inbox", "acceptedList", "noSession" -> Map.of("transfers", admin.listSubprojectTransfers("beta"));
                case "request", "immediate", "missingKey", "blankReason", "staleRevision", "keyConflict", "alreadyPending" ->
                    admin.requestSubprojectTransfer("alpha", childId, new TransferRequest(
                            body.get("targetWorkspaceId").asText(), body.get("reason").asText(), body.get("epoch").asLong(),
                            body.get("revision").asLong(), body.get("acceptImmediately").asBoolean()), key);
                default -> {
                    var decision = new TransferDecision(body.get("epoch").asLong(), body.get("revision").asLong(),
                            body.get("reason").asText());
                    yield switch (name) {
                        case "accept", "staleEpoch" -> admin.acceptSubprojectTransfer("beta", id, decision);
                        case "wrongSide" -> admin.acceptSubprojectTransfer("alpha", id, decision);
                        case "reject", "emptyDecision" -> admin.rejectSubprojectTransfer("beta", id, decision);
                        case "cancel" -> admin.cancelSubprojectTransfer("alpha", id, decision);
                        default -> throw new AssertionError(name);
                    };
                }
            };
            int http = reply.get("http").asInt();
            if (http == 400) {
                assertThrows(IllegalArgumentException.class, invoke::call);
                assertEquals(before, calls.size());
                continue;
            }
            if (http == 200) {
                assertEquals(reply.get("response"), mapper.readTree(mapper.writeValueAsBytes(invoke.call())), name);
            } else {
                var error = assertThrows(CorgiApiException.class, invoke::call);
                assertEquals(http, error.getStatusCode());
                assertEquals(reply.at("/response/error/code").asText(), error.getCode());
                assertFalse(error.isRetryable());
            }
            assertEquals(before + 1, calls.size());
            var call = calls.get(before);
            assertEquals("Bearer admin", call.auth());
            assertEquals(reply.get("method").asText(), call.method());
            assertEquals(reply.get("path").asText(), call.uri());
            assertEquals(key, call.key());
            assertEquals(body, mapper.readTree(call.body()));
        }
        assertThrows(IllegalArgumentException.class, () -> new TransferDecision(1, 7, "字".repeat(501)));
    }
}
