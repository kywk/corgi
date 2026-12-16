package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.*;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.sun.net.httpserver.*;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.file.Path;
import java.time.Duration;
import java.util.*;
import java.util.concurrent.*;
import java.util.concurrent.atomic.*;
import java.util.function.BooleanSupplier;
import org.junit.jupiter.api.*;
import static org.junit.jupiter.api.Assertions.*;
import static com.whippet.corgi.sdk.Corgi.Source.*;
import static com.whippet.corgi.sdk.Corgi.Registration.*;

@Timeout(10)
class RegistrationProtocolTest {
    private final ObjectMapper mapper = HttpTransport.createObjectMapper();
    private final HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
    private final String endpoint = "http://127.0.0.1:" + server.getAddress().getPort();
    private final Path root = Path.of("../../integration/testdata/consumer-registration");
    private final ManifestInput input = new ManifestInput.File(root.resolve("first.json"));
    private final Manifest manifest = Corgi.validate(input);
    private final String id = "prj_019b4a2e-7c12-7000-8000-123456789abc";
    private final List<JsonNode> requests = new CopyOnWriteArrayList<>();
    private final List<String> paths = new CopyOnWriteArrayList<>();
    private final ObjectNode hello = (ObjectNode) mapper.readTree("""
            {"protocolVersion":"1.0","supported":["agent_bindings"],"negotiated":["agent_bindings"],
            "workspace":{"id":"W","name":"Demo"},"apiKey":{"name":"K","expiresAt":null},
            "projects":[{"index":0,"id":"prj_019b4a2e-7c12-7000-8000-123456789abc","slug":"accounting",
            "name":"Accounting","parentProjectId":null,"accessClient":"ac_erp","available":true,
            "permissions":{"access":true,"createSubproject":false,"actions":["requestAgent","registerSkill"]},
            "revision":1,"agents":[],"missing":[]}],"errors":[]}
            """);
    private final ObjectNode project = (ObjectNode) hello.at("/projects/0");
    private final JsonNode registration = mapper.readTree("""
            {"registrationId":"reg_demo","items":[
            {"itemId":"item_1","kind":"agent","name":"invoice-reader","revision":1,"status":"pending_review","actionRequired":"admin"},
            {"itemId":"item_2","kind":"agent","name":"invoice-writer","revision":2,"status":"rejected","actionRequired":"consumer"}],
            "errors":[{"code":"permission_denied","index":1,"message":"Denied","retryable":false,"traceId":"tr1","actionRequired":"admin"}]}
            """);
    private final ObjectNode problem = (ObjectNode) mapper.readTree("""
            {"error":{"code":"rate_limited","message":"Busy","retryable":true,"retryAfter":0,
            "traceId":"tr1","actionRequired":"none","reasons":["busy"]}}
            """);
    private final AtomicInteger failures = new AtomicInteger();
    private volatile String failPath = "/registrations";
    private volatile String retryAfter;
    private volatile int success = 201;

    RegistrationProtocolTest() throws IOException {
        project.putArray("missing").add(mapper.valueToTree(manifest.resources().get(1)));
        server.createContext("/", this::serve);
        server.start();
    }

    @AfterEach void stop() { server.stop(0); }

    private void serve(HttpExchange exchange) throws IOException {
        try (exchange) {
            String path = exchange.getRequestURI().toString();
            paths.add(path);
            requests.add(mapper.readTree(exchange.getRequestBody()));
            if (!"POST".equals(exchange.getRequestMethod())
                    || !"Bearer fixture".equals(exchange.getRequestHeaders().getFirst("Authorization"))) {
                exchange.sendResponseHeaders(401, -1);
                return;
            }
            boolean error = path.endsWith(failPath) && failures.getAndDecrement() > 0;
            boolean plan = path.equals("/v1/handshake");
            boolean query = path.endsWith("/availability/query");
            byte[] data = mapper.writeValueAsBytes(error ? problem : plan ? hello : query ? project : registration);
            if (error && retryAfter != null) exchange.getResponseHeaders().set("Retry-After", retryAfter);
            exchange.sendResponseHeaders(error ? 429 : plan || query ? 200 : success, data.length);
            exchange.getResponseBody().write(data);
        }
    }

    private Corgi.Options options() {
        return new Corgi.Options(endpoint, "fixture", input).allowInsecureHttp(true)
                .backoff(Duration.ofMillis(1), Duration.ofMillis(4));
    }

    private Corgi.Options options(Corgi.Project... specs) {
        return new Corgi.Options(endpoint, "fixture", specs).allowInsecureHttp(true);
    }

    private static void await(BooleanSupplier condition) throws InterruptedException {
        long start = System.nanoTime();
        while (!condition.getAsBoolean()) {
            assertTrue(System.nanoTime() - start < TimeUnit.SECONDS.toNanos(3));
            Thread.sleep(5);
        }
    }

