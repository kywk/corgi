package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.util.concurrent.atomic.AtomicInteger;
import org.junit.jupiter.api.Test;
import static java.nio.charset.StandardCharsets.UTF_8;
import static org.junit.jupiter.api.Assertions.*;

class RecoveryTest {
    private static final String URI = "https://corgi.internal/ext/recovery/v1";
    private static final String PATH = "/v1/projects/p/agents/a/";

    @Test void recovery() throws Exception {
        var server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        var cards = new AtomicInteger();
        server.createContext(PATH, exchange -> {
            try (exchange) {
                var headers = exchange.getRequestHeaders();
                String body = switch (exchange.getRequestMethod() + " " + exchange.getRequestURI()) {
                    case "GET " + PATH + ".well-known/agent-card.json" -> cards.incrementAndGet() > 3 ? "{}" :
                            """
                            {"capabilities":{"extensions":[{"uri":"%s","params":{"lookupByMessageId":true,"retention":"taskLifetime"}}]}}
                            """.formatted(URI);
                    case "GET " + PATH + "http/v1/tasks?pageSize=1" -> {
                        var response = exchange.getResponseHeaders();
                        if (URI.equals(headers.getFirst("A2A-Extensions"))) response.set("A2A-Extensions", URI);
                        String id = headers.getFirst("Corgi-Message-Id");
                        response.set("Corgi-Lookup", "5risP3g".equals(id) ? "found" : "unknown");
                        yield "eA".equals(id) ? "{\"tasks\":[]}" : "{\"tasks\":[{\"id\":\"t\"}]}";
                    }
                    case "POST " + PATH + "http/v1/tasks/t:subscribe" ->
                            cards.get() == 0 && "text/event-stream".equals(headers.getFirst("Accept"))
                            && "{}".equals(new String(exchange.getRequestBody().readAllBytes(), UTF_8))
                            ? "data: {\"id\":\"t\"}\n\n" : "";
                    default -> "";
                };
                exchange.sendResponseHeaders(body.isEmpty() ? 400 : 200, 0);
                exchange.getResponseBody().write(body.getBytes(UTF_8));
            }
        });
        server.start();
        try {
            String base = "http://127.0.0.1:" + server.getAddress().getPort();
            var client = new Client(base, "token");
            var agent = new ObjectMapper().createObjectNode().put("alias", "a")
                    .put("cardUrl", base + PATH + ".well-known/agent-card.json");
            try (var events = client.subscribeToTask(agent, "t")) {
                assertEquals("t", events.iterator().next().path("id").asText());
            }
            assertEquals("t", client.getTaskByMessageId(agent, "測?x").path("id").asText());
            assertNull(client.getTaskByMessageId(agent, "x"));
            assertThrows(IOException.class, () -> client.getTaskByMessageId(agent, "mismatch"));
            assertThrows(IOException.class, () -> client.getTaskByMessageId(agent, "測?x"));
        } finally {
            server.stop(0);
        }
    }

    @Test void recoverTaskWithoutCard() throws Exception {
        var server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        var reply = new java.util.concurrent.atomic.AtomicReference<String[]>();
        server.createContext("/", exchange -> {
            try (exchange) {
                boolean expected = exchange.getRequestURI().toString().equals(PATH + "http/v1/tasks?pageSize=1")
                        && URI.equals(exchange.getRequestHeaders().getFirst("A2A-Extensions"))
                        && "5risP3g".equals(exchange.getRequestHeaders().getFirst("Corgi-Message-Id"));
                exchange.getResponseHeaders().set("A2A-Extensions", reply.get()[0]);
                exchange.getResponseHeaders().set("Corgi-Lookup", reply.get()[1]);
                exchange.sendResponseHeaders(expected ? 200 : 400, 0);
                exchange.getResponseBody().write(reply.get()[2].getBytes(UTF_8));
            }
        });
        server.start();
        try {
            String base = "http://127.0.0.1:" + server.getAddress().getPort();
            var json = new ObjectMapper();
            var client = new Client(base, "token").withCardKeys(json.readTree("{\"keys\":[]}"));
            var agent = json.createObjectNode().put("alias", "a").put("cardUrl", base + PATH + ".well-known/agent-card.json");
            String one = "{\"tasks\":[{\"id\":\"t\"}]}", none = "{\"tasks\":[]}";
            reply.set(new String[] {URI, "found", one});
            assertEquals("t", client.recoverTask(agent, "測?x").path("id").asText());
            reply.set(new String[] {URI, "unknown", none});
            assertNull(client.recoverTask(agent, "測?x"));
            for (var bad : new String[][] {{"", "", one}, {"", "unknown", none}, {URI, "unknown", one},
                    {URI, "found", none}, {URI, "", none}, {URI, "unknown", "{}"}}) {
                reply.set(bad);
                assertThrows(IOException.class, () -> client.recoverTask(agent, "測?x"), String.join(" ", bad));
            }
            assertThrows(IllegalArgumentException.class, () -> client.recoverTask(agent, ""));
        } finally {
            server.stop(0);
        }
    }
}
