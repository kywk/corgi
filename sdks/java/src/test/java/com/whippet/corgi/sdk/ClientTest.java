package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.Test;
import java.net.InetSocketAddress;
import java.util.Map;
import static java.nio.charset.StandardCharsets.UTF_8;
import static org.junit.jupiter.api.Assertions.*;

class ClientTest {
    private static final ObjectMapper JSON = new ObjectMapper();

    @Test void streamMessage() throws Exception {
        var server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        String base = "http://127.0.0.1:" + server.getAddress().getPort() + "/gw";
        server.createContext("/gw/v1/projects/id/agents/bot/http/v1/message:stream", exchange -> {
            try (exchange) {
                var headers = exchange.getRequestHeaders();
                boolean ok = "POST".equals(exchange.getRequestMethod())
                        && "Bearer token".equals(headers.getFirst("Authorization"))
                        && "application/a2a+json".equals(headers.getFirst("Content-Type"))
                        && "text/event-stream".equals(headers.getFirst("Accept"))
                        && "1.0".equals(headers.getFirst("A2A-Version"))
                        && (Receipt.URI + ", " + Resources.URI + ", " + Usage.URI).equals(headers.getFirst("A2A-Extensions"))
                        && JSON.readTree(exchange.getRequestBody()).has("message");
                String body = ok ? ": ping\r\n\r\nevent: task\r\ndata: {\r\ndata:\"task\":{\"id\":\"a\"}}\r\n\r\n"
                        + "data: {\"task\":{\"id\":\"b\"}}\n\n" : "{\"title\":\"Denied\"}";
                exchange.getResponseHeaders().set("Content-Type", ok ? "text/event-stream" : "application/problem+json");
                exchange.sendResponseHeaders(ok ? 200 : 403, 0);
                exchange.getResponseBody().write(body.getBytes(UTF_8));
            }
        });
        server.start();
        try {
            var client = new Client(base, "token", java.net.http.HttpClient.newHttpClient(), java.time.Duration.ofSeconds(5));
            var agent = JSON.createObjectNode().put("alias", "bot")
                    .put("cardUrl", base + "/v1/projects/id/agents/bot/.well-known/agent-card.json");
            try (var stream = client.streamMessage(agent, Map.of("message", Map.of()))) {
                var ids = new java.util.ArrayList<String>();
                for (var event : stream) ids.add(event.at("/task/id").asText());
                assertEquals(java.util.List.of("a", "b"), ids);
            }
            var error = assertThrows(Client.ProblemDetail.class, () -> client.streamMessage(agent, Map.of()));
            assertEquals(403, error.status);
            assertEquals("Denied", error.title);
        } finally {
            server.stop(0);
        }
    }

    @Test void discoveryAndSend() throws Exception {
        var server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        String base = "http://127.0.0.1:" + server.getAddress().getPort() + "/gw";
        server.createContext("/", exchange -> {
            try (exchange) {
                var headers = exchange.getRequestHeaders();
                var path = exchange.getRequestURI().getPath();
                int status = 200;
                String body;
                if (!"Bearer token".equals(headers.getFirst("Authorization"))) {
                    exchange.sendResponseHeaders(401, -1);
                    return;
                }
                if (path.equals("/gw/v1/projects/slug/agents")) {
                    exchange.getResponseHeaders().set("ETag", "\"v1\"");
                    if ("\"v1\"".equals(headers.getFirst("If-None-Match"))) {
                        exchange.sendResponseHeaders(304, -1);
                        return;
                    }
                    body = """
                            {"items":[{"alias":"bot","cardUrl":"%s/v1/projects/id/agents/bot/.well-known/agent-card.json"}]}
                            """.formatted(base);
                } else if (path.equals("/gw/v1/projects/id/agents/bot/http/v1/message:send")
                        && "POST".equals(exchange.getRequestMethod())
                        && "application/a2a+json".equals(headers.getFirst("Content-Type"))
                        && "1.0".equals(headers.getFirst("A2A-Version"))
                        && (Receipt.URI + ", " + Resources.URI + ", " + Usage.URI).equals(headers.getFirst("A2A-Extensions"))
                        && JSON.readTree(exchange.getRequestBody()).at("/message/messageId").asText().equals("m")) {
                    body = "{\"task\":{\"id\":\"t\"}}";
                } else {
                    status = 403;
                    exchange.getResponseHeaders().set("Retry-After", "7");
                    body = "{\"title\":\"Denied\",\"status\":403,\"detail\":\"scope\",\"code\":\"fields_missing\",\"params\":{\"fields\":[\"id\"]}}";
                }
                exchange.sendResponseHeaders(status, body.getBytes(UTF_8).length);
                exchange.getResponseBody().write(body.getBytes(UTF_8));
            }
        });
        server.start();
        try {
            var client = new Client(base, "token");
            var page = client.listAgents("slug", null);
            assertEquals("\"v1\"", page.etag());
            var cached = client.listAgents("slug", page.etag());
            assertTrue(cached.notModified());
            assertEquals(page.etag(), cached.etag());
            assertNull(cached.data());
            var result = client.sendMessage(page.data().at("/items/0"), Map.of("message", Map.of("messageId", "m")));
            assertEquals("t", result.at("/task/id").asText());
            var error = assertThrows(Client.ProblemDetail.class, () -> client.getAgent("slug", "other"));
            assertEquals(403, error.status);
            assertEquals("Denied", error.title);
            assertEquals("scope", error.detail);
            assertEquals("fields_missing", error.code);
            assertEquals("id", error.params.at("/fields/0").asText());
            assertEquals("about:blank", error.type);
            assertEquals(java.time.Duration.ofSeconds(7), error.retryAfter);
        } finally {
            server.stop(0);
        }
    }

    @Test void receipt() throws Exception {
        var data = JSON.readTree(getClass().getResourceAsStream("/receipt.json"));
        var receipt = (ObjectNode) data.get("receipt");
        var parts = data.get("jwsParts");
        receipt.put("jws", parts.get(0).asText() + "." + parts.get(1).asText() + "." + parts.get(2).asText());
        var keys = data.get("jwks");
        var output = "[]".getBytes(UTF_8);
        assertTrue(Receipt.verifyReceipt(receipt, keys, "t", output));
        assertFalse(Receipt.verifyReceipt(receipt, keys, "other", output));
        assertFalse(Receipt.verifyReceipt(receipt, keys, "t", "[ ]".getBytes(UTF_8)));
        assertFalse(Receipt.verifyReceipt(receipt.deepCopy().put("agentId", "other"), keys, "t", output));
        String token = receipt.get("jws").asText();
        receipt.put("jws", token.substring(0, token.length() - 8) + "AAAAAAAA");
        assertFalse(Receipt.verifyReceipt(receipt, keys, "t", output));
    }
}