    @Test void ac01ProjectBoundary() throws IOException, InterruptedException {
        var sample = mapper.readTree(root.resolveSibling("subproject/handshake.json").toFile());
        hello.removeAll().setAll((ObjectNode) sample.get("response"));
        var clock = java.time.Clock.fixed(java.time.Instant.parse("2026-01-01T00:00:00Z"), java.time.ZoneOffset.UTC);
        var opts = options(new Corgi.Project("accounting")).clock(clock);
        var result = Corgi.plan(opts).projects().get(0).project();
        assertEquals(sample.get("request"), requests.get(0));
        assertEquals(id, result.id());
        assertNull(result.parentProjectId());
        assertFalse(result.permissions().createSubproject());

        var wire = mapper.readTree(root.resolveSibling("subproject/cases.json").toFile()).get("wire");
        hello.removeAll().setAll((ObjectNode) wire.at("/parentHello/response"));
        var parentOptions = options(new Corgi.Project("testing")).clock(clock);
        assertTrue(Corgi.plan(parentOptions).projects().get(0).project().permissions().createSubproject());
        assertEquals(wire.at("/parentHello/body"), requests.get(1));

        ((ObjectNode) hello.at("/projects/0/permissions")).putArray("actions").add("invoke");
        assertEquals("project_inaccessible", assertThrows(CorgiApiException.class,
                () -> Corgi.plan(parentOptions)).getCode());
        ((ObjectNode) hello.at("/projects/0/permissions")).putArray("actions").add("discover");
        ((ObjectNode) hello.at("/projects/0/permissions")).put("createSubproject", false);
        ((ObjectNode) hello.at("/projects/0")).put("parentProjectId", id);
        assertEquals("project_inaccessible", assertThrows(CorgiApiException.class,
                () -> Corgi.plan(parentOptions)).getCode());
    }

    @Test void planAndRegisterOnlyExactMissingContent() throws Exception {
        var plan = Corgi.plan(options()).projects().get(0);
        assertEquals(3, plan.project().agents().size());
        assertEquals("unassigned", plan.project().agents().get(1).reason());
        assertEquals(List.of("/v1/handshake"), paths);
        assertEquals(manifest.handshakeProject("manifest"), requests.get(0).at("/projects/0"));
        for (int status : List.of(201, 200)) {
            success = status;
            var result = Corgi.register(options()).registrations().get(0);
            assertEquals("reg_demo", result.registrationId());
            assertEquals("rejected", result.items().get(1).status());
            assertEquals(1, result.errors().get(0).index());
            assertEquals("/v1/projects/" + id + "/registrations", paths.get(paths.size() - 1));
            assertEquals(manifest.registration(Set.of(manifest.resources().get(1))), requests.get(requests.size() - 1));
        }
    }

    @Test void verifyOnlyIsReadOnlyEvenInMixedBatch() throws Exception {
        var verify = new Corgi.Project(manifest, MANIFEST, VERIFY_ONLY);
        var mixed = options(new Corgi.Project("demo-a"), verify);
        assertEquals("ConfigurationError", assertThrows(CorgiApiException.class,
                () -> Corgi.register(mixed)).getCategory());
        assertTrue(requests.isEmpty());
        try (var client = Corgi.connect(options(verify))) {
            await(() -> client.project().plan().isPresent());
            assertThrows(CorgiApiException.class, client.project()::listAgents);
            assertFalse(client.agent("invoice-reader").isAvailable());
            assertFalse(client.project().waitUntilReady(Duration.ofMillis(5)));
            assertTrue(client.project().registration().isEmpty());
        }
        assertEquals(List.of("/v1/handshake"), paths);
    }

    @Test void autoPostsOnceForUnassignedEvenWithoutResourceMisses() throws Exception {
        project.putArray("missing");
        try (var client = Corgi.connect(options())) {
            var p = client.project();
            await(() -> p.registration().isPresent() && client.scheduler.getActiveCount() == 0);
            assertEquals("pending_review", client.agent("invoice-reader").status().reason());
            assertEquals("rejected", client.agent("invoice-writer").status().reason());
            assertThrows(AgentUnavailableException.class, () -> client.agent("invoice-reader").send("blocked"));
            assertThrows(AgentUnavailableException.class, () -> client.agent("alias").streamMessage(SendMessageRequest.ofText("x")));
            p.refresh();
            await(() -> requests.size() >= 3 && client.scheduler.getActiveCount() == 0);
            assertEquals(3, requests.size());
            assertEquals(manifest.registration(Set.of()), requests.get(1));
        }
    }

