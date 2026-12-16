package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.sun.net.httpserver.*;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.time.*;
import java.util.*;
import java.util.concurrent.*;
import java.util.concurrent.atomic.*;
import org.junit.jupiter.api.*;
import static org.junit.jupiter.api.Assertions.*;
import static com.whippet.corgi.sdk.Status.Connection.*;

@Timeout(8)
class HeartbeatTest {
    private static final String ID = "prj_019b4a2e-7c12-7000-8000-123456789abc";
    private static final Duration WAIT = Duration.ofSeconds(2);
    private final HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
    private final ExecutorService pool = Executors.newCachedThreadPool();
    private final AtomicLong clock = new AtomicLong();
    private final AtomicInteger ticks = new AtomicInteger();
    private final UUID instance = UUID.randomUUID();
    private final CountDownLatch entered = new CountDownLatch(1), release = new CountDownLatch(1);
    private final com.fasterxml.jackson.databind.ObjectMapper mapper = HttpTransport.createObjectMapper();
    private volatile boolean block, busy, pending, denied, offline, full, four, fourthApproved;
    private volatile int age;
    private volatile int code = 200, revision = 7;
    private volatile String scope = "ac_demo";
    private volatile JsonNode query, sent;
    private volatile Headers headers;
    private volatile String path;
    private CorgiClient client;

    HeartbeatTest() throws IOException {
        server.setExecutor(pool);
        server.createContext("/", this::serve);
        server.start();
    }

    @AfterEach void stop() {
        release.countDown();
        if (client != null) client.close();
        server.stop(0);
        pool.shutdownNow();
    }

    private void serve(HttpExchange ex) throws IOException {
        try (ex) {
            String uri = ex.getRequestURI().toString();
            boolean hello = uri.equals("/v1/handshake");
            var request = mapper.readTree(ex.getRequestBody());
            if (uri.endsWith("/messages:send")) {
                sent = request;
                respond(ex, 200, mapper.readTree("""
                        {"taskId":"t1","contextId":"c1","status":"working"}"""));
                return;
            }
            var selector = hello ? request.at("/projects/0/agents/0") : request.at("/agents/0");
            int version = selector.path("bindingRevision").asInt(revision);
            if (!hello) {
                ticks.incrementAndGet();
                headers = ex.getRequestHeaders();
                query = request;
                path = uri;
                ex.getResponseHeaders().set("Cache-Control", "private, no-cache");
                if (ex.getRequestMethod().equals("GET")) ex.getResponseHeaders().set("ETag", "\"demo\"");
                if (block) {
                    entered.countDown();
                    try { release.await(); } catch (InterruptedException e) { return; }
                }
                if (code == 304) { ex.sendResponseHeaders(304, -1); return; }
                if (code != 200) {
                    respond(ex, code, mapper.readTree("""
                            {"error":{"code":"transport_error","message":"failed","retryable":true}}"""));
                    return;
                }
            }
            var p = mapper.createObjectNode().put("id", ID).put("accessClient", scope)
                    .put("available", true).put("revision", revision);
            var now = Instant.now().truncatedTo(java.time.temporal.ChronoUnit.SECONDS).minusSeconds(age);
            boolean blocked = denied || pending && version == 8;
            var agent = p.putArray("agents").addObject().put("name", "reader").put("enabled", !blocked)
                    .put("bindingId", "bind_" + version).put("bindingRevision", version)
                    .put("registration", denied ? "revoked" : blocked ? "pending_review" : "enabled")
                    .put("online", denied ? "unknown" : "online").put("available", !blocked).put("allowQueue", true)
                    .put("ready", !busy && !blocked).put("observedAt", now.toString())
                    .put("onlineValidUntil", now.plusSeconds(30).toString())
                    .put("statusValidUntil", now.plusSeconds(90).toString());
            agent.putArray("capabilities").add("read");
            if (busy) agent.put("reason", "capacity_busy");
            if (blocked) agent.putObject("error").put("code", denied ? "resource_revoked" : "pending_review")
                    .put("message", "Blocked").put("actionRequired", "admin").put("retryable", false).put("traceId", "tr1");
            if (offline) agent.put("online", "offline").put("ready", false);
            if (full) {
                agent.put("ready", false).put("available", false).putObject("error").put("code", "queue_full")
                        .put("retryable", true).put("actionRequired", "none").put("traceId", "tr1").put("message", "Full");
            }
            if (four) {
                var agents = p.withArray("agents");
                for (String name : List.of("two", "three", "four")) {
                    if (!name.equals("four") || fourthApproved)
                        agents.add(agent.deepCopy().put("name", name).put("bindingId", "bind_" + name));
                }
            }
            if (!hello) { respond(ex, 200, p); return; }
            p.put("index", 0).put("name", "Demo").put("slug", "demo").putArray("missing");
            p.putObject("permissions").put("access", true).putArray("actions").add("invoke").add("resume").add("discover");
            ObjectNode result = (ObjectNode) mapper.readTree("""
                    {"protocolVersion":"1.0","supported":["agent_bindings"],"negotiated":["agent_bindings"],
                     "workspace":{"id":"W","name":"Demo"},"apiKey":{"name":"K"},"errors":[]}""");
            result.putArray("projects").add(p);
            respond(ex, 200, result);
        }
    }

