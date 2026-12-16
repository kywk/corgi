package com.whippet.corgi.sdk;

import com.fasterxml.jackson.core.JsonParser;
import com.fasterxml.jackson.databind.*;
import com.whippet.corgi.sdk.PlanResult.*;
import com.whippet.corgi.sdk.RegistrationResult.Registration;
import java.io.IOException;
import java.net.URI;
import java.time.Duration;
import java.util.*;
import java.util.concurrent.TimeUnit;

final class RegistrationProtocol {
    private record Hello(String protocolVersion, Workspace workspace, ApiKey apiKey,
                         List<String> supported, List<String> negotiated,
                         List<ProjectResult> projects, List<Problem> errors) {}

    private final CorgiClient client;

    RegistrationProtocol(CorgiClient client) { this.client = client; }

    static CorgiApiException configuration(String message) {
        return new CorgiApiException(0, "invalid_configuration", message, null, false, null,
                null, "ConfigurationError", null);
    }

    private static CorgiApiException invalid(String code) {
        return new CorgiApiException(0, code, "Invalid handshake result", null, false, null,
                null, "HandshakeError", null);
    }

    static RegistrationResult run(Corgi.Options options, boolean write) throws InterruptedException {
        if (write && options.projects.stream().anyMatch(p -> p.registration() == Corgi.Registration.VERIFY_ONLY
                || p.manifest() == null || p.manifest().empty()))
            throw configuration("Registration requires nonempty manifests and auto mode");
        try (var client = new CorgiClient(options, false)) {
            var plans = new ArrayList<Handshake>();
            var registrations = new ArrayList<Registration>();
            for (var project : options.projects) {
                var plan = client.protocol.handshake(project, options.attempts).value();
                client.pin(plan);
                plans.add(plan);
            }
            if (write) {
                for (int i = 0; i < plans.size(); i++)
                    registrations.add(client.protocol.submit(options.projects.get(i), plans.get(i), options.attempts));
            }
            return new RegistrationResult(new PlanResult(plans), registrations);
        }
    }

    record Exchange<T>(T value, Heartbeat.Time time) {}

    Exchange<Handshake> handshake(Corgi.Project spec, int attempts) throws InterruptedException {
        return handshake(spec, attempts, null);
    }