    @Test void pendingAndRejectedAgentsAreNotResubmitted() throws Exception {
        project.putArray("missing");
        var agents = project.putArray("agents");
        for (String name : List.of("invoice-reviewer", "invoice-writer", "invoice-reader")) {
            String status = name.equals("invoice-reader") ? "rejected" : "pending_review";
            var agent = agents.addObject().put("name", name).put("enabled", false).put("online", "unknown")
                    .put("available", false).put("ready", false).put("registration", status)
                    .put("observedAt", "2026-01-01T00:00:00Z").put("onlineValidUntil", "2026-01-01T00:00:30Z")
                    .put("statusValidUntil", "2026-01-01T00:01:30Z");
            agent.putObject("error").put("code", status).put("message", "Unavailable").put("retryable", false)
                    .put("actionRequired", "admin").put("traceId", "tr1");
        }
        try (var client = Corgi.connect(options())) {
            await(() -> client.project().plan().isPresent() && client.scheduler.getActiveCount() == 0);
            var ordered = client.project().plan().orElseThrow().project().agents();
            assertEquals("invoice-reader", ordered.get(0).name());
            assertEquals("rejected", client.agent("invoice-reader").status().reason());
            assertEquals("pending_review", client.agent("invoice-reviewer").status().reason());
            assertEquals(List.of("/v1/handshake"), paths);
        }
    }

    @Test void autoAttachesMissingBodyOnlyWithMatchingGrant() throws Exception {
        try (var client = Corgi.connect(options())) {
            await(() -> client.project().registration().isPresent());
            assertEquals(manifest.registration(Set.of(manifest.resources().get(1))), requests.get(1));
        }
        ((ObjectNode) project.get("permissions")).putArray("actions").add("invoke");
        assertEquals("permission_denied", assertThrows(CorgiApiException.class,
                () -> Corgi.register(options())).getCode());
        assertEquals(3, requests.size());
    }

    @Test void unknownMissingAndWrongClientFailBeforeSubmission() {
        project.putArray("missing").add(mapper.valueToTree(new Manifest.ResourceIndex("skill", "erp.other",
                manifest.resources().get(0).contentHash())));
        assertEquals("hash_mismatch", assertThrows(CorgiApiException.class, () -> Corgi.register(options())).getCode());
        project.putArray("missing");
        project.put("accessClient", "ac_other");
        var exported = new ManifestInput.File(root.resolve("export.json"));
        var opts = options(new Corgi.Project(exported, MANIFEST, AUTO));
        assertEquals("access_client_mismatch", assertThrows(CorgiApiException.class, () -> Corgi.plan(opts)).getCode());
        assertEquals(Collections.nCopies(2, "/v1/handshake"), paths);
    }

    @Test void hybridRevalidatesExportAndRejectsConflictingVersion() throws Exception {
        project.putArray("missing");
        ((ObjectNode) project.get("permissions")).putArray("actions").add("discover").add("invoke");
        var agent = project.putArray("agents").addObject().put("name", "invoice-reviewer").put("bindingId", "bind_review")
                .put("bindingRevision", 7).put("enabled", true).put("online", "online").put("available", true)
                .put("ready", true).put("observedAt", "2026-01-01T00:00:00Z")
                .put("onlineValidUntil", "2026-01-01T00:00:30Z").put("statusValidUntil", "2026-01-01T00:01:30Z");
        var opts = options(new Corgi.Project(new ManifestInput.File(root.resolve("export.json")), HYBRID, AUTO));
        assertEquals(7, Corgi.plan(opts).projects().get(0).project().agents().get(0).bindingRevision());
        assertEquals("hybrid", requests.get(0).at("/projects/0/source").asText());
        assertEquals(id, requests.get(0).at("/projects/0/ref/id").asText());
        agent.put("bindingRevision", 8);
        assertEquals("version_conflict", assertThrows(CorgiApiException.class, () -> Corgi.plan(opts)).getCode());
    }

    @Test void retryPreservesBodyAndProblemMetadata() throws Exception {
        failures.set(2);
        Corgi.register(options());
        assertEquals(4, requests.size());
        assertEquals(Collections.nCopies(3, requests.get(1)), requests.subList(1, 4));
        failures.set(2);
        retryAfter = "7";
        ((ObjectNode) problem.get("error")).put("retryAfter", 8);
        var e = assertThrows(CorgiApiException.class, () -> Corgi.register(options().maxAttempts(1)));
        assertEquals("RateLimitError", e.getCategory());
        assertTrue(e.isRetryable());
        assertEquals("none", e.getActionRequired());
        assertEquals("tr1", e.getTraceId());
        assertEquals(List.of("busy"), e.getReasons());
        assertEquals(Duration.ofSeconds(8), e.getRetryAfter());
        assertEquals(6, requests.size());
    }

    @Test void interruptPlanAndCloseDuringRetryStopFurtherRequests() throws Exception {
        failPath = "/handshake";
        failures.set(5);
        retryAfter = "60";
        var interrupted = new CountDownLatch(1);
        Thread thread = new Thread(() -> {
            try { Corgi.plan(options()); }
            catch (InterruptedException e) { interrupted.countDown(); }
        });
        thread.start();
        try {
            await(() -> requests.size() == 1 && thread.getState() == Thread.State.TIMED_WAITING);
        } finally { thread.interrupt(); }
        assertTrue(interrupted.await(1, TimeUnit.SECONDS));
        var client = Corgi.connect(options());
        try { await(() -> requests.size() == 2); }
        finally { client.close(); }
        assertTrue(client.scheduler.awaitTermination(1, TimeUnit.SECONDS));
        assertEquals(2, requests.size());
    }
}