    private void respond(HttpExchange ex, int code, JsonNode value) throws IOException {
        byte[] bytes = mapper.writeValueAsBytes(value);
        ex.sendResponseHeaders(code, bytes.length);
        ex.getResponseBody().write(bytes);
    }

    private ManifestInput input(int revision) {
        var doc = mapper.createObjectNode().put("manifestVersion", "1.0").put("project", "demo").put("namespace", "demo");
        var agents = doc.putArray("agents");
        agents.addObject().put("name", "reader").put("bindingId", "bind_" + revision).put("bindingRevision", revision);
        agents.addObject().put("name", "optional").put("required", false);
        return new ManifestInput.Document(doc, null);
    }

    private AgentClient connect(Corgi.Project project) throws Exception {
        client = Corgi.connect(new Corgi.Options("http://127.0.0.1:" + server.getAddress().getPort(),
                "example", project).allowInsecureHttp(true).observe("demo", "1.0", instance).ticker(clock::get));
        assertTrue(client.waitUntilAvailable(WAIT));
        return client.agent("reader");
    }

    private AgentClient manifest() throws Exception {
        return connect(new Corgi.Project(input(7), Corgi.Source.MANIFEST, Corgi.Registration.VERIFY_ONLY));
    }

    private void at(long millis) { clock.set(TimeUnit.MILLISECONDS.toNanos(millis)); }

    @Test void profileLimitsAndRoundTrip() {
        for (var profile : Corgi.Profile.values()) {
            for (long floor : List.of(0L, 45000L)) {
                long deadline = Heartbeat.connectionMillis(profile, floor);
                assertEquals(floor > 0 ? 51000 : profile == Corgi.Profile.BACKGROUND ? 39000 : 30000, deadline);
                for (int jitter = -10; jitter <= 10; jitter++)
                    assertTrue(Math.max(floor, Heartbeat.delayMillis(profile, 0, jitter)) + 5000 < deadline);
            }
        }
        for (int i = 1; i <= 6; i++)
            assertEquals(Math.min(60000, 5000 << (i - 1)), Heartbeat.delayMillis(Corgi.Profile.STANDARD, i, 0));
        assertEquals(60000, Heartbeat.delayMillis(Corgi.Profile.STANDARD, 5, 10));
        var t = new Heartbeat.Time(0, Duration.ofSeconds(2).toNanos(), Instant.EPOCH);
        assertEquals(Duration.ofSeconds(10).toNanos(), t.deadline(Instant.EPOCH.plusSeconds(12), 30) - t.end());
    }

