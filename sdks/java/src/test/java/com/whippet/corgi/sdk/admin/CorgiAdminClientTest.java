package com.whippet.corgi.sdk.admin;

import com.fasterxml.jackson.databind.JsonNode;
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
                        {"consumer_id":"notes-web","enabled":true,"actions":["discover","invoke","read"],"targets":["notes-summary"],"issuer":"https://idp.example","client_id":"notes-web"}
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
                        .build());
        assertEquals(3, updated.getActions().size());
        assertTrue(seenPutBody.get().contains("\"client_id\":\"notes-web\""));
    }

    @Test
    void keysLifecycleRoutes() throws Exception {
        AtomicReference<String> lastMethod = new AtomicReference<>();
        AtomicReference<String> lastPath = new AtomicReference<>();
        AtomicReference<String> lastBody = new AtomicReference<>();

        server.createContext("/v1/admin/workspaces/ws-1/projects/pr-1/keys", exchange -> {
            String method = exchange.getRequestMethod();
            String path = exchange.getRequestURI().getPath();
            String body = new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8);
            lastMethod.set(method);
            lastPath.set(path);
            lastBody.set(body);

            if ("GET".equals(method) && path.endsWith("/keys")) {
                sendJson(exchange, 200, "{\"keys\":[{\"id\":\"key-1\",\"name\":\"dev-key\",\"status\":\"active\",\"lineage_id\":\"key-1\"}]}");
            } else if ("POST".equals(method) && path.endsWith("/keys")) {
                sendJson(exchange, 201, "{\"key\":{\"id\":\"key-1\",\"name\":\"dev-key\",\"environment\":\"non_prod\",\"status\":\"active\"},\"token\":\"cgk_secret_1\"}");
            } else if ("PATCH".equals(method) && path.endsWith("/keys/key-1")) {
                sendJson(exchange, 200, "{\"id\":\"key-1\",\"owning_team\":\"platform\",\"rate_limit_rps\":20,\"status\":\"active\"}");
            } else if ("POST".equals(method) && path.endsWith("/keys/key-1/rotate")) {
                sendJson(exchange, 201, "{\"key\":{\"id\":\"key-2\",\"lineage_id\":\"key-1\",\"supersedes_key_id\":\"key-1\",\"status\":\"active\"},\"token\":\"cgk_secret_2\"}");
            } else if ("POST".equals(method) && path.endsWith("/keys/key-1/suspend")) {
                sendJson(exchange, 200, "{\"id\":\"key-1\",\"status\":\"suspended\",\"suspended_reason\":\"incident\"}");
            } else if ("POST".equals(method) && path.endsWith("/keys/key-1/resume")) {
                sendJson(exchange, 200, "{\"id\":\"key-1\",\"status\":\"active\"}");
            } else if ("POST".equals(method) && path.endsWith("/keys/key-1/claim")) {
                sendJson(exchange, 200, "{\"id\":\"key-1\",\"owning_team\":\"sre\",\"handover_state\":\"none\"}");
            } else if ("DELETE".equals(method) && path.endsWith("/keys/key-1")) {
                exchange.sendResponseHeaders(204, -1);
                exchange.close();
            }
        });

        CorgiAdminClient admin = CorgiAdminClient.builder()
                .baseUrl(baseUrl)
                .token("admin-tok")
                .allowInsecureHttp(true)
                .build();

        IssuedKey created = admin.createKey("ws-1", "pr-1", CreateKeyRequest.builder()
                .name("dev-key")
                .environment("non_prod")
                .ownerActorId("actor-1")
                .owningTeam("notes")
                .description("dev backend")
                .rateLimitRps(10)
                .maxConcurrency(2)
                .build());
        assertEquals("cgk_secret_1", created.getToken());
        assertEquals("key-1", created.getKey().getId());

        List<ProjectKey> keys = admin.listKeys("ws-1", "pr-1");
        assertEquals(1, keys.size());

        ProjectKey updated = admin.updateKey("ws-1", "pr-1", "key-1", UpdateKeyRequest.builder()
                .owningTeam("platform")
                .rateLimitRps(20)
                .build());
        assertEquals("PATCH", lastMethod.get());
        assertEquals(20, updated.getRateLimitRps());

        IssuedKey rotated = admin.rotateKey("ws-1", "pr-1", "key-1", RotateKeyRequest.builder()
                .overlapDays(7)
                .expiresAt(Instant.parse("2027-01-01T00:00:00Z"))
                .build());
        assertEquals("key-2", rotated.getKey().getId());
        assertEquals("key-1", rotated.getKey().getSupersedesKeyId());
        assertEquals("cgk_secret_2", rotated.getToken());
        JsonNode rotateJson = MAPPER.readTree(lastBody.get());
        assertEquals(7, rotateJson.get("overlap_days").asInt());

        ProjectKey suspended = admin.suspendKey("ws-1", "pr-1", "key-1", "incident");
        assertEquals("suspended", suspended.getStatus());
        assertEquals("incident", suspended.getSuspendedReason());

        ProjectKey resumed = admin.resumeKey("ws-1", "pr-1", "key-1", "resolved");
        assertEquals("active", resumed.getStatus());

        ProjectKey claimed = admin.claimKey("ws-1", "pr-1", "key-1", "sre");
        assertEquals("sre", claimed.getOwningTeam());
        assertEquals("none", claimed.getHandoverState());

        admin.deleteKey("ws-1", "pr-1", "key-1");
        assertEquals("DELETE", lastMethod.get());
        assertTrue(lastPath.get().endsWith("/keys/key-1"));
    }

    @Test
    void keyRequestsApprovalWorkflow() {
        AtomicReference<String> seenListQuery = new AtomicReference<>();
        AtomicReference<String> seenIssueAuth = new AtomicReference<>();

        server.createContext("/v1/admin/key-requests", exchange -> {
            seenListQuery.set(exchange.getRequestURI().getRawQuery());
            sendJson(exchange, 200, """
                    {"requests":[{"id":"req-1","workspace_id":"ws-1","project_id":"pr-1","name":"prod-key","environment":"prod","status":"pending"}]}
                    """);
        });
        server.createContext("/v1/admin/workspaces/ws-1/projects/pr-1/key-requests", exchange -> {
            String path = exchange.getRequestURI().getPath();
            if (path.endsWith("/key-requests")) {
                sendJson(exchange, 201, """
                        {"id":"req-1","workspace_id":"ws-1","project_id":"pr-1","name":"prod-key","environment":"prod","status":"pending"}
                        """);
            } else if (path.endsWith("/req-1/approve")) {
                sendJson(exchange, 200, """
                        {"id":"req-1","status":"approved","decided_by":"approver-1"}
                        """);
            } else if (path.endsWith("/req-2/reject")) {
                sendJson(exchange, 200, """
                        {"id":"req-2","status":"rejected","reason":"missing justification"}
                        """);
            } else if (path.endsWith("/req-1/issue")) {
                seenIssueAuth.set(exchange.getRequestHeaders().getFirst("Authorization"));
                sendJson(exchange, 201, """
                        {"key":{"id":"key-prod-1","environment":"prod","status":"active"},"token":"cgk_prod_once"}
                        """);
            }
        });

        CorgiAdminClient admin = CorgiAdminClient.builder()
                .baseUrl(baseUrl)
                .token("requester-token")
                .allowInsecureHttp(true)
                .build();

        KeyRequest created = admin.createKeyRequest("ws-1", "pr-1", CreateKeyRequestInput.builder()
                .name("prod-key")
                .environment("prod")
                .ownerActorId("actor-1")
                .owningTeam("notes")
                .description("prod backend")
                .build());
        assertEquals("req-1", created.getId());
        assertEquals("pending", created.getStatus());

        List<KeyRequest> pending = admin.listKeyRequests(ListKeyRequestsQuery.builder()
                .workspaceId("ws-1")
                .projectId("pr-1")
                .status("pending")
                .build());
        assertEquals(1, pending.size());
        assertTrue(seenListQuery.get().contains("workspace_id=ws-1"));
        assertTrue(seenListQuery.get().contains("project_id=pr-1"));
        assertTrue(seenListQuery.get().contains("status=pending"));

        KeyRequest approved = admin.approveKeyRequest(
                "ws-1", "pr-1", "req-1", "looks good", RequestOptions.withToken("approver-token"));
        assertEquals("approved", approved.getStatus());

        KeyRequest rejected = admin.rejectKeyRequest(
                "ws-1", "pr-1", "req-2", "missing justification", RequestOptions.withToken("approver-token"));
        assertEquals("rejected", rejected.getStatus());

        IssuedKey issued = admin.issueKeyRequest("ws-1", "pr-1", "req-1");
        assertEquals("cgk_prod_once", issued.getToken());
        assertEquals("key-prod-1", issued.getKey().getId());
        assertEquals("Bearer requester-token", seenIssueAuth.get());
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
