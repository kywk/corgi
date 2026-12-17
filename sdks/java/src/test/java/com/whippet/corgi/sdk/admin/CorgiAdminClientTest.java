package com.whippet.corgi.sdk.admin;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import com.whippet.corgi.sdk.HttpTransport;
import com.whippet.corgi.sdk.RequestOptions;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.List;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.*;

class CorgiAdminClientTest {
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
    void taskBudgetUsesMinorUnitsAndExpectedVersion() throws IOException {
        var seen = new AtomicReference<String>();
        var body = new AtomicReference<JsonNode>();
        String path = "/v1/admin/workspaces/ws/task-budgets";
        server.createContext(path, ex -> {
            seen.set(ex.getRequestMethod() + " " + ex.getRequestURI());
            if ("PUT".equals(ex.getRequestMethod()) && body.getAndSet(MAPPER.readTree(ex.getRequestBody())) != null) {
                sendJson(ex, 409, "{}");
                return;
            }
            sendJson(ex, 200, """
                    {"scope":"parent","subject_id":"p:1","period":"month","currency":"USD",
                     "from":"2026-01-01T00:00:00Z","before":"2026-02-01T00:00:00Z","mode":"none",
                     "limit_minor":"0","version":0,"settled_minor":"9007199254740993","reserved_minor":"2","state":"normal"}
                    """);
        });
        var admin = CorgiAdminClient.builder().baseUrl(baseUrl).allowInsecureHttp(true).token("fixture").build();
        var at = Instant.parse("2026-01-01T00:00:00Z");
        var current = admin.getTaskBudget("ws", new CorgiAdminClient.TaskBudgetQuery("parent", "p:1", "month", "USD", at));
        assertEquals("GET " + path + "?scope=parent&subject_id=p%3A1&period=month&currency=USD&at=2026-01-01T00%3A00%3A00Z", seen.get());
        assertEquals(at, current.from());
        assertEquals("9007199254740993", current.settledMinor());
        assertEquals("2", current.reservedMinor());
        assertEquals("none", current.mode());
        var reason = "🌱".repeat(256);
        var request = new CorgiAdminClient.PutTaskBudgetRequest("parent", current.subjectId(), "month", "USD",
                "hard", current.settledMinor(), current.version(), reason);
        assertEquals("normal", admin.putTaskBudget("ws", request).state());
        assertEquals("PUT " + path, seen.get());
        assertEquals(MAPPER.readTree("""
                {"scope":"parent","subject_id":"p:1","period":"month","currency":"USD","mode":"hard",
                 "limit_minor":"9007199254740993","expected_version":0,"reason":"%s"}
                """.formatted(reason)), body.get());
        var conflict = assertThrows(com.whippet.corgi.sdk.CorgiApiException.class, () -> admin.putTaskBudget("ws", request));
        assertEquals(409, conflict.getStatusCode());
        for (String id : List.of("p+1", "x".repeat(129)))
            assertThrows(IllegalArgumentException.class, () -> new CorgiAdminClient.TaskBudgetQuery(
                    "parent", id, "month", "USD", at));
        assertThrows(IllegalArgumentException.class, () -> new CorgiAdminClient.PutTaskBudgetRequest(
                "parent", "p", "month", "USD", "hard", "9223372036854775808", 0, reason));
        for (String invalid : List.of(" ", reason + "a", "a\0b"))
            assertThrows(IllegalArgumentException.class, () -> new CorgiAdminClient.PutTaskBudgetRequest(
                    "parent", "p", "month", "USD", "shadow", "10", 0, invalid));
    }

