package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.*;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.file.Path;
import java.time.*;
import java.util.*;
import java.util.concurrent.*;
import java.util.concurrent.atomic.*;
import java.util.function.BooleanSupplier;

import static org.junit.jupiter.api.Assertions.*;

@Timeout(12)
class AvailabilityTest {
    private final JsonNode wire = HttpTransport.createObjectMapper().readTree(
            Path.of(System.getProperty("availability.fixture", "../../integration/testdata/availability/cases.json")).toFile()).get("wire");
    private final String a = response("A1").get("projectId").asText();
    private final String c = wire.at("/helloC/body/projects/0/ref").asText();
    private final String b = response("B1").get("projectId").asText();
    private final HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
    private final ExecutorService pool = Executors.newCachedThreadPool();
    private final CountDownLatch release = new CountDownLatch(1);
    private final List<String> requests = new CopyOnWriteArrayList<>();
    private final AtomicLong nanos = new AtomicLong();
    private volatile int failure;
    private CorgiClient client;

    AvailabilityTest() throws IOException {
        server.setExecutor(pool);
        server.createContext("/", this::serve);
        server.start();
    }

    private JsonNode response(String name) { return wire.get(name).get("response"); }

    private void serve(HttpExchange exchange) throws IOException {
        try (exchange) {
            String path = exchange.getRequestURI().toString();
            requests.add(path);
            if (!path.equals("/v1/handshake")) {
                exchange.sendResponseHeaders(404, -1);
                return;
            }
            var mapper = HttpTransport.createObjectMapper();
            JsonNode body = mapper.readTree(exchange.getRequestBody());
            String name = body.at("/projects/0/ref").asText().equals(a) ? "helloA"
                    : List.of("helloA", "helloB", "helloC", "helloD").stream()
                    .filter(k -> wire.path(k).get("body").equals(body)).findFirst().orElseThrow();
            if (name.equals("helloB")) {
                try { release.await(); } catch (InterruptedException e) { return; }
            }
            byte[] bytes = mapper.writeValueAsBytes(response(name));
            exchange.sendResponseHeaders(failure == 0 ? 200 : failure, bytes.length);
            exchange.getResponseBody().write(bytes);
        }
    }

    private Corgi.Options options(String... refs) {
        return new Corgi.Options("http://127.0.0.1:" + server.getAddress().getPort(), "fixture", List.of(refs))
                .allowInsecureHttp(true).ticker(nanos::get)
                .clock(Clock.fixed(Instant.parse("2026-12-15T00:00:00Z"), ZoneOffset.UTC));
    }

    @AfterEach void stop() {
        if (client != null) client.close();
        release.countDown();
        server.stop(0);
        pool.shutdownNow();
    }

    private static void eventually(BooleanSupplier condition) throws InterruptedException {
        long start = System.nanoTime();
        while (!condition.getAsBoolean()) {
            assertTrue(System.nanoTime() - start < TimeUnit.SECONDS.toNanos(3));
            Thread.sleep(5);
        }
    }

    @Test void parallelHandshakeAndIsolation() throws Exception {
        var d = wire.at("/helloD/body/projects/0/ref").asText();
        client = Corgi.connect(options(b, "demo-a", c, d));
        var slow = client.project(b);
        assertTrue(client.project("demo-a").waitUntilReady(Duration.ofSeconds(3)));
        assertFalse(slow.waitUntilReady(Duration.ofMillis(10)));
        assertThrows(IllegalStateException.class, client::project);
        eventually(() -> client.project(c).status().state() == Availability.State.UNAUTHORIZED);
        assertEquals("trace-demo", client.project(c).lastError().orElseThrow().getTraceId());
        assertThrows(ProjectUnavailableException.class, () -> client.project(c).agent("hidden").send("denied"));
        assertThrows(AgentUnavailableException.class, () -> client.project(a).agent("x").send("unassigned"));
        release.countDown();
        assertTrue(slow.waitUntilReady(Duration.ofSeconds(3)));
        eventually(() -> client.project(d).status().state() == Availability.State.UNAUTHORIZED);
        assertEquals(Collections.nCopies(4, "/v1/handshake"), requests);
    }

    @Test void identityAndNullableSlug() throws Exception {
        ((ObjectNode) response("helloA").at("/projects/0")).putNull("slug");
        var plan = Corgi.plan(options(a)).projects().get(0);
        assertNull(plan.project().slug());
        assertEquals("A", plan.project().name());
        assertEquals("Demo", plan.workspace().name());
        assertEquals("K", plan.apiKey().name());
        assertEquals("ac_demo", plan.project().accessClient());
        assertEquals(List.of("discover", "invoke"), plan.project().permissions().actions());
        assertEquals("project_inaccessible", assertThrows(CorgiApiException.class,
                () -> Corgi.plan(options("demo-a"))).getCode());
    }

    @Test void noDiscoveryWithoutActionOrNegotiation() {
        var hello = (ObjectNode) response("helloA");
        ((ObjectNode) hello.at("/projects/0/permissions")).putArray("actions").add("invoke");
        assertEquals("permission_denied", assertThrows(CorgiApiException.class,
                () -> Corgi.plan(options("demo-a"))).getCode());
        hello.remove("protocolVersion");
        assertEquals("unsupported_version", assertThrows(CorgiApiException.class,
                () -> Corgi.plan(options("demo-a"))).getCode());
    }