    Exchange<Handshake> handshake(Corgi.Project spec, int attempts, SubprojectClient.Selector selector)
            throws InterruptedException {
        var project = spec.manifest() == null
                ? client.transport.objectMapper().createObjectNode().put("ref", spec.ref())
                    .put("manifestVersion", "1.0").put("source", "discover")
                : spec.manifest().handshakeProject(spec.source().name().toLowerCase(Locale.ROOT));
        if (selector != null) {
            project.remove("ref");
            project.putObject("subproject").put("parent", spec.ref()).put("externalProjectId", selector.external());
        }
        var body = Map.of("protocolVersion", "1.0", "projects", List.of(project),
                "capabilities", Map.of("required", List.of("agent_bindings"), "optional", List.of("incremental_sync")));
        var reply = post("/v1/handshake", body, Hello.class, attempts);
        var hello = reply.value();
        if (hello.projects() == null || hello.errors() == null
                || hello.projects().size() + hello.errors().size() != 1
                || hello.projects().contains(null) || hello.errors().contains(null))
            throw invalid("invalid_response");
        if (!"1.0".equals(hello.protocolVersion())) throw invalid("unsupported_version");
        if (hello.supported() == null || hello.negotiated() == null
                || hello.supported().contains(null) || hello.negotiated().contains(null)
                || !hello.negotiated().contains("agent_bindings") || !hello.supported().containsAll(hello.negotiated())
                || !List.of("agent_bindings", "incremental_sync").containsAll(hello.negotiated()))
            throw invalid("unsupported_capability");
        var p = hello.projects().get(0);
        if (hello.workspace() == null || hello.apiKey() == null || hello.workspace().id() == null
                || hello.workspace().name() == null || hello.apiKey().name() == null || p.name() == null
                || hello.workspace().id().isBlank() || p.index() != 0 || p.revision() < 1
                || p.id() == null || !p.id().startsWith("prj_") || p.permissions() == null
                || !p.permissions().access()
                || p.permissions().createSubproject() && !p.permissions().actions().contains("discover")
                || selector == null && !spec.ref().equals(spec.ref().startsWith("prj_") ? p.id() : p.slug())
                || project.path("ref").has("slug") && !project.at("/ref/slug").asText().equals(p.slug()))
            throw invalid("project_inaccessible");
        try {
            Corgi.validateRef(p.id());
            if (selector != null && !selector.parentId().equals(p.parentProjectId()))
                throw invalid("project_inaccessible");
            if (p.parentProjectId() != null) {
                Corgi.validateRef(p.parentProjectId());
                if (!p.parentProjectId().startsWith("prj_") || p.parentProjectId().equals(p.id())
                        || p.slug() != null || p.permissions().createSubproject()
                        || spec.source() != Corgi.Source.DISCOVER)
                    throw invalid("project_inaccessible");
            }
            if (p.slug() != null) {
                if (p.slug().startsWith("prj_")) throw invalid("project_inaccessible");
                Corgi.validateRef(p.slug());
            }
        } catch (IllegalArgumentException | CorgiApiException e) { throw invalid("project_inaccessible"); }
        if (p.accessClient() == null || !p.accessClient().matches("ac_[A-Za-z0-9_-]{1,125}")
                || project.has("accessClient") && !project.get("accessClient").asText().equals(p.accessClient()))
            throw invalid("access_client_mismatch");
        if (spec.source() != Corgi.Source.MANIFEST && !p.permissions().actions().contains("discover"))
            throw invalid("permission_denied");
        var resources = spec.manifest() == null ? List.of() : spec.manifest().resources();
        if (!resources.containsAll(p.missing()) || new HashSet<>(p.missing()).size() != p.missing().size())
            throw invalid("hash_mismatch");
        for (var resource : p.missing()) {
            String action = "skill".equals(resource.kind()) ? "registerSkill" : "registerHarness";
            if (!p.permissions().actions().contains(action)) throw invalid("permission_denied");
        }
        var agents = reconcile(project, p.agents(), spec.source());
        var result = new ProjectResult(0, p.id(), p.slug(), p.name(), p.parentProjectId(), p.accessClient(),
                p.permissions(), p.available(), p.revision(), agents, p.missing(), p.errors(), p.serverMinInterval());
        return new Exchange<>(new Handshake(spec.ref(), hello.workspace(), hello.apiKey(), hello.supported(), hello.negotiated(), result), reply.time());
    }

    static List<AgentStatus> reconcile(JsonNode request, List<AgentStatus> agents, Corgi.Source source) {
        var remaining = new LinkedHashMap<String, AgentStatus>();
        for (var agent : agents) {
            if (agent == null || agent.name() == null || !agent.name().matches("[a-z0-9]+(?:-[a-z0-9]+)*")
                    || remaining.put(agent.name(), agent) != null)
                throw invalid("version_conflict");
            if (agent.observedAt() == null || agent.onlineValidUntil() == null || agent.statusValidUntil() == null
                    || (agent.bindingId() == null) != (agent.bindingRevision() == null)
                    || agent.bindingId() != null && (!agent.bindingId().matches("bind_[A-Za-z0-9_-]{1,123}")
                    || agent.bindingRevision() < 1 || agent.bindingRevision() > 9007199254740991L)
                    || agent.enabled() && agent.bindingId() == null || agent.available() && !agent.enabled()
                    || agent.online() == null || !Set.of("online", "unknown", "offline").contains(agent.online())
                    || agent.available() && !"online".equals(agent.online()) && !agent.allowQueue()
                    || agent.ready() && (!agent.available() || !"online".equals(agent.online())))
                throw invalid("invalid_response");
        }
        var ordered = new ArrayList<AgentStatus>();
        for (var demand : request.path("agents")) {
            String name = demand.get("name").asText();
            var agent = remaining.remove(name);
            if (agent != null && agent.bindingId() != null && demand.has("bindingId")
                    && (!agent.bindingId().equals(demand.get("bindingId").asText())
                    || !Objects.equals(agent.bindingRevision(), demand.get("bindingRevision").asLong())))
                throw invalid("version_conflict");
            ordered.add(agent == null ? AgentStatus.unassigned(name) : agent);
        }
        if (source == Corgi.Source.MANIFEST && !remaining.isEmpty()) throw invalid("permission_denied");
        ordered.addAll(remaining.values());
        return ordered;
    }