    @Test
    void sessionCookieFlowForTokenLoginLdapLoginGetSessionAndLogout() {
        AtomicReference<String> seenOrigin = new AtomicReference<>();
        AtomicReference<String> seenCookie = new AtomicReference<>();
        AtomicReference<String> seenLoginBody = new AtomicReference<>();

        server.createContext("/v1/admin/session/ldap", exchange -> {
            seenOrigin.set(exchange.getRequestHeaders().getFirst("Origin"));
            seenLoginBody.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
            exchange.getResponseHeaders().add(
                    "Set-Cookie",
                    "gateway_admin_session=ldap-sess-123; Path=/v1/admin; HttpOnly; SameSite=Strict");
            sendJson(exchange, 200, """
                    {"actor":{"kind":"human","id":"actor-ldap-1","role":"workspace admin"},"assignments":[],"workspaces":[]}
                    """);
        });
        server.createContext("/v1/admin/session", exchange -> {
            String method = exchange.getRequestMethod();
            seenOrigin.set(exchange.getRequestHeaders().getFirst("Origin"));
            if ("POST".equals(method)) {
                seenLoginBody.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
                exchange.getResponseHeaders().add(
                        "Set-Cookie",
                        "gateway_admin_session=boot-sess-999; Path=/v1/admin; HttpOnly; SameSite=Strict");
                sendJson(exchange, 200, """
                        {"actor":{"kind":"bootstrap","id":"bootstrap","role":"superadmin"},"assignments":[],"workspaces":[]}
                        """);
            } else if ("GET".equals(method)) {
                seenCookie.set(exchange.getRequestHeaders().getFirst("Cookie"));
                sendJson(exchange, 200, """
                        {"actor":{"kind":"human","id":"actor-ldap-1","role":"workspace admin"},"assignments":[],"workspaces":[{"id":"ws-notes","project_ids":["pr-notes"]}]}
                        """);
            } else if ("DELETE".equals(method)) {
                seenCookie.set(exchange.getRequestHeaders().getFirst("Cookie"));
                exchange.getResponseHeaders().add(
                        "Set-Cookie",
                        "gateway_admin_session=; Path=/v1/admin; Max-Age=0; HttpOnly; SameSite=Strict");
                exchange.sendResponseHeaders(204, -1);
                exchange.close();
            }
        });

        CorgiAdminClient admin = CorgiAdminClient.builder()
                .baseUrl(baseUrl)
                .origin("https://admin.example.invalid")
                .allowInsecureHttp(true)
                .build();

        AdminSession bootSession = admin.loginWithToken("bootstrap-secret", "initial setup");
        assertEquals("superadmin", bootSession.getActor().getRole());
        assertEquals("boot-sess-999", admin.getSessionCookie());
        assertEquals("https://admin.example.invalid", seenOrigin.get());
        assertTrue(seenLoginBody.get().contains("\"admin_token\":\"bootstrap-secret\""));
        assertTrue(seenLoginBody.get().contains("\"reason\":\"initial setup\""));

        AdminSession ldapSession = admin.loginWithLdap("operator", "p@ss");
        assertEquals("actor-ldap-1", ldapSession.getActor().getId());
        assertEquals("ldap-sess-123", admin.getSessionCookie());
        assertTrue(seenLoginBody.get().contains("\"username\":\"operator\""));

        AdminSession current = admin.getSession();
        assertEquals("gateway_admin_session=ldap-sess-123", seenCookie.get());
        assertEquals("ws-notes", current.getWorkspaces().get(0).getId());

        admin.logout();
        assertNull(admin.getSessionCookie());
    }

