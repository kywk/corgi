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
}
