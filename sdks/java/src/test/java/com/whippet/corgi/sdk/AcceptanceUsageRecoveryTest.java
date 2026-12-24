package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import static java.nio.charset.StandardCharsets.UTF_8;
import static org.junit.jupiter.api.Assertions.*;

class AcceptanceUsageRecoveryTest {
    private static final String USAGE = "https://corgi.internal/ext/usage/v1";
    private static final String RECOVERY = "https://corgi.internal/ext/recovery/v1";
    private static final String PATH = "/v1/projects/p/agents/a/";
    private static final ObjectMapper JSON = new ObjectMapper();

    private record Answer(int status, List<String> echo, String lookup, String body) {}

    private final List<String> seen = new ArrayList<>();
    private final List<List<String>> extensions = new ArrayList<>();
    private HttpServer server;
    private volatile Answer answer;
    private String base;

    @BeforeEach void start() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", this::serve);
        server.start();
        base = "http://127.0.0.1:" + server.getAddress().getPort();
    }

    @AfterEach void stop() { server.stop(0); }

    /** Without an answer every A2A call succeeds. The card is always refused. */
    private void serve(HttpExchange exchange) throws IOException {
        try (exchange) {
            var headers = exchange.getRequestHeaders();
            String line = exchange.getRequestMethod() + " " + exchange.getRequestURI();
            seen.add(line);
            extensions.add(headers.getOrDefault("A2A-Extensions", List.of()).stream()
                    .flatMap(value -> Arrays.stream(value.split(","))).map(String::trim).toList());
            var current = answer;
            int status = 200;
            String body = "{}";
            if (line.endsWith("agent-card.json")) {
                status = 404;
            } else if (current != null) {
                assertEquals("GET " + PATH + "http/v1/tasks?pageSize=1", line);
                assertEquals("5risP3g", headers.getFirst("Corgi-Message-Id"));
                for (String value : current.echo()) exchange.getResponseHeaders().add("A2A-Extensions", value);
                if (current.lookup() != null) exchange.getResponseHeaders().set("Corgi-Lookup", current.lookup());
                status = current.status();
                body = current.body();
            } else if ("text/event-stream".equals(headers.getFirst("Accept"))) {
                body = "data: {}\n\n";
            }
            exchange.sendResponseHeaders(status, 0);
            exchange.getResponseBody().write(body.getBytes(UTF_8));
        }
    }

    private JsonNode agent() {
        return JSON.createObjectNode().put("alias", "a").put("cardUrl", base + PATH + ".well-known/agent-card.json");
    }

    @Test void defaultHeaders() throws Exception {
        assertEquals(USAGE, Usage.URI);
        var client = new Client(base, "token");
        var body = Map.of();
        client.sendMessage(agent(), body);
        client.getTask(agent(), "t");
        client.cancelTask(agent(), "t");
        client.sendMessageRaw(agent(), body);
        client.getTaskRaw(agent(), "t");
        client.cancelTaskRaw(agent(), "t");
        client.streamMessage(agent(), body).close();
        client.subscribeToTask(agent(), "t").close();
        assertEquals(8, extensions.size());
        for (int i = 0; i < seen.size(); i++)
            assertTrue(extensions.get(i).containsAll(List.of(Receipt.URI, Resources.URI, USAGE)), seen.get(i) + " " + extensions.get(i));
    }

    private static Usage read(String usage) throws IOException {
        return Usage.reported(JSON.readTree("{\"id\":\"t\",\"metadata\":{\"" + USAGE + "\":" + usage + "}}"));
    }

    @Test void reportedUsage() throws Exception {
        assertEquals(new Usage("x", "m", 5_000_000_000L, 0L, "0.0125", "USD"), read("""
                {"attemptId":"x","modelProfile":"m","inputTokens":5000000000,"outputTokens":0,"estimatedCost":"0.0125","currency":"USD"}"""));
        var bare = read("{\"attemptId\":\"x\",\"estimatedCost\":\"0\",\"currency\":\"USD\"}");
        assertNull(bare.modelProfile());
        assertNull(bare.inputTokens());
        assertNull(bare.outputTokens());
        assertEquals("0", bare.estimatedCost());
        assertEquals(new Usage("x", null, null, 3L, "1", "USD"), read(
                "{\"attemptId\":\"x\",\"estimatedCost\":\"1\",\"currency\":\"USD\",\"inputTokens\":null,\"outputTokens\":3}"));
        for (String usage : new String[] {"null", "\"x\"", "[]", "{}",
                "{\"currency\":\"USD\"}", "{\"estimatedCost\":\"1\"}",
                "{\"estimatedCost\":1,\"currency\":\"USD\"}", "{\"estimatedCost\":\"1\",\"currency\":2}",
                "{\"estimatedCost\":null,\"currency\":\"USD\"}",
                "{\"estimatedCost\":\"1\",\"currency\":\"USD\",\"inputTokens\":-1}",
                "{\"estimatedCost\":\"1\",\"currency\":\"USD\",\"outputTokens\":-1}",
                "{\"estimatedCost\":\"1\",\"currency\":\"USD\",\"inputTokens\":1.5}",
                "{\"estimatedCost\":\"1\",\"currency\":\"USD\",\"outputTokens\":\"5\"}",
                "{\"estimatedCost\":\"1\",\"currency\":\"USD\",\"inputTokens\":true}"})
            assertNull(read(usage), usage);
        assertNull(Usage.reported(JSON.readTree("{}")));
        assertNull(Usage.reported(null));
    }

    private static Answer ok(String lookup, String body, String... echo) {
        return new Answer(200, List.of(echo), lookup, body);
    }

    @Test void recoverTask() throws Exception {
        String one = "{\"tasks\":[{\"id\":\"t\"}]}", none = "{\"tasks\":[]}";
        var rejected = Map.ofEntries(
                Map.entry("no echo", ok("found", one)),
                Map.entry("other echo", ok("unknown", none, "x")),
                Map.entry("old gateway", ok(null, "{\"tasks\":[{\"id\":\"newest\"}]}")),
                Map.entry("no lookup", ok(null, one, RECOVERY)),
                Map.entry("odd lookup", ok("maybe", none, RECOVERY)),
                Map.entry("found nothing", ok("found", none, RECOVERY)),
                Map.entry("found two", ok("found", "{\"tasks\":[{\"id\":\"t\"},{\"id\":\"u\"}]}", RECOVERY)),
                Map.entry("unknown a task", ok("unknown", one, RECOVERY)),
                Map.entry("no tasks", ok("unknown", "{}", RECOVERY)),
                Map.entry("null tasks", ok("unknown", "{\"tasks\":null}", RECOVERY)),
                Map.entry("task without id", ok("found", "{\"tasks\":[{}]}", RECOVERY)),
                Map.entry("number id", ok("found", "{\"tasks\":[{\"id\":1}]}", RECOVERY)),
                Map.entry("not JSON", ok("unknown", "{", RECOVERY)));
        var plain = new Client(base, "token");
        for (var client : List.of(plain, plain.withCardKeys(JSON.readTree("{\"keys\":[]}")))) {
            for (var found : List.of(ok("found", one, RECOVERY), ok("found", one, "x, " + RECOVERY), ok("found", one, "x", RECOVERY))) {
                answer = found;
                seen.clear();
                assertEquals("t", client.recoverTask(agent(), "測?x").path("id").asText());
                assertEquals(1, seen.size());
                assertTrue(extensions.get(extensions.size() - 1).contains(RECOVERY));
            }
            answer = ok("unknown", none, RECOVERY);
            assertNull(client.recoverTask(agent(), "測?x"));
            for (var entry : rejected.entrySet()) {
                answer = entry.getValue();
                seen.clear();
                assertThrows(IOException.class, () -> client.recoverTask(agent(), "測?x"), entry.getKey());
                assertEquals(1, seen.size(), entry.getKey());
            }
            answer = ok("found", "{\"tasks\":[{\"id\":\"..\"}]}", RECOVERY);
            assertThrows(Exception.class, () -> client.recoverTask(agent(), "測?x"));
            for (int status : new int[] {403, 404}) {
                answer = new Answer(status, List.of(), null, "{}");
                assertThrows(Client.ProblemDetail.class, () -> client.recoverTask(agent(), "測?x"));
            }
            seen.clear();
            for (String id : new String[] {null, "", "\ud800"})
                assertThrows(IllegalArgumentException.class, () -> client.recoverTask(agent(), id));
            var foreign = JSON.createObjectNode().put("alias", "a")
                    .put("cardUrl", "http://other.invalid" + PATH + ".well-known/agent-card.json");
            assertThrows(IllegalArgumentException.class, () -> client.recoverTask(foreign, "m"));
            assertEquals(0, seen.size());
        }
    }

    @Test void existingLookupStillReadsTheCard() {
        var client = new Client(base, "token");
        assertThrows(Client.ProblemDetail.class, () -> client.getTaskByMessageId(agent(), "m"));
        assertEquals(List.of("GET " + PATH + ".well-known/agent-card.json"), seen);
    }
}