    @Test
    void consumersCrudRoutes() {
        AtomicReference<String> seenAuth = new AtomicReference<>();
        AtomicReference<String> seenPutBody = new AtomicReference<>();

        server.createContext("/v1/admin/workspaces/ws-1/projects/pr-1/consumers", exchange -> {
            seenAuth.set(exchange.getRequestHeaders().getFirst("Authorization"));
            String method = exchange.getRequestMethod();
            String path = exchange.getRequestURI().getPath();
            if ("GET".equals(method) && path.endsWith("/consumers")) {
                sendJson(exchange, 200, """
                        {"consumers":[{"consumer_id":"notes-web","enabled":true,"actions":["discover","invoke"],"targets":["notes-summary"],"issuer":"https://idp.example","client_id":"notes-web"}]}
                        """);
            } else if ("GET".equals(method) && path.endsWith("/consumers/notes-web")) {
                sendJson(exchange, 200, """
                        {"consumer_id":"notes-web","enabled":true,"actions":["discover","invoke"],"targets":["notes-summary"],"issuer":"https://idp.example","client_id":"notes-web"}
                        """);
            } else if ("PUT".equals(method) && path.endsWith("/consumers/notes-web")) {
                seenPutBody.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
                sendJson(exchange, 200, """
                        {"consumer_id":"notes-web","accessClient":"ac_notes","enabled":true,"actions":["discover","invoke","read"],"targets":["notes-summary"],"issuer":"https://idp.example","client_id":"notes-web"}
                        """);
            }
        });

        CorgiAdminClient admin = CorgiAdminClient.builder()
                .baseUrl(baseUrl)
                .token("admin-bearer-token")
                .allowInsecureHttp(true)
                .build();

        List<ConsumerView> list = admin.listConsumers("ws-1", "pr-1");
        assertEquals(1, list.size());
        assertEquals("notes-web", list.get(0).getConsumerId());
        assertEquals("Bearer admin-bearer-token", seenAuth.get());

        ConsumerView single = admin.getConsumer("ws-1", "pr-1", "notes-web");
        assertEquals("https://idp.example", single.getIssuer());

        ConsumerView updated = admin.putConsumer(
                "ws-1",
                "pr-1",
                "notes-web",
                ConsumerGrant.builder()
                        .enabled(true)
                        .actions(List.of("discover", "invoke", "read"))
                        .targets(List.of("notes-summary"))
                        .issuer("https://idp.example")
                        .clientId("notes-web")
                        .accessClient("ac_notes")
                        .build());
        assertEquals("ac_notes", updated.getAccessClient());
        assertTrue(seenPutBody.get().contains("\"accessClient\":\"ac_notes\""));
        assertFalse(MAPPER.valueToTree(ConsumerGrant.builder().build()).has("accessClient"));
        assertEquals(3, updated.getActions().size());
        assertTrue(seenPutBody.get().contains("\"client_id\":\"notes-web\""));
    }

    @Test void accessClientRoutesAndExplicitKeySharing() {
        var actions = List.of("requestAgent", "registerSkill", "registerHarness");
        var grants = List.of(new ProjectGrant("A", true, actions, List.of(), false));
        String root = "/v1/admin/workspaces/W";
        String client = """
                {"accessClient":"ac_notes","name":"notes","enabled":true,"grants":[{"projectId":"A","enabled":true,
                "actions":["requestAgent","registerSkill","registerHarness"],"targets":[],"createSubproject":false}]}
                """;
        var calls = new java.util.concurrent.CopyOnWriteArrayList<String>();
        var bodies = new java.util.concurrent.CopyOnWriteArrayList<JsonNode>();
        server.createContext(root, ex -> {
            var path = ex.getRequestURI().getPath().substring(root.length());
            calls.add(ex.getRequestMethod() + " " + path);
            bodies.add(MAPPER.readTree(ex.getRequestBody()));
            String response = switch (path) {
                case "/access-clients" -> "{\"items\":[" + client + "],\"revision\":7}";
                case "/access-clients/ac_notes" -> ((ObjectNode) MAPPER.readTree(client)).put("revision", 8).toString();
                case "/api-keys" -> "{\"key\":{\"accessClient\":\"ac_notes\"}}";
                default -> "{\"accessClient\":\"ac_notes\"}";
            };
            sendJson(ex, 200, response);
        });
        var admin = CorgiAdminClient.builder().baseUrl(baseUrl).allowInsecureHttp(true).token("fixture").build();
        var page = admin.listAccessClients("W");
        var entry = page.items().get(0);
        assertEquals(grants, entry.grants());
        var update = new CorgiAdminClient.AccessClientUpdate("notes", true, grants, page.revision());
        var saved = admin.putAccessClient("W", entry.accessClient(), update);
        assertEquals(8, saved.revision());
        assertEquals(grants, saved.grants());
        var body = bodies.get(1);
        assertEquals(4, body.size());
        assertEquals("notes", body.get("name").textValue());
        assertTrue(body.get("enabled").booleanValue());
        assertEquals(7, body.get("revision").longValue());
        assertEquals(MAPPER.valueToTree(grants), body.get("grants"));
        var key = admin.createKey("W", new CreateKeyRequest("demo", null, null, "non_prod", "owner", "team",
                grants, saved.revision(), null, null, null, saved.accessClient()));
        assertEquals("ac_notes", bodies.get(2).get("accessClient").textValue());
        assertEquals("ac_notes", key.getKey().accessClient());
        assertEquals("ac_notes", admin.getKey("W", "L").accessClient());
        assertEquals(List.of("GET /access-clients", "PUT /access-clients/ac_notes", "POST /api-keys",
                "GET /api-keys/L"), calls);
    }