    @Test void disconnectedQueueExpiresAtNinetyAndRecovers() throws Exception {
        var a = connect(new Corgi.Project("demo").withDispatch(Corgi.Dispatch.ALLOW_QUEUE));
        at(10000);
        code = 503;
        assertThrows(CorgiApiException.class, client::refresh);
        assertEquals(DEGRADED, a.status().connection());
        assertTrue(a.isReady());
        at(30000);
        assertEquals(DISCONNECTED, a.status().connection());
        assertEquals("unknown", a.status().online());
        assertTrue(a.isAvailable());
        assertFalse(a.isReady());
        at(90000);
        assertFalse(a.isAvailable());
        assertThrows(ProjectUnavailableException.class, () -> a.send("blocked"));
        code = 200;
        revision++;
        a.refresh();
        assertTrue(a.isReady());
        assertEquals(CONNECTED, a.status().connection());
        denied = true;
        client.refresh();
        assertFalse(a.isAvailable());
        assertEquals("tr1", assertThrows(AgentUnavailableException.class, () -> a.send("blocked")).getTraceId());
        assertNull(sent);
    }

    @Test void conditionalReadOnlyRenewsConnection() throws Exception {
        var a = connect(new Corgi.Project("demo"));
        client.refresh();
        assertEquals("/v1/projects/" + ID + "/availability", path);
        assertEquals(instance.toString(), headers.getFirst("Corgi-Instance-Id"));
        assertEquals("java", headers.getFirst("Corgi-Sdk-Language"));
        assertNull(headers.getFirst("If-None-Match"));
        at(20000);
        code = 304;
        client.refresh();
        assertEquals("\"demo\"", headers.getFirst("If-None-Match"));
        at(29999);
        assertTrue(a.isReady());
        at(30000);
        assertEquals(CONNECTED, a.status().connection());
        assertFalse(a.isOnline());
        assertFalse(a.isAvailable());
        assertThrows(AgentUnavailableException.class, () -> a.send("blocked"));
        code = 200;
        revision = 6;
        assertThrows(CorgiApiException.class, client::refresh);
        assertNull(headers.getFirst("If-None-Match"));
        assertEquals(7, a.status().revision());
        scope = "ac_other";
        assertThrows(CorgiApiException.class, client::refresh);
        assertEquals(UNAUTHORIZED, a.status().connection());
    }

    @Test void busyOptionalEventsAndCancellation() throws Exception {
        busy = true;
        var a = manifest();
        assertTrue(a.waitUntilAvailable(WAIT));
        assertFalse(client.waitUntilReady(Duration.ofMillis(2)));
        assertEquals("capacity_busy", a.status().reason());
        assertEquals(List.of("read"), a.capabilities().values());
        assertThrows(UnsupportedOperationException.class, () -> a.capabilities().values().clear());
        var waiting = new CountDownLatch(1);
        var interrupted = pool.submit(() -> {
            waiting.countDown();
            return a.waitUntilReady(Duration.ofMinutes(1));
        });
        assertTrue(waiting.await(1, TimeUnit.SECONDS));
        assertTrue(interrupted.cancel(true));
        var events = new LinkedBlockingQueue<StatusEvent>();
        try (var sub = a.subscribe(events::add)) {
            a.refresh();
            assertEquals("/v1/projects/" + ID + "/availability/query", path);
            assertEquals(Corgi.validate(input(7)).manifestHash(), query.path("manifestHash").asText());
            assertEquals(4, query.at("/agents/0").size());
            assertFalse(query.path("includeDiscovered").asBoolean());
            busy = false;
            client.refresh();
            assertTrue(client.waitUntilReady(WAIT));
            var event = events.poll(1, TimeUnit.SECONDS);
            assertNotNull(event);
            assertEquals("agentStatusChanged", event.type());
            assertFalse(event.before().ready());
            assertTrue(event.after().ready());
            assertTrue(events.isEmpty());
        }
        assertFalse(client.agent("optional").isAvailable());
        assertEquals(2, ticks.get());
    }

    @Test void reloadAndPinnedContinuation() throws Exception {
        var a = manifest();
        a.send("initial");
        String hash = sent.path("manifestHash").asText();
        assertThrows(ManifestException.class, () -> client.reloadManifest(input(-1)));
        assertTrue(a.isReady());
        pending = true;
        var diff = client.reloadManifest(input(8));
        assertEquals(List.of("reader"), diff.changed());
        assertTrue(client.waitUntilReady(WAIT));
        assertTrue(a.info().pendingApproval());
        assertEquals(7, a.info().activeRevision());
        assertEquals(8, a.info().desiredRevision());
        pending = false;
        a.refresh();
        assertEquals(8, a.info().activeRevision());
        a.resumeInput("t1", "c1", Map.of("answer", true));
        assertEquals(7, sent.path("bindingRevision").asInt());
        assertEquals(hash, sent.path("manifestHash").asText());
        pending = true;
        client.reloadManifest(input(8), ReloadMode.IMMEDIATE);
        assertFalse(a.isAvailable());
        assertFalse(client.waitUntilReady(Duration.ofMillis(10)));
    }

