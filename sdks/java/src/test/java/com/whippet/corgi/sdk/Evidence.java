package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.file.Files;
import java.nio.file.Path;
import static java.nio.charset.StandardCharsets.UTF_8;

/** Signed test data shared by the three SDKs. See sdks/testdata/generate.go. */
final class Evidence {
    static final ObjectMapper JSON = new ObjectMapper();
    static final String AGENT = "/v1/projects/p/agents/a/";
    final JsonNode data = JSON.readTree(Files.readAllBytes(Path.of("../testdata/evidence.json")));
    final JsonNode jwks = data.get("jwks");

    Evidence() throws IOException {}

    /** The fixture stores the receipt JWS in parts. */
    String task() {
        var parts = data.get("jwsParts");
        return data.get("task").asText().replace("JWS_PARTS",
                parts.get(0).asText() + "." + parts.get(1).asText() + "." + parts.get(2).asText());
    }

    byte[] card(String name) {
        for (var item : data.get("cards"))
            if (item.get("name").asText().equals(name)) return item.get("card").asText().getBytes(UTF_8);
        throw new AssertionError(name);
    }

    interface Reply { byte[] to(com.sun.net.httpserver.HttpExchange exchange) throws IOException; }

    /** Replies 200, or 403 when the reply starts with "denied". */
    static HttpServer serve(Reply reply) throws IOException {
        var server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(AGENT, exchange -> {
            try (exchange) {
                byte[] body = reply.to(exchange);
                exchange.sendResponseHeaders(new String(body, UTF_8).startsWith("denied") ? 403 : 200, body.length == 0 ? -1 : body.length);
                if (body.length > 0) exchange.getResponseBody().write(body);
            }
        });
        server.start();
        return server;
    }

    static String base(HttpServer server) { return "http://127.0.0.1:" + server.getAddress().getPort(); }

    static JsonNode agent(HttpServer server) {
        return JSON.createObjectNode().put("alias", "a").put("cardUrl", base(server) + AGENT + ".well-known/agent-card.json");
    }
}