    Registration submit(Corgi.Project spec, Handshake plan, int attempts) throws InterruptedException {
        var body = spec.manifest().registration(Set.copyOf(plan.project().missing()));
        var result = post("/v1/projects/" + plan.project().id() + "/registrations", body, Registration.class, attempts).value();
        if (result.registrationId() == null || !result.registrationId().matches("reg_[A-Za-z0-9_-]{1,124}"))
            throw invalid("invalid_response");
        return result;
    }

    private <T> Exchange<T> post(String path, Object body, Class<T> type, int attempts) throws InterruptedException {
        var bytes = client.transport.writeJson(body);
        if (bytes.length > 4 * 1024 * 1024) throw configuration("Request exceeds 4 MiB");
        var uri = URI.create(client.endpoint + path);
        Duration backoff = client.initial;
        for (int attempt = 1; ; attempt++) {
            if (Thread.interrupted()) throw new InterruptedException();
            client.checkControlKey();
            try {
                long start = client.ticker.getAsLong();
                var response = client.transport.check(uri, client.headers, bytes, client.timeout);
                var result = client.transport.objectMapper().readerFor(type)
                        .with(JsonParser.Feature.STRICT_DUPLICATE_DETECTION)
                        .with(DeserializationFeature.FAIL_ON_TRAILING_TOKENS)
                        .without(DeserializationFeature.ACCEPT_FLOAT_AS_INT)
                        .readValue(response.body());
                if (result == null) throw invalid("invalid_response");
                if (result instanceof Hello hello && hello.errors() != null && hello.errors().size() == 1
                        && hello.projects() != null && hello.projects().isEmpty()) {
                    var error = hello.errors().get(0);
                    if (error == null || error.code() == null || !Objects.equals(0, error.index())) throw invalid("invalid_response");
                    var delay = HttpTransport.parseRetryAfter(response);
                    if (error.retryAfter() != null && (delay == null || error.retryAfter() > delay.getSeconds()))
                        delay = Duration.ofSeconds(error.retryAfter());
                    boolean retry = error.retryable() && Set.of("rate_limited", "quota_exceeded", "transport_error")
                            .contains(error.code());
                    throw new CorgiApiException(200, error.code(), error.message(), delay, retry,
                            null, null, "HandshakeError", error);
                }
                var time = response.headers().firstValue("Date").isPresent()
                        ? Heartbeat.time(client, start, response)
                        : new Heartbeat.Time(start, client.ticker.getAsLong(), client.clock.instant());
                return new Exchange<>(type.cast(result), time);
            } catch (IOException e) {
                throw new CorgiApiException(0, "invalid_response", "Malformed response", null, false, null,
                        null, type == Hello.class ? "HandshakeError" : "RegistrationError", null);
            } catch (CorgiApiException e) {
                if (Thread.interrupted() || "interrupted".equals(e.getCode())) throw new InterruptedException();
                if (attempt >= attempts || !e.isRetryable() || e.getCause() instanceof java.util.concurrent.TimeoutException
                        || e.getCause() instanceof java.net.http.HttpTimeoutException)
                    throw new CorgiApiException(e.getStatusCode(), e.getCode(),
                            e.getProblem() == null ? "Control request failed" : e.getProblem().message(),
                            e.getRetryAfter(), e.isRetryable(), null, null,
                            type == Hello.class ? "HandshakeError" : "RegistrationError", e.getProblem());
                var delay = e.getRetryAfter();
                if (delay == null || delay.compareTo(backoff) < 0) delay = backoff;
                TimeUnit.SECONDS.sleep(delay.getSeconds());
                TimeUnit.NANOSECONDS.sleep(delay.getNano());
                backoff = backoff.compareTo(client.maximum.dividedBy(2)) >= 0
                        ? client.maximum : backoff.multipliedBy(2);
            }
        }
    }
}