    @Test void partialGrantAndFourthApproval() throws Exception {
        four = true;
        var doc = mapper.createObjectNode().put("manifestVersion", "1.0").put("project", "demo").put("namespace", "demo");
        var agents = doc.putArray("agents");
        for (String name : List.of("reader", "two", "three", "four")) agents.addObject().put("name", name);
        var spec = new Corgi.Project(new ManifestInput.Document(doc, null), Corgi.Source.MANIFEST,
                Corgi.Registration.VERIFY_ONLY);
        client = Corgi.connect(new Corgi.Options("http://127.0.0.1:" + server.getAddress().getPort(),
                "example", spec).allowInsecureHttp(true));
        assertTrue(client.agent("reader").waitUntilReady(WAIT));
        assertFalse(client.waitUntilAvailable(Duration.ofMillis(1)));
        var status = client.project().status();
        assertEquals(4, status.items().size());
        assertEquals(List.of("four"), status.unavailableItems().stream().map(Status::name).toList());
        client.agent("reader").send("allowed");
        assertEquals("reader", sent.path("name").asText());
        fourthApproved = true;
        client.refresh();
        assertTrue(client.waitUntilReady(WAIT));
    }

    @Test void offlineQueueAndEarlierEvidenceExpiry() throws Exception {
        age = 18;
        var a = connect(new Corgi.Project("demo"));
        at(12000);
        assertEquals("unknown", a.status().online());
        assertFalse(a.isAvailable());
        age = 0;
        offline = true;
        client.refresh();
        assertEquals("offline", a.status().online());
        assertFalse(a.isAvailable());
        client.close();
        a = connect(new Corgi.Project("demo").withDispatch(Corgi.Dispatch.ALLOW_QUEUE));
        assertTrue(a.isAvailable());
        assertFalse(a.isReady());
        full = true;
        a.refresh();
        assertFalse(a.isAvailable());
        assertEquals("queue_full", a.status().reason());
    }

    @Test void sameRevisionOlderHealthAndSharedRefresh() throws Exception {
        var a = manifest();
        age = 10;
        assertThrows(CorgiApiException.class, a::refresh);
        assertTrue(a.isReady());
        age = 0;
        block = true;
        var first = pool.submit(() -> { a.refresh(); return true; });
        assertTrue(entered.await(2, TimeUnit.SECONDS));
        CompletableFuture<Void> shared;
        synchronized (client) {
            shared = client.project().requestRefresh();
            assertSame(shared, client.project().requestRefresh());
        }
        release.countDown();
        shared.get();
        assertTrue(first.get());
        assertEquals(2, ticks.get());
    }

    @Test void pendingVersionDoesNotRenewRetainedEvidence() throws Exception {
        var a = manifest();
        pending = true;
        client.reloadManifest(input(8));
        assertTrue(client.waitUntilReady(WAIT));
        assertEquals(7, a.info().activeRevision());
        client.refresh();
        assertEquals(8, query.at("/agents/0/bindingRevision").asInt());
        client.refresh();
        assertEquals(7, query.at("/agents/0/bindingRevision").asInt());
        at(30000);
        assertFalse(a.isAvailable());
        assertTrue(a.info().pendingApproval());
    }

    @Test void latePollCannotReplaceNewManifest() throws Exception {
        var a = manifest();
        block = true;
        var inFlight = pool.submit(() -> { a.refresh(); return true; });
        assertTrue(entered.await(2, TimeUnit.SECONDS));
        client.reloadManifest(input(8), ReloadMode.IMMEDIATE);
        assertTrue(a.waitUntilReady(WAIT));
        release.countDown();
        assertThrows(ExecutionException.class, inFlight::get);
        assertEquals(8, a.info().bindingRevision());
    }
}
