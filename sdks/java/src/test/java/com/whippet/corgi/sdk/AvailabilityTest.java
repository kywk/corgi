package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.*;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;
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
            Path.of("../../integration/testdata/availability/cases.json").toFile()).get("wire");
    private final String a = response("A1").get("projectId").asText();
    private final String c = wire.at("/helloC/body/projects/0").asText();
    private final String b = response("B1").get("projectId").asText();
    private final HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
    private final ExecutorService pool = Executors.newCachedThreadPool();
    private final CountDownLatch release = new CountDownLatch(1);
    private final List<String> requests = new CopyOnWriteArrayList<>();
    private final List<String> messages = new CopyOnWriteArrayList<>();
    private final AtomicLong nanos = new AtomicLong();
    private volatile String snapshot = "A1", send = "fast";
    private volatile int failure, checkFailure;
    private volatile boolean precise, hold, revoke, omitX;
    private volatile String retryAfter;
    private volatile String rpcReason;
    private final CountDownLatch held = new CountDownLatch(1);
    private CorgiClient client;

    AvailabilityTest() throws IOException {
        server.setExecutor(pool);
        server.createContext("/", this::serve);
        server.start();
    }

    private JsonNode response(String name) { return wire.get(name).get("response"); }

    private void serve(HttpExchange exchange) throws IOException {
        String path = exchange.getRequestURI().toString();
        requests.add(path);
        JsonNode body = HttpTransport.createObjectMapper().readTree(exchange.getRequestBody());
        String name;
        boolean poll = path.contains("/availability");
        if (path.equals("/v1/handshake")) {
            name = body.at("/projects/0").asText().equals(a) ? "helloA" : List.of("helloA", "helloB", "helloC", "helloD").stream()
                    .filter(k -> wire.path(k).get("body").equals(body)).findFirst().orElseThrow();
            if (name.equals("helloB")) {
                try { release.await(); } catch (InterruptedException e) { return; }
            }
        } else if (poll) {
            name = path.contains(b) ? "B1" : snapshot;
            if (hold) {
                held.countDown();
                try { release.await(); } catch (InterruptedException e) { return; }
            }
        } else {
            messages.add(body.at("/message/messageId").asText());
            name = path.contains(b) ? "slow" : send;
        }
        int status = wire.path(name).get("http").asInt();
        if (poll && checkFailure != 0) status = checkFailure;
        if (poll && retryAfter != null) exchange.getResponseHeaders().add("Retry-After", retryAfter);
        if (path.endsWith("message:send") && failure != 0) status = failure;
        ObjectNode result = response(name).deepCopy();
        if (omitX && path.endsWith("?alias=x")) status = 503;
        if (precise && name.equals("helloA")) {
            ((ObjectNode) result.at("/projects/0/permissions")).putArray("actions").add("invoke");
        }
        if (path.endsWith("?alias=denied")) {
            status = 404;
            result.putObject("error").put("code", "target_inaccessible");
        }
        if (precise && poll) {
            var targets = result.putArray("targets");
            for (var flag : response(name).path("targets"))
                if (path.endsWith("?alias=" + flag.get("alias").asText())) targets.add(flag);
        }
        if (revoke && path.endsWith("message:send")) {
            status = 404;
            result.putObject("error").put("code", "project_inaccessible");
        }
        if (rpcReason != null && !poll && !path.equals("/v1/handshake")) {
            status = rpcReason.endsWith("inaccessible") || rpcReason.equals("TASK_NOT_FOUND") ? 404 : 403;
            result.removeAll();
            var error = result.putObject("error").put("code", status)
                    .put("status", status == 404 ? "NOT_FOUND" : "PERMISSION_DENIED")
                    .put("message", status == 404 ? "task not found" : "permission denied");
            var details = error.putArray("details");
            if (!rpcReason.equals("TASK_NOT_FOUND")) details.addObject().put("reason", rpcReason);
            details.addObject().put("reason", status == 404 ? "TASK_NOT_FOUND" : "UNAUTHORIZED");
        }
        byte[] bytes = HttpTransport.createObjectMapper().writeValueAsBytes(result);
        try (exchange) {
            exchange.sendResponseHeaders(status, bytes.length);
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

    @Test void acceptsRegistrationActionsAndAccessClient() throws Exception {
        ((ObjectNode) response("helloA").at("/projects/0")).put("accessClient", "ac_demo");
        ((com.fasterxml.jackson.databind.node.ArrayNode) response("helloA").at("/projects/0/permissions/actions"))
                .add("requestAgent").add("registerSkill").add("registerHarness");
        client = Corgi.connect(options("demo-a"));
        assertTrue(client.project("demo-a").waitUntilReady(Duration.ofSeconds(3)));
        assertEquals("task-fast", client.project(a).agent("x").send("fast").getTask().getId());
    }

    @Test void at31ParallelHandshakeAndIsolation() throws Exception {
        client = Corgi.connect(options(b, "demo-a", c, wire.at("/helloD/body/projects/0").asText()));
        ProjectClient slow = client.project(b);
        AgentClient pending = slow.agent("x");
        assertTrue(client.project("demo-a").waitUntilReady(Duration.ofSeconds(3)));
        assertFalse(slow.waitUntilReady(Duration.ofMillis(10)));
        assertEquals("HANDSHAKING", slow.status().state().name());
        eventually(() -> client.project(c).status().state().name().equals("UNAUTHORIZED"));
        assertThrows(ProjectUnavailableException.class, () -> pending.send("pending"));
        assertThrows(ProjectUnavailableException.class, () -> client.project(c).agent("hidden").send("denied"));
        assertEquals("task-fast", client.project(a).agent("x").send("fast").getTask().getId());
        release.countDown();
        assertTrue(pending.waitUntilReady(Duration.ofSeconds(3)));
        assertEquals("task-slow", pending.send("slow").getTask().getId());
        eventually(() -> client.project(wire.at("/helloD/body/projects/0").asText()).status().state()
                == Availability.State.UNAUTHORIZED);
        assertEquals(4, Collections.frequency(requests, "/v1/handshake"));
        assertEquals(2, messages.size());
        for (String k : List.of("fast", "slow", "A1", "B1"))
            assertEquals(1, Collections.frequency(requests, wire.path(k).get("path").asText()));
    }

    @Test void at35ExplicitOpenAndDefault() throws Exception {
        client = Corgi.connect(options("demo-a"));
        assertTrue(client.agent("x").waitUntilReady(Duration.ofSeconds(3)));
        assertSame(client.project(a), client.projects().open("demo-a"));
        assertThrows(IllegalArgumentException.class, () -> client.project(b));
        assertEquals(2, requests.size());
        ProjectClient other = client.projects().open(b);
        assertThrows(IllegalStateException.class, () -> client.agent("x"));
        assertThrows(ProjectUnavailableException.class, () -> other.agent("x").send("pending"));
        assertTrue(messages.isEmpty());
        release.countDown();
        assertTrue(other.waitUntilReady(Duration.ofSeconds(3)));
        assertEquals(4, requests.size());
    }

    @Test void at32ExpiryAndRecovery() throws Exception {
        client = Corgi.connect(options("demo-a"));
        AgentClient agent = client.agent("x");
        assertTrue(agent.waitUntilReady(Duration.ofSeconds(3)));
        nanos.set(Duration.ofSeconds(90).toNanos());
        assertFalse(agent.isAvailable());
        assertEquals("snapshot_expired", agent.status().reason());
        assertThrows(ProjectUnavailableException.class, () -> agent.send("expired"));
        assertEquals(2, requests.size());
        client.project(a).refresh();
        assertTrue(agent.waitUntilReady(Duration.ofSeconds(3)));
        assertTrue(messages.isEmpty());
    }

    @Test void at33RetryFixedProjectAndMessage() throws Exception {
        client = Corgi.connect(options("demo-a"));
        AgentClient agent = client.agent("x");
        assertTrue(agent.waitUntilReady(Duration.ofSeconds(3)));
        failure = 503;
        assertThrows(CorgiApiException.class, () -> agent.send("test"));
        assertEquals(4, Collections.frequency(requests, wire.at("/fast/path").asText()));
        assertEquals(4, messages.size());
        assertEquals(1, new HashSet<>(messages).size());
        assertTrue(agent.isAvailable());
    }
    private void load(int revision) throws Exception {
        snapshot = "A" + revision;
        client.project(a).refresh();
        eventually(() -> client.project(a).status().revision() == revision);
    }

    @Test void at32StaleReplyEventsGroupAndRecovery() throws Exception {
        client = Corgi.connect(options("demo-a"));
        AgentClient x = client.agent("x"), y = client.agent("y"), group = client.agent("g");
        assertTrue(x.waitUntilReady(Duration.ofSeconds(3)));
        List<String> events = new CopyOnWriteArrayList<>();
        client.subscribe(change -> { throw new IllegalStateException(); });
        var sub = client.subscribe(change -> events.add(change.alias() == null ? "project" : change.alias()));
        hold = true;
        client.project().refresh();
        assertTrue(held.await(2, TimeUnit.SECONDS));
        client.project().refresh();
        hold = false;
        send = "stale";
        snapshot = "A2";
        assertEquals("target_disabled", assertThrows(CorgiApiException.class, () -> x.send("stale")).getCode());
        eventually(() -> x.status().revision() == 2);
        release.countDown();
        assertThrows(AgentUnavailableException.class, () -> x.send("blocked"));
        assertTrue(group.isAvailable());
        assertTrue(y.isAvailable());
        assertEquals(1, messages.size());
        load(3);
        assertEquals(Availability.State.SUSPENDED, client.project().status().state());
        assertEquals("project_suspended", x.status().reason());
        assertThrows(ProjectUnavailableException.class, () -> y.send("paused"));
        load(4);
        assertTrue(y.isAvailable());
        assertFalse(x.isAvailable());
        load(5);
        assertTrue(x.isAvailable());
        load(6);
        assertFalse(group.isAvailable());
        assertThrows(AgentUnavailableException.class, () -> group.send("blocked"));
        load(7);
        assertTrue(group.isAvailable());
        eventually(() -> events.size() >= 12);
        assertEquals(List.of("x", "project", "g", "x", "y", "project", "g", "x", "y", "x", "g", "g"), events);
        sub.close();
        assertEquals(1, messages.size());
        send = "restored";
        assertEquals("task-restored", x.send("fresh").getTask().getId());
        nanos.set(Duration.ofSeconds(90).toNanos());
        assertFalse(x.isAvailable());
        assertEquals(12, events.size());
    }

    @Test void at32CloseCancelsChecksWaitersAndQueuedCallbacks() throws Exception {
        hold = true;
        client = Corgi.connect(options("demo-a").interval(Duration.ofMillis(20)));
        var project = client.project();
        assertTrue(held.await(2, TimeUnit.SECONDS));
        var callbacks = new AtomicInteger();
        client.subscribe(e -> callbacks.incrementAndGet());
        var waiter = pool.submit(() -> project.waitUntilReady(Duration.ofMinutes(1)));
        client.close();
        client.close();
        release.countDown();
        assertFalse(waiter.get(1, TimeUnit.SECONDS));
        assertTrue(client.scheduler.awaitTermination(1, TimeUnit.SECONDS));
        assertEquals(Availability.State.CLOSED, project.status().state());
        assertEquals(0, callbacks.get());
        assertEquals(2, requests.size());
        assertThrows(ProjectUnavailableException.class, () -> project.agent("x").send("late"));
    }

    @Test void at32PreciseLookupsKeepOtherAliasesAndExpireIndependently() throws Exception {
        precise = true;
        client = Corgi.connect(options("demo-a"));
        var denied = client.agent("denied");
        var x = client.agent("x");
        assertTrue(x.waitUntilReady(Duration.ofSeconds(2)));
        assertFalse(denied.isAvailable());
        var y = client.agent("y");
        assertTrue(y.waitUntilReady(Duration.ofSeconds(2)));
        assertTrue(x.isAvailable());
        assertTrue(requests.contains(wire.at("/A1/path").asText() + "?alias=x"));
        assertTrue(requests.contains(wire.at("/A1/path").asText() + "?alias=y"));
        assertFalse(requests.stream().anyMatch(path -> path.contains("alias=g")));
        int total = requests.size();
        for (int i = 0; i < 10; i++) assertTrue(y.status().available());
        assertEquals(total, requests.size());
        nanos.set(Duration.ofSeconds(80).toNanos());
        omitX = true;
        load(2);
        scheduled(5);
        nanos.set(Duration.ofSeconds(90).toNanos());
        assertTrue(client.project().isAvailable());
        assertEquals("snapshot_expired", x.status().reason());
        assertThrows(AgentUnavailableException.class, () -> x.send("expired"));
    }

    @ParameterizedTest
    @CsvSource({"403,target_disabled", "403,project_suspended", "404,project_inaccessible",
            "404,target_inaccessible", "404,TASK_NOT_FOUND"})
    void at41RpcRejectionIsImmediateAndScoped(int status, String reason) throws Exception {
        release.countDown();
        client = Corgi.connect(options("demo-a", b));
        var project = client.project("demo-a");
        var x = project.agent("x");
        var y = project.agent("y");
        var peer = client.project(b).agent("x");
        assertTrue(x.waitUntilReady(Duration.ofSeconds(2)));
        assertTrue(y.isAvailable());
        assertTrue(peer.waitUntilReady(Duration.ofSeconds(2)));
        checkFailure = 503; // No successful refresh can mask the immediate rejection.
        rpcReason = reason;
        var error = assertThrows(CorgiApiException.class, () -> {
            if (reason.equals("TASK_NOT_FOUND")) x.getTask("missing");
            else x.send("stale");
        });
        assertEquals(status, error.getStatusCode());
        assertEquals(reason, error.getCode());
        assertFalse(error.isRetryable());
        assertTrue(peer.isAvailable());
        switch (reason) {
            case "project_suspended", "project_inaccessible" -> {
                assertEquals(status == 403 ? Availability.State.SUSPENDED : Availability.State.UNAUTHORIZED,
                        project.status().state());
                assertFalse(x.isAvailable());
                assertThrows(ProjectUnavailableException.class, () -> y.send("blocked"));
            }
            case "target_disabled", "target_inaccessible" -> {
                assertEquals(reason, x.status().reason());
                assertEquals(status != 403, x.status().enabled());
                assertThrows(AgentUnavailableException.class, () -> x.send("blocked"));
                assertTrue(y.isAvailable());
            }
            case "TASK_NOT_FOUND" -> {
                assertTrue(x.isAvailable());
                assertTrue(y.isAvailable());
            }
        }
        assertEquals(1, messages.size());
    }

    @Test void at32RevocationAndInvalidKeyDoNotFallback() throws Exception {
        release.countDown();
        client = Corgi.connect(options("demo-a", b));
        var x = client.project("demo-a").agent("x");
        var peer = client.project(b).agent("x");
        assertTrue(x.waitUntilReady(Duration.ofSeconds(2)));
        assertTrue(peer.waitUntilReady(Duration.ofSeconds(2)));
        revoke = true;
        assertThrows(CorgiApiException.class, () -> x.send("revoke"));
        assertThrows(ProjectUnavailableException.class, () -> x.getTask("t"));
        assertTrue(peer.isAvailable());
        revoke = false;
        assertTrue(client.projects().open("demo-a").waitUntilReady(Duration.ofSeconds(2)));
        assertTrue(x.isAvailable());
        failure = 401;
        assertThrows(CorgiApiException.class, () -> peer.send("invalid"));
        assertEquals("invalid_key", x.status().reason());
        assertEquals("invalid_key", peer.status().reason());
        assertThrows(IllegalStateException.class, () -> client.projects().open(a));
        assertEquals(2, messages.size());
    }

    @Test void at33SchedulerDelaysNoTransportRetryAndReset() throws Exception {
        var options = options("demo-a");
        assertEquals(Duration.ofSeconds(5), options.timeout);
        assertEquals(Duration.ofSeconds(90), options.ttl);
        client = Corgi.connect(options);
        assertTrue(client.project().waitUntilReady(Duration.ofSeconds(3)));
        scheduled(30);
        checkFailure = 503;
        int count = 2;
        for (int wait : List.of(5, 10, 20, 40, 60, 60, 75)) {
            if (wait == 75) retryAfter = "75";
            client.project().refresh();
            int expected = ++count;
            eventually(() -> requests.size() == expected);
            scheduled(wait);
            assertTrue(client.project().isAvailable());
        }
        checkFailure = 0;
        load(2);
        scheduled(30);
        assertEquals(count + 1, requests.size());
        assertTrue(messages.isEmpty());
    }

    private void scheduled(int seconds) throws Exception {
        eventually(() -> client.scheduler.getQueue().stream().map(task -> (Delayed) task).anyMatch(task -> {
            long ms = task.getDelay(TimeUnit.MILLISECONDS);
            return ms > seconds * 1000L - 1000 && ms <= seconds * 1000L;
        }));
    }

    @Test void at33TimeoutAndAutomaticRecovery() throws Exception {
        hold = true;
        client = Corgi.connect(options("demo-a").timeout(Duration.ofMillis(250)).interval(Duration.ofMillis(50))
                .backoff(Duration.ofMillis(40), Duration.ofMillis(80)).ttl(Duration.ofMillis(900)));
        assertTrue(held.await(2, TimeUnit.SECONDS));
        eventually(() -> client.project().status().state() == Availability.State.UNAVAILABLE);
        hold = false;
        assertTrue(client.project().waitUntilReady(Duration.ofSeconds(2)));
        snapshot = "A2";
        eventually(() -> client.project().status().revision() == 2);
        assertEquals(1, Collections.frequency(requests, "/v1/handshake"));
        assertTrue(messages.isEmpty());
    }

    @Test void at32ExpiredKeyNeverFetchesSnapshot() throws Exception {
        client = Corgi.connect(options("demo-a").clock(Clock.fixed(
                Instant.parse("2027-12-31T23:59:59Z"), ZoneOffset.UTC)));
        var p = client.project();
        eventually(() -> p.status().state() == Availability.State.UNAUTHORIZED);
        assertEquals("key_expired", p.status().reason());
        assertThrows(ProjectUnavailableException.class, () -> p.agent("x").send("expired"));
        assertEquals(List.of("/v1/handshake"), requests);
    }

    @Test void at32CloseDropsQueuedNotifications() throws Exception {
        client = Corgi.connect(options("demo-a"));
        assertTrue(client.project().waitUntilReady(Duration.ofSeconds(2)));
        var entered = new CountDownLatch(1);
        var exited = new CountDownLatch(1);
        var called = new AtomicInteger();
        client.subscribe(change -> {
            entered.countDown();
            try { release.await(); } catch (InterruptedException ignored) { }
            finally { exited.countDown(); }
        });
        client.subscribe(change -> called.incrementAndGet());
        load(3);
        assertTrue(entered.await(2, TimeUnit.SECONDS));
        client.close();
        release.countDown();
        assertTrue(exited.await(2, TimeUnit.SECONDS));
        assertEquals(0, called.get());
    }

    @Test void at32OlderRevisionCannotRestoreAndArchiveStopsPolling() throws Exception {
        snapshot = "A2";
        client = Corgi.connect(options("demo-a"));
        var x = client.agent("x");
        assertTrue(client.project().waitUntilReady(Duration.ofSeconds(2)));
        scheduled(30);
        snapshot = "A1";
        client.project().refresh();
        scheduled(5);
        assertEquals(2, x.status().revision());
        assertFalse(x.isAvailable());
        ((ObjectNode) response("A3").get("project")).put("reason", "project_archived");
        load(3);
        assertEquals(Availability.State.ARCHIVED, client.project().status().state());
        client.project().refresh();
        assertTrue(client.scheduler.getQueue().isEmpty());
        assertEquals(4, requests.size());
    }

    @Test void at35IdSlugMergeExistingHandles() throws Exception {
        client = Corgi.connect(options("demo-a", a));
        var byId = client.project(a).agent("x");
        var bySlug = client.project("demo-a").agent("x");
        assertTrue(byId.waitUntilReady(Duration.ofSeconds(2)));
        assertTrue(bySlug.waitUntilReady(Duration.ofSeconds(2)));
        assertSame(client.project(a), client.project("demo-a"));
        assertEquals(client.agent("x").getHttpBaseUri(), bySlug.getHttpBaseUri());
        load(2);
        assertFalse(byId.isAvailable());
        assertFalse(bySlug.isAvailable());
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