    @Test void closeCancelsChecksAndWaiters() throws Exception {
        client = Corgi.connect(options(b));
        var project = client.project();
        eventually(() -> !requests.isEmpty());
        var waiter = pool.submit(() -> project.waitUntilReady(Duration.ofMinutes(1)));
        client.close();
        client.close();
        assertFalse(waiter.get(1, TimeUnit.SECONDS));
        assertTrue(client.scheduler.awaitTermination(1, TimeUnit.SECONDS));
        assertEquals(Availability.State.CLOSED, project.status().state());
        assertThrows(ProjectUnavailableException.class, () -> project.agent("x").send("late"));
    }

    @Test void idSlugMergeExpiryRecoveryAndInvalidation() throws Exception {
        client = Corgi.connect(options("demo-a", a));
        var byId = client.project(a);
        assertTrue(byId.waitUntilReady(Duration.ofSeconds(2)));
        // Readiness of the ID does not imply the independent slug handshake has completed.
        eventually(() -> client.project(a) == client.project("demo-a"));
        assertSame(client.project(a), client.project("demo-a"));
        nanos.set(Duration.ofSeconds(90).toNanos());
        assertEquals("snapshot_expired", byId.status().reason());
        eventually(() -> client.scheduler.getActiveCount() == 0);
        byId.refresh();
        assertTrue(byId.waitUntilReady(Duration.ofSeconds(2)));
        release.countDown();
        assertTrue(client.projects().open(b).waitUntilReady(Duration.ofSeconds(2)));
        failure = 401;
        byId.refresh();
        eventually(() -> client.project(b).status().state() == Availability.State.UNAUTHORIZED);
        assertTrue(byId.plan().isEmpty());
        assertThrows(IllegalStateException.class, () -> client.projects().open(a));
    }

    @Test void expiredKeyNeverFetchesSnapshot() throws Exception {
        client = Corgi.connect(options("demo-a").clock(Clock.fixed(
                Instant.parse("2027-12-31T23:59:59Z"), ZoneOffset.UTC)));
        var p = client.project();
        eventually(() -> p.status().state() == Availability.State.UNAUTHORIZED);
        assertEquals("key_expired", p.status().reason());
        assertEquals(List.of("/v1/handshake"), requests);
    }

    @Test void rejectsInvalidOptionsBeforeNetwork() {
        assertThrows(IllegalArgumentException.class, () -> options("demo--a"));
        assertThrows(IllegalArgumentException.class, () -> options());
        assertThrows(IllegalArgumentException.class, () -> options("demo-a").interval(Duration.ZERO));
        assertThrows(IllegalArgumentException.class, () -> options("demo-a").ttl(Duration.ofSeconds(-1)));
        assertThrows(IllegalArgumentException.class, () -> new Corgi.Options("https://example.invalid", " ", List.of("demo-a")));
        assertTrue(requests.isEmpty());
    }

    @Test void at35DirectoryCursorAndCredentialIsolation() throws Exception {
        List<String> calls = new CopyOnWriteArrayList<>();
        server.createContext("/v1/projects/" + a + "/agents", ex -> {
            calls.add(ex.getRequestURI() + " " + ex.getRequestHeaders().getFirst("Authorization"));
            byte[] data = """
                    {"items":[{"alias":"x"}],"next_cursor":"page 2"}
                    """.getBytes(java.nio.charset.StandardCharsets.UTF_8);
            try (ex) {
                ex.sendResponseHeaders(200, data.length);
                ex.getResponseBody().write(data);
            }
        });
        client = Corgi.connect(options("demo-a"));
        assertTrue(client.project().waitUntilReady(Duration.ofSeconds(2)));
        var first = client.project().listAgents();
        assertEquals("x", first.getItems().get(0).getAlias());
        client.project().listAgents(first.getNextCursor());
        String path = "/v1/projects/" + a + "/agents";
        assertEquals(List.of(path + " Bearer fixture", path + "?cursor=page+2 Bearer fixture"), calls);
        var x = client.agent("x");
        assertEquals(path + "/x/.well-known/agent-card.json", x.getCardUri().getPath());
        assertThrows(IllegalArgumentException.class, () -> x.getTask("t", RequestOptions.withToken("other")));
        assertThrows(SecurityException.class, () -> x.downloadArtifact(
                x.getHttpBaseUri().toString().replace(a, b) + "/artifacts/download"));
        String signed = client.endpoint + "/artifacts/download?project=";
        assertThrows(SecurityException.class, () -> x.downloadArtifact(signed + b));
        assertThrows(SecurityException.class, () -> x.downloadArtifact(signed + a + "&project=" + b));
        server.createContext("/artifacts/download", ex -> {
            try (ex) {
                ex.sendResponseHeaders(200, 1);
                ex.getResponseBody().write(42);
            }
        });
        assertArrayEquals(new byte[]{42}, x.downloadArtifact(signed + a).getData());
        assertEquals(2, calls.size());
    }
}