    @Test void settingsOnlyListHasNoManagementIdentifier() {
        server.createContext("/v1/admin/workspaces/W/api-keys", ex -> sendJson(ex, 200, """
                {"items":[{"id":"row-1","grants":[{"projectId":"A","enabled":true,"actions":[],"targets":[]}]}],"revision":4}
                """));
        var admin = CorgiAdminClient.builder().baseUrl(baseUrl).allowInsecureHttp(true).token("fixture").build();
        var row = admin.listKeys("W").items().get(0);
        assertNull(row.lineageId());
        assertEquals("A", row.grants().get(0).projectId());
    }

    @Test void workspaceLifecycleAndApproval() {
        var calls = new java.util.concurrent.CopyOnWriteArrayList<String>();
        var bodies = new java.util.concurrent.CopyOnWriteArrayList<JsonNode>();
        String key = """
                {"accessClient":"ac_notes","lineageId":"L","maskedKey":"***","revision":8,"grants":[{"projectId":"A","enabled":true,"actions":["invoke"],"targets":["x"]}]}
                """;
        server.createContext("/v1/admin/workspaces/W/", ex -> {
            String path = ex.getRequestURI().toString().substring("/v1/admin/workspaces/W".length());
            calls.add(ex.getRequestMethod() + " " + path);
            bodies.add(MAPPER.readTree(ex.getRequestBody()));
            String issued = "{\"key\":" + key + ",\"token\":\"once\"}";
            String body = switch (path) {
                case "/key-requests" -> ex.getRequestMethod().equals("GET") ? """
                        {"items":[{"id":"P","keyId":"K","status":"issued"}],"revision":8}
                        """ : """
                        {"accessClient":"ac_notes","id":"R"}
                        """;
                case "/api-keys" -> ex.getRequestMethod().equals("GET")
                        ? "{\"items\":[" + key + "],\"revision\":8}" : issued;
                case "/key-requests/R/issue", "/api-keys/L/rotate" -> issued;
                case "/api-keys/L/claim" -> """
                        {"owner":"next","handoverState":"none"}
                        """;
                case "/key-requests/R/approve" -> """
                        {"id":"R","revision":8,"status":"approved"}
                        """;
                default -> key;
            };
            sendJson(ex, path.endsWith("/issue") ? 201 : 200, body);
        });
        var admin = CorgiAdminClient.builder().baseUrl(baseUrl).allowInsecureHttp(true).token("fixture").build();
        var grant = new ProjectGrant("A", true, List.of("invoke"), List.of("x"), false);
        var grants = List.of(grant, new ProjectGrant("B", true, List.of("read"), List.of(), false));
        var create = new CreateKeyRequest("demo", "description", Instant.EPOCH, "non_prod", "actor", "team",
                grants, 7, null, null, null, null);
        assertEquals(8, admin.listKeys("W").revision());
        assertEquals("once", admin.createKey("W", create).getToken());
        assertEquals(grant, admin.getKey("W", "L").grants().get(0));
        admin.updateKey("W", "L", new UpdateKeyRequest(7, null, "edit", null, null, null, null, null, null));
        admin.updateKey("W", "L", new UpdateKeyRequest(7, null, null, null, null, null, grants, null, null));
        assertEquals("once", admin.rotateKey("W", "L", new RotateKeyRequest(7, null, 1)).getToken());
        admin.suspendKey("W", "L", 7, "pause");
        admin.resumeKey("W", "L", 7, "resume");
        admin.revokeKey("W", "L", 7, "retire");
        assertEquals("K", admin.listKeyRequests("W").items().get(0).keyId());
        var requested = admin.createKeyRequest("W", new CreateKeyRequest("prod", "reason", null, "prod", "actor", "team",
                grants, 7, null, null, null, "ac_notes"));
        assertEquals("ac_notes", requested.accessClient());
        assertEquals("ac_notes", bodies.get(10).get("accessClient").textValue());
        assertFalse(bodies.get(1).has("accessClient"));
        var approval = admin.approveKeyRequest("W", "R", 7, "ok", RequestOptions.withToken("reviewer"));
        admin.rejectKeyRequest("W", "S", 7, "denied");
        var issued = admin.issueKeyRequest("W", approval.id(), approval.revision());
        assertEquals("once", issued.getToken());
        assertEquals("***", issued.getKey().maskedKey());
        assertEquals("ac_notes", issued.getKey().accessClient());
        assertEquals("next", admin.claimKey("W", issued.getKey().lineageId(), 7, "ops").owner());
        assertEquals("none", admin.claimKey("W", "L", 7, null).handoverState());
        assertEquals(List.of("GET /api-keys", "POST /api-keys", "GET /api-keys/L", "PATCH /api-keys/L",
                "PATCH /api-keys/L", "POST /api-keys/L/rotate", "POST /api-keys/L/suspend", "POST /api-keys/L/resume",
                "POST /api-keys/L/revoke", "GET /key-requests", "POST /key-requests", "POST /key-requests/R/approve",
                "POST /key-requests/S/reject", "POST /key-requests/R/issue", "POST /api-keys/L/claim",
                "POST /api-keys/L/claim"), calls);
        assertEquals(1, bodies.get(13).size());
        assertEquals("ops", bodies.get(14).path("owningTeam").asText());
        assertEquals(1, bodies.get(15).size());
        assertEquals("actor", bodies.get(1).get("owner").asText());
        assertEquals("team", bodies.get(1).get("owningTeam").asText());
        assertFalse(bodies.get(3).has("grants"));
        assertEquals(2, bodies.get(4).get("grants").size());
        assertEquals("false", bodies.get(4).at("/grants/0/createSubproject").asText());
        for (int i = 0; i < calls.size(); i++)
            if (!calls.get(i).startsWith("GET")) assertEquals(i == 13 ? 8 : 7, bodies.get(i).path("revision").asInt());
        assertThrows(IllegalArgumentException.class, () -> new UpdateKeyRequest(7, null, null, null, null, null,
                List.of(grant, grant), null, null));
    }

    @Test void switchesUseRevisionAndNeverReplayConflict() {
        var calls = new java.util.concurrent.CopyOnWriteArrayList<String>();
        server.createContext("/v1/admin/workspaces/W/projects/A/", ex -> {
            calls.add(ex.getRequestMethod() + " " + ex.getRequestURI());
            JsonNode body = MAPPER.readTree(ex.getRequestBody());
            if (body.path("revision").asInt() == 9) sendJson(ex, 409, "{}");
            else sendJson(ex, 200, "{\"revision\":8,\"enabled\":false}");
        });
        var admin = CorgiAdminClient.builder().baseUrl(baseUrl).allowInsecureHttp(true).token("fixture").build();
        assertEquals(8, admin.projectAvailability("W", "A").revision());
        admin.setProjectAvailability("W", "A", false, 7);
        admin.publicationAvailability("W", "A", "g");
        admin.setPublicationAvailability("W", "A", "g", false, 7);
        assertEquals(409, assertThrows(com.whippet.corgi.sdk.CorgiApiException.class,
                () -> admin.setProjectAvailability("W", "A", true, 9)).getStatusCode());
        String root = "/v1/admin/workspaces/W/projects/A/";
        assertEquals(List.of("GET " + root + "availability", "PUT " + root + "availability",
                "GET " + root + "publications/g/availability", "PUT " + root + "publications/g/availability",
                "PUT " + root + "availability"), calls);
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
