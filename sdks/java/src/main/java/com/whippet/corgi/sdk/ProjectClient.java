package com.whippet.corgi.sdk;

import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.time.*;
import java.util.*;
import java.util.concurrent.*;
import com.whippet.corgi.sdk.PlanResult.*;
import com.whippet.corgi.sdk.RegistrationResult.Registration;
import static com.whippet.corgi.sdk.Status.Connection.*;

/** Project-local handshake and registration state, guarded by the owning client. */
public final class ProjectClient {
    final CorgiClient client;
    private Corgi.Project spec;
    private final SubprojectClient.Selector selector;
    int leases;
    boolean explicit;
    private final Set<String> required = new LinkedHashSet<>();
    private final Map<String, Evidence> desired = new LinkedHashMap<>(), retained = new LinkedHashMap<>();
    private final Map<String, Status> observed = new HashMap<>();
    private final Map<String, Long> targets = new LinkedHashMap<>();
    private CompletableFuture<Void> refresh;
    private boolean handshake = true;
    private String tag;
    private long disconnect, expires, minimum, earliest = Long.MIN_VALUE;
    private int failures, rotation;
    private long revision = -1;
    private long detailRevision = -1;
    private boolean bindingsInvalidated;
    private boolean enabled;
    private final Map<String, NativeMessage.Pin> tasks = recentPins();
    private final Map<String, String> messages = recentPins();
    private record Version(String id, long revision) {
        Version(NativeMessage.Binding binding) { this(binding.id(), binding.revision()); }
    }
    private final Map<Version, String> rejected = new HashMap<>();
    private ProjectClient delegate;
    private Handshake plan;
    private Registration registration;
    private CorgiApiException failure;
    private boolean running;
    private long generation;
    private ScheduledFuture<?> check, expiry;
    private String reason = "not_ready";
    String id;
    Status.Connection state = INITIALIZING;

    // Long-running clients retain only recent identifiers, never input or output.
    private static <T> Map<String, T> recentPins() {
        return new LinkedHashMap<>(16, 0.75f, true) {
            @Override protected boolean removeEldestEntry(Map.Entry<String, T> eldest) {
                return size() > 10_000;
            }
        };
    }

    ProjectClient(CorgiClient client, Corgi.Project spec) {
        this(client, spec, null);
    }

    ProjectClient(CorgiClient client, Corgi.Project spec, SubprojectClient.Selector selector) {
        this.selector = selector;
        this.client = client;
        configure(spec);
    }

    private void configure(Corgi.Project spec) {
        this.spec = spec;
        required.clear();
        targets.clear();
        if (spec.manifest() != null) {
            for (var agent : spec.manifest().document().path("agents")) {
                String name = agent.get("name").asText();
                targets.put(name, agent.has("bindingRevision") ? agent.get("bindingRevision").asLong() : null);
                if (agent.path("required").asBoolean(true)) required.add(name);
            }
        }
    }

    boolean matchesScope(ProjectClient other, ProjectResult result) {
        return (other.plan == null || Objects.equals(other.plan.project().parentProjectId(), result.parentProjectId()))
                && (selector == null || other.selector == null || selector.equals(other.selector));
    }

    boolean canMerge(ProjectClient other) {
        return spec.source() == Corgi.Source.DISCOVER && other.spec.source() == Corgi.Source.DISCOVER;
    }

    void mergeInto(ProjectClient other) {
        other.leases += leases;
        other.explicit |= explicit;
        var pending = refresh;
        refresh = null;
        cancel();
        if (pending != null) pending.complete(null);
        delegate = other;
        client.notifyAll();
    }

    ProjectClient root() { return delegate == null ? this : delegate.root(); }

    public String id() {
        synchronized (client) { return root().id; }
    }

    public Optional<Handshake> plan() {
        synchronized (client) { client.expireKey(); return Optional.ofNullable(root().plan); }
    }

    public Optional<Registration> registration() {
        synchronized (client) { client.expireKey(); return Optional.ofNullable(root().registration); }
    }

    public Optional<CorgiApiException> lastError() {
        synchronized (client) { return Optional.ofNullable(root().failure); }
    }

    public AgentClient agent(String name) {
        if (name == null || !name.matches("[a-z0-9]+(?:-[a-z0-9]+)*"))
            throw RegistrationProtocol.configuration("Invalid agent name");
        return new AgentClient(this, name);
    }

    String path() {
        require();
        return "/v1/projects/" + id();
    }

    public ProjectInfo info() { return client.get(this, path(), ProjectInfo.class); }
    public AgentListPage listAgents() { return listAgents(null); }
    public AgentListPage listAgents(String cursor) {
        synchronized (client) {
            require();
            if (!root().plan.project().permissions().actions().contains("discover"))
                throw new CorgiApiException(403, "permission_denied", "Discovery not granted", null, false, null);
        }
        return client.get(this, path() + "/agents" + CorgiClient.cursorQuery(cursor), AgentListPage.class);
    }

    public Subproject createSubproject(String externalProjectId, String name) {
        return createSubproject(externalProjectId, name, UUID.randomUUID().toString());
    }

    public Subproject createSubproject(String externalProjectId, String name, String idempotencyKey) {
        validateExternalId(externalProjectId);
        if (name == null || name.indexOf(0) >= 0 || name.matches("(?U)\\s*")
                || name.getBytes(StandardCharsets.UTF_8).length > 256)
            throw RegistrationProtocol.configuration("Invalid subproject name");
        if (idempotencyKey == null || !idempotencyKey.matches("[!-~]+"))
            throw RegistrationProtocol.configuration("Invalid Idempotency-Key");
        var body = client.transport.writeJson(Map.of("externalProjectId", externalProjectId, "name", name));
        var result = subprojectRequest("POST", "", externalProjectId, idempotencyKey, body, Subproject.class);
        checkChild(result.id(), result.parentProjectId(), result.externalProjectId(), externalProjectId);
        return result;
    }

    public Subproject.Page listSubprojects() {
        return listSubprojects(null, null, null, null);
    }

    public Subproject.Page listSubprojects(String externalProjectId, Subproject.Status status,
                                           Integer limit, String cursor) {
        var query = new StringJoiner("&", "?", "").setEmptyValue("");
        if (externalProjectId != null) {
            validateExternalId(externalProjectId);
            query.add("externalProjectId=" + UrlGuard.encodeQueryParam(externalProjectId));
        }
        if (status != null) query.add("status=" + status);
        if (limit != null) {
            if (limit < 1 || limit > 100) throw RegistrationProtocol.configuration("Invalid page limit");
            query.add("limit=" + limit);
        }
        if (cursor != null) {
            if (cursor.isEmpty()) throw RegistrationProtocol.configuration("Empty cursor");
            query.add("cursor=" + UrlGuard.encodeQueryParam(cursor));
        }
        var page = subprojectRequest("GET", query.toString(), externalProjectId, null, null, Subproject.Page.class);
        for (var item : page.subprojects())
            checkSummary(item, externalProjectId);
        return page;
    }

    /** Ordered status rows, including duplicates and per-item visibility errors. */
    public List<Subproject.StatusResult> subprojectStatuses(List<String> externalProjectIds) {
        if (externalProjectIds == null || externalProjectIds.isEmpty() || externalProjectIds.size() > 100)
            throw RegistrationProtocol.configuration("Expected 1 to 100 external IDs");
        externalProjectIds.forEach(ProjectClient::validateExternalId);
        var ids = List.copyOf(externalProjectIds);
        var body = client.transport.writeJson(Map.of("externalProjectIds", ids));
        var rows = subprojectRequest("POST", "/status-query", null, null, body, Subproject.StatusResponse.class).results();
        if (rows == null || rows.size() != ids.size()) throw invalidChild();
        for (int i = 0; i < rows.size(); i++) {
            var row = rows.get(i);
            if (row == null || !Objects.equals(row.index(), i) || (row.error() == null) == (row.subproject() == null))
                throw invalidChild();
            var item = row.subproject();
            if (item != null) {
                checkSummary(item, ids.get(i));
            } else if ("project_inaccessible".equals(row.error().code())) {
                client.invalidateChild(id(), ids.get(i), null, row.error().code());
            }
        }
        return List.copyOf(rows);
    }

    private void checkSummary(Subproject item, String external) {
        checkChild(item.id(), item.parentProjectId(), item.externalProjectId(), external);
        if (item.revision() < 1 || item.status() == null || item.permissions() == null
                || !item.permissions().access() || item.permissions().createSubproject()) throw invalidChild();
        if (item.status() == Subproject.Status.ARCHIVED)
            client.invalidateChild(id(), item.externalProjectId(), item.id(), "invalid_state");
    }

    public Subproject renameSubproject(String childId, String name, long revision) {
        if (name == null || name.isBlank() || name.indexOf(0) >= 0 || name.getBytes(StandardCharsets.UTF_8).length > 256)
            throw RegistrationProtocol.configuration("Invalid subproject name");
        return mutateChild(childId, "PATCH", "", "name", name, revision);
    }

    public Subproject archiveSubproject(String childId, String reason, long revision) {
        if (reason == null || reason.isBlank()) throw RegistrationProtocol.configuration("Reason required");
        return mutateChild(childId, "POST", "/archive", "reason", reason, revision);
    }

    private Subproject mutateChild(String childId, String method, String suffix, String field, String value, long revision) {
        Corgi.validateRef(childId);
        if (!childId.startsWith("prj_") || revision < 1)
            throw RegistrationProtocol.configuration("Expected child ID and revision");
        var body = client.transport.writeJson(Map.of(field, value, "revision", revision));
        var item = subprojectRequest(method, "/" + childId + suffix, null, null, body, Subproject.class);
        if (!childId.equals(item.id()) || !suffix.isEmpty() && item.status() != Subproject.Status.ARCHIVED)
            throw invalidChild();
        checkSummary(item, null);
        return item;
    }

    /** A lazy, independently closeable reference. No network traffic until first use. */
    public SubprojectClient openSubproject(String externalProjectId) {
        validateExternalId(externalProjectId);
        return new SubprojectClient(this, externalProjectId);
    }

    ProjectClient acquire(String external) {
        requireSubprojectAccess(false);
        var parent = root();
        var spec = new Corgi.Project(parent.spec.ref()).withProfile(parent.spec.profile())
                .withDispatch(parent.spec.dispatch());
        return client.acquire(new SubprojectClient.Selector(parent.id, external), spec);
    }

    public Optional<Subproject> subproject(String externalProjectId) {
        validateExternalId(externalProjectId);
        var items = listSubprojects(externalProjectId, null, null, null).subprojects();
        if (items.size() > 1) throw invalidChild();
        return items.stream().findFirst();
    }

    public Subproject.Detail getSubproject(String childId) {
        Corgi.validateRef(childId);
        if (!childId.startsWith("prj_")) throw RegistrationProtocol.configuration("Expected child project ID");
        return readDetail(childId, null);
    }

    Subproject.Detail readDetail(String childId, String external) {
        var detail = subprojectRequest("GET", "/" + childId, external, null, null, Subproject.Detail.class);
        checkChild(detail.id(), detail.parentProjectId(), detail.externalProjectId(), null);
        if (!childId.equals(detail.id())) throw invalidChild();
        if (external == null && detail.status() == Subproject.Status.ARCHIVED)
            client.invalidateChild(id(), detail.externalProjectId(), childId, "invalid_state");
        return detail;
    }

    // Detail and availability revisions are separate counters.
    boolean checkDetail(Subproject.Detail detail, String external, long availabilityRevision) {
        require();
        if (!external.equals(detail.externalProjectId()) || detail.permissions() == null
                || !detail.permissions().access() || detail.permissions().createSubproject())
            throw new CorgiApiException(403, "project_inaccessible", "Unexpected child", null, false, null);
        if (detail.revision() < 1 || detail.revision() < detailRevision || availabilityRevision != revision)
            throw invalidChild();
        detailRevision = detail.revision();
        if (detail.status() == Subproject.Status.ARCHIVED) {
            stop(UNAUTHORIZED, "invalid_state");
            return false;
        }
        // Ownership may change between availability and detail. Never authorize from detail.
        if (detail.agents().size() == desired.size() && detail.agents().stream().allMatch(a -> {
            var current = desired.get(a.name());
            return current != null && Objects.equals(current.agent().bindingId(), a.bindingId())
                    && Objects.equals(current.agent().bindingRevision(), a.bindingRevision());
        })) return false;
        bindingsInvalidated = true;
        tag = null;
        enabled = false;
        reason = detail.configured() == 0 ? "agent_not_configured" : "snapshot_expired";
        desired.clear();
        tasks.clear();
        var empty = new Heartbeat.Snapshot(id, plan.project().accessClient(), false, revision, List.of(), null);
        plan = new Handshake(plan.ref(), plan.workspace(), plan.apiKey(), plan.supported(), plan.negotiated(),
                Heartbeat.projectWithAgents(plan.project(), empty, List.of()));
        changed();
        return detail.available() > 0;
    }

    private static void validateExternalId(String value) {
        if (value == null || !value.matches("[A-Za-z0-9_.-]{1,128}"))
            throw RegistrationProtocol.configuration("Invalid external project ID");
    }

    private static CorgiApiException invalidChild() {
        return new CorgiApiException(0, "invalid_response", "Unexpected subproject", null, false, null);
    }

    private void checkChild(String child, String parent, String external, String expected) {
        try {
            Corgi.validateRef(child);
            validateExternalId(external);
        } catch (CorgiApiException e) {
            throw invalidChild();
        }
        if (!child.startsWith("prj_") || child.equals(parent) || !Objects.equals(id(), parent)
                || expected != null && !expected.equals(external)) throw invalidChild();
    }

    private void requireSubprojectAccess(boolean create) {
        synchronized (client) {
            client.checkControlKey();
            require();
            if (root().plan.project().parentProjectId() != null)
                throw RegistrationProtocol.configuration("Nested subprojects are not supported");
            var permissions = root().plan.project().permissions();
            if (!permissions.actions().contains("discover") || create && !permissions.createSubproject())
                throw new CorgiApiException(403, "forbidden", "Subproject operation not granted", null, false, null);
        }
    }

    private <T> T subprojectRequest(String method, String suffix, String external, String key, byte[] body, Class<T> type) {
        boolean create = key != null;
        try {
            requireSubprojectAccess(create);
            var uri = URI.create(client.endpoint + path() + "/subprojects" + suffix);
            var headers = new HashMap<>(client.headers);
            if (create) headers.put("Idempotency-Key", key);
            var response = client.transport.sendBytes(method, uri, headers, body,
                    client.timeout, create || body == null, () -> requireSubprojectAccess(create));
            if (response.statusCode() != 200 && !(create && response.statusCode() == 201)) throw invalidChild();
            requireSubprojectAccess(create);
            T value = client.transport.readJson(response.body(), type);
            if (value == null) throw invalidChild();
            return value;
        } catch (CorgiApiException e) {
            // A denied child must not invalidate the parent or its siblings.
            if (e.getStatusCode() == 401) client.invalidate("invalid_key");
            if (external == null && e.getStatusCode() == 404 && suffix.startsWith("/prj_"))
                client.invalidateChild(id(), null, suffix.split("/")[1], "project_inaccessible");
            throw new SubprojectException(e, external, key);
        }
    }

    public Status status() { return status(null); }
    public boolean isAvailable() { return status().available(); }
    public boolean isReady() { return status().ready(); }

    Status status(String name) {
        synchronized (client) {
            client.expireKey();
            var p = root();
            p.changed(false);
            return name == null ? p.observed.get(null) : p.current(name, "invoke");
        }
    }

    Capabilities capabilities(String name) {
        synchronized (client) {
            var status = status(name);
            var active = root().active(name);
            return new Capabilities(active != null && status.enabled() ? active.agent().capabilities() : List.of());
        }
    }

    public AutoCloseable subscribe(java.util.function.Consumer<StatusEvent> callback) {
        Objects.requireNonNull(callback);
        return client.subscribe(event -> {
            synchronized (client) {
                var project = root();
                if (!event.projectId().equals(project.id) && !event.projectId().equals(project.spec.ref())) return;
            }
            callback.accept(event);
        });
    }

    public boolean waitUntilReady(Duration timeout) throws InterruptedException { return await(null, timeout, true); }
    public boolean waitUntilAvailable(Duration timeout) throws InterruptedException { return await(null, timeout, false); }

    boolean await(String name, Duration timeout, boolean ready) throws InterruptedException {
        return client.await(this, name, timeout, ready);
    }

    boolean cannotWait(Status status) {
        var p = root();
        if (p.terminal() || p.failure != null && !p.failure.isRetryable()) return true;
        if (status.name() == null)
            return status.items().stream().anyMatch(s -> p.required.contains(s.name()) && !s.available() && p.cannotWait(s));
        return status.reason() != null && Set.of("binding_conflict", "version_mismatch", "rejected", "revoked", "retired", "permission_denied",
                "resource_revoked", "version_conflict", "changes_requested").contains(status.reason());
    }

    void require() {
        synchronized (client) {
            Status project = status();
            if (root().plan == null) throw new ProjectUnavailableException(project);
        }
    }

    NativeMessage prepare(String name, SendMessageRequest request) {
        synchronized (client) {
            var p = root();
            var msg = request.getMessage();
            boolean resume = msg.getTaskId() != null;
            var active = p.activeBinding(name, resume);
            var binding = active;
            if (resume) {
                var pin = p.tasks.get(msg.getTaskId());
                if (pin == null || !pin.binding().name().equals(name) || !pin.context().equals(msg.getContextId())
                        || p.isChild() && !pin.binding().equals(active))
                    throw new CorgiApiException(0, "version_mismatch", "Unknown task or mismatched context", null, false, null);
                binding = pin.binding();
                if (p.rejected.containsKey(new Version(binding)))
                    throw new CorgiApiException(0, p.rejected.get(new Version(binding)), "Binding unavailable", null, false, null);
            }
            var call = new NativeMessage(p, binding, active, request);
            if (msg.getMessageId() != null) {
                var digest = call.digest();
                var previous = p.messages.putIfAbsent(msg.getMessageId(), digest);
                if (previous != null && !previous.equals(digest))
                    throw new CorgiApiException(0, "version_mismatch", "Message content or binding changed", null, false, null);
            }
            return call;
        }
    }

    private NativeMessage.Binding activeBinding(String name, boolean resume) {
        var project = status();
        var evidence = active(name);
        if (isChild() && evidence != null && "agent_not_configured".equals(evidence.agent().reason()))
            throw new CorgiApiException(0, "agent_not_configured", "Agent not configured",
                    null, false, null, null, null, evidence.agent().error());
        if (plan == null || projectReason(now()) != null) throw new ProjectUnavailableException(project);
        var status = current(name, resume ? "resume" : "invoke");
        if (!status.available()) throw new AgentUnavailableException(status);
        return active(name).binding();
    }

    // A continuation can already be pinned to an older task version when the call starts.
    void awaitRetry(NativeMessage.Binding binding, NativeMessage.Binding active, boolean resume, Duration delay) {
        long start = System.nanoTime();
        synchronized (client) {
            while (true) {
                if (Thread.currentThread().isInterrupted())
                    throw new CorgiApiException(0, "interrupted", "Retry interrupted", null, false, null);
                if (!active.equals(activeBinding(binding.name(), resume)))
                    throw new CorgiApiException(0, "version_mismatch", "Binding changed during retry", null, false, null);
                if (rejected.containsKey(new Version(binding)))
                    throw new CorgiApiException(0, rejected.get(new Version(binding)), "Binding unavailable", null, false, null);
                var remaining = delay.minusNanos(System.nanoTime() - start);
                if (remaining.isNegative() || remaining.isZero()) return;
                try {
                    TimeUnit.NANOSECONDS.timedWait(client, TimeUnit.NANOSECONDS.convert(remaining));
                } catch (InterruptedException e) {
                    Thread.currentThread().interrupt();
                    throw new CorgiApiException(0, "interrupted", "Retry interrupted", null, false, null, e);
                }
            }
        }
    }

    void remember(String task, NativeMessage.Pin pin) {
        synchronized (client) {
            require();
            var previous = tasks.putIfAbsent(task, pin);
            if (previous != null && !previous.equals(pin))
                throw new CorgiApiException(0, "invalid_response", "Task identity changed", null, false, null);
        }
    }

    private boolean needsSubmission(Handshake hello) {
        if (spec.manifest() == null || spec.registration() == Corgi.Registration.VERIFY_ONLY)
            return false;
        var p = hello.project();
        var actions = p.permissions().actions();
        if (!p.missing().isEmpty()) return true;
        if (actions.contains("requestAgent")) {
            for (var demand : spec.manifest().document().path("agents")) {
                if (demand.has("bindingId")) continue;
                for (var agent : p.agents()) {
                    if (agent.name().equals(demand.get("name").asText()) && agent.bindingId() == null
                            && agent.registration() == null && (agent.reason() == null || "unassigned".equals(agent.reason()))
                            && (agent.error() == null
                            || "unassigned".equals(agent.error().code()))) return true;
                }
            }
        }
        return false;
    }

    void reject(NativeMessage.Binding binding, CorgiApiException error) {
        synchronized (client) {
            if ("AuthenticationError".equals(error.getCategory())) client.invalidate("invalid_key");
            else if (!root().terminal() && Set.of("project_inaccessible", "access_client_mismatch", "project_suspended").contains(error.getCode()))
                root().stop(UNAUTHORIZED, error.getCode());
            else if (binding != null && !terminal() && Set.of("agent_not_configured", "version_mismatch", "resource_revoked",
                    "binding_disabled", "binding_conflict", "version_conflict", "permission_denied", "evidence_expired").contains(error.getCode())) {
                rejected.put(new Version(binding), error.getCode());
                tag = null;
                if (!running && active(binding.name()) != null && binding.equals(active(binding.name()).binding()))
                    schedule(0);
                changed();
            }
        }
    }

    boolean isChild() { return selector != null || plan != null && plan.project().parentProjectId() != null; }

    private boolean terminal() { return state == CLOSED || state == UNAUTHORIZED; }
    boolean unstarted() { return check == null; }
    private long now() { return client.ticker.getAsLong(); }
    private Evidence active(String name) { return retained.getOrDefault(name, desired.get(name)); }

    private String projectReason(long now) {
        if (plan == null || !enabled) return reason;
        return now >= expires ? "snapshot_expired" : null;
    }

    private Status current(String name, String action) {
        long now = now();
        var evidence = active(name);
        var a = evidence == null ? AgentStatus.unassigned(name) : evidence.agent();
        var next = desired.get(name);
        boolean holding = retained.containsKey(name);
        var target = next == null ? null : next.agent();
        String progress = target == null ? null : target.registration();
        Long wanted = targets.get(name);
        if (target != null) {
            if (target.desiredRevision() != null) wanted = target.desiredRevision();
            else if (target.bindingRevision() != null) wanted = target.bindingRevision();
        }
        var problem = a.error();
        if (registration != null && progress == null && (target == null || !target.enabled())) {
            for (var item : registration.items()) {
                if ("agent".equals(item.kind()) && name.equals(item.name())) {
                    progress = item.status();
                    if (item.bindingRevision() != null) wanted = item.bindingRevision();
                    if (!holding) problem = item.error();
                    break;
                }
            }
        }
        String why = projectReason(now);
        boolean valid = why == null && evidence != null && now < evidence.validUntil();
        String denial = a.bindingId() == null ? null : rejected.get(new Version(evidence.binding()));
        if (why == null && denial != null) why = denial;
        if (why == null && !holding && progress != null && !"enabled".equals(progress))
            why = problem != null && !"unassigned".equals(problem.code()) ? problem.code() : progress;
        if (why == null && problem != null) why = problem.code();
        if (why == null && !valid) why = "snapshot_expired";
        if (why == null && !plan.project().permissions().actions().contains(action)) why = "permission_denied";
        if (why == null && !a.available()) why = a.reason() == null ? "agent_unavailable" : a.reason();
        String online = valid && denial == null && now < evidence.onlineUntil() ? a.online() : "unknown";
        boolean live = "online".equals(online);
        if (why == null && !live && !(a.allowQueue() && spec.dispatch() == Corgi.Dispatch.ALLOW_QUEUE))
            why = "offline".equals(online) ? "agent_offline" : "online_unknown";
        boolean available = why == null && a.enabled();
        Long active = a.activeRevision() != null ? a.activeRevision() : a.enabled() ? a.bindingRevision() : null;
        return new Status(state, id, name, revision, required.contains(name), valid && a.enabled() && denial == null, online,
                available, available && live && a.ready(), why == null ? a.reason() : why,
                a.bindingId(), a.bindingRevision(), progress, active, wanted,
                holding || a.pendingApproval() || progress != null && Set.of("submitted", "pending_review",
                        "reviewing", "testing", "approved").contains(progress),
                a.observedAt(), a.lastOnlineAt(), a.onlineValidUntil(), a.statusValidUntil(), problem, List.of());
    }

    private void emit(String type, Status before, Status after) {
        if (selector != null && id == null) return; // Never attribute child events to the parent ref.
        client.publish(new StatusEvent(type, id == null ? spec.ref() : id, after.name(), before, after, client.clock.instant()));
    }

    private void observe(Status next) {
        var old = observed.put(next.name(), next);
        if (next.name() == null) {
            if (old == null || old.connection() != next.connection()) emit("connectionChanged", old, next);
            if (!next.sameState(old)) emit("projectStatusChanged", old, next);
            return;
        }
        if (!next.sameRegistration(old) && (old != null || next.registration() != null)) emit("registrationChanged", old, next);
        if (!next.sameBinding(old) && (old != null || next.bindingId() != null)) emit("bindingChanged", old, next);
        if (!next.sameState(old)) {
            emit("agentStatusChanged", old, next);
            if ((old == null || !old.online().equals(next.online())) && !"unknown".equals(next.online()))
                emit(next.online(), old, next);
            if (old == null ? next.available() : next.available() != old.available())
                emit(next.available() ? "available" : "unavailable", old, next);
        }
    }

    private void changed() { changed(true); }

    private void changed(boolean signal) {
        long now = now();
        if (plan != null && now >= disconnect && !terminal() && state != INITIALIZING) state = DISCONNECTED;
        var names = new LinkedHashSet<>(targets.keySet());
        names.addAll(desired.keySet());
        var items = names.stream().map(n -> current(n, "invoke")).toList();
        String why = handshake && plan != null && !terminal() ? "not_ready" : projectReason(now);
        observe(Status.group(state, id, revision, why == null, why, items, required));
        items.forEach(this::observe);
        for (var name : new ArrayList<>(observed.keySet())) {
            if (name != null && !names.contains(name)) {
                observe(current(name, "invoke"));
                observed.remove(name);
            }
        }
        if (signal) client.notifyAll();
    }

    private void armExpiry() {
        if (expiry != null) expiry.cancel(false);
        long now = now();
        long next = Long.MAX_VALUE;
        if (disconnect > now) next = disconnect;
        if (expires > now) next = Math.min(next, expires);
        for (var name : observed.keySet()) {
            var e = active(name);
            if (e == null) continue;
            if (e.onlineUntil() > now) next = Math.min(next, e.onlineUntil());
            if (e.validUntil() > now) next = Math.min(next, e.validUntil());
        }
        if (next == Long.MAX_VALUE) return;
        expiry = client.scheduler.schedule(() -> {
            synchronized (client) {
                client.expireKey();
                if (terminal() || delegate != null) return;
                changed();
                armExpiry();
            }
        }, next - now, TimeUnit.NANOSECONDS);
    }

    public Diff reloadManifest(ManifestInput input) { return reloadManifest(input, ReloadMode.WHEN_APPROVED); }

    public Diff reloadManifest(ManifestInput input, ReloadMode mode) {
        var manifest = Corgi.validate(input);
        synchronized (client) {
            client.checkKey();
            return root().reload(manifest, Objects.requireNonNull(mode));
        }
    }

    private static Map<String, String> hashes(Manifest manifest) {
        var hashes = new LinkedHashMap<String, String>();
        if (manifest != null) for (var item : manifest.handshakeProject("manifest").path("agents"))
            hashes.put(item.path("name").asText(), item.path("requirementHash").asText());
        return hashes;
    }

    private Diff reload(Manifest manifest, ReloadMode mode) {
        if (isChild())
            throw RegistrationProtocol.configuration("Subprojects are discover-only");
        var doc = manifest.document();
        if (!spec.ref().equals(manifest.ref()) && !manifest.ref().equals(id)
                && (plan == null || !manifest.ref().equals(plan.project().slug()))
                || plan != null && (doc.has("accessClient") && !doc.path("accessClient").asText().equals(plan.project().accessClient())
                || doc.path("project").has("slug") && !doc.at("/project/slug").asText().equals(plan.project().slug())))
            throw RegistrationProtocol.configuration("Reload changed project or access client");
        var prior = spec.manifest();
        var before = hashes(prior);
        var after = hashes(manifest);
        var diff = new Diff(prior == null ? null : prior.manifestHash(), manifest.manifestHash(),
                after.keySet().stream().filter(n -> !before.containsKey(n)).toList(),
                after.keySet().stream().filter(n -> before.containsKey(n) && (!before.get(n).equals(after.get(n))
                        || !prior.resources().equals(manifest.resources()))).toList(),
                before.keySet().stream().filter(n -> !after.containsKey(n)).toList());
        var replacement = new Corgi.Project(manifest.ref(), manifest,
                spec.source() == Corgi.Source.HYBRID ? spec.source() : Corgi.Source.MANIFEST,
                spec.registration(), spec.profile(), spec.dispatch());
        var keep = new LinkedHashMap<String, Evidence>();
        if (mode == ReloadMode.WHEN_APPROVED) for (var name : after.keySet()) {
            var old = active(name);
            if (old != null && old.manifest() != null && old.approved() && now() < old.validUntil()
                    && !rejected.containsKey(new Version(old.binding()))) keep.put(name, old);
        }
        cancel();
        retained.clear();
        retained.putAll(keep);
        desired.clear();
        configure(replacement);
        registration = null;
        start();
        return diff;
    }

    void start() {
        state = INITIALIZING;
        if (plan == null) reason = "not_ready";
        failure = null;
        handshake = true;
        rotation = failures = 0;
        tag = null;
        changed();
        armExpiry();
        schedule(0);
    }

    public void refresh() throws InterruptedException {
        CompletableFuture<Void> pending;
        synchronized (client) { pending = requestRefresh(); }
        CorgiClient.awaitRefresh(pending);
    }

    CompletableFuture<Void> requestRefresh() {
        if (delegate != null) return root().requestRefresh();
        if (terminal()) return CompletableFuture.failedFuture(failure == null
                ? new ProjectUnavailableException(status()) : failure);
        if (refresh == null) {
            refresh = new CompletableFuture<>();
            if (!running) schedule(0);
        }
        return refresh;
    }

    private void schedule(long delayMillis) {
        if (check != null) check.cancel(false);
        long seq = ++generation;
        long delay = Math.max(TimeUnit.MILLISECONDS.toNanos(delayMillis),
                earliest == Long.MIN_VALUE ? 0 : earliest - now());
        check = client.scheduler.schedule(() -> poll(seq), delay, TimeUnit.NANOSECONDS);
    }

    private void cancel() {
        generation++;
        if (check != null) check.cancel(true);
        if (expiry != null) expiry.cancel(false);
        running = false;
        if (refresh != null) refresh.cancel(false);
        refresh = null;
    }

    void stop(Status.Connection next, String why) {
        if (refresh != null && next == UNAUTHORIZED)
            refresh.completeExceptionally(failure != null ? failure :
                    new CorgiApiException(401, why, "Authorization lost", null, false, null));
        cancel();
        state = next;
        reason = why;
        plan = null;
        tag = null;
        desired.clear();
        retained.clear();
        tasks.clear();
        messages.clear();
        rejected.clear();
        registration = null;
        changed();
    }

    // Alternate desired and retained manifests. Each tick issues just one request.
    private Corgi.Project nextProjection() {
        if (retained.isEmpty() || rotation++ % 2 == 0) return spec;
        var manifests = retained.values().stream().map(Evidence::manifest).distinct().toList();
        var old = manifests.get((rotation / 2 - 1) % manifests.size());
        return new Corgi.Project(old, Corgi.Source.MANIFEST, Corgi.Registration.VERIFY_ONLY);
    }

    private void accept(Corgi.Project projection, ProjectResult p, Heartbeat.Time time) {
        if (p.revision() < revision || bindingsInvalidated && p.revision() == revision
                || p.serverMinInterval() != null && p.serverMinInterval() < 0)
            throw Heartbeat.invalid();
        boolean old = projection != spec;
        var updates = new LinkedHashMap<String, Evidence>();
        for (var a : p.agents()) {
            var prev = (old ? retained : desired).get(a.name());
            if (old && (prev == null || prev.manifest() != projection.manifest())) continue;
            if (prev != null && p.revision() == revision && a.observedAt() != null
                    && prev.agent().observedAt() != null && a.observedAt().isBefore(prev.agent().observedAt()))
                throw Heartbeat.invalid();
            var e = Evidence.from(a, projection.manifest(), time, prev);
            updates.put(a.name(), e);
        }
        for (var e : updates.values()) {
            if (e.binding() == null) continue;
            var version = new Version(e.binding());
            if (e.agent().error() != null && "resource_revoked".equals(e.agent().error().code()))
                rejected.put(version, "resource_revoked");
            if (e.approved() && e.agent().available() && Set.of("permission_denied", "binding_disabled",
                    "evidence_expired").contains(rejected.getOrDefault(version, ""))) rejected.remove(version);
        }
        if (old) {
            updates.forEach((name, e) -> {
                if (!retained.get(name).sameVersion(e) || !e.approved()) retained.remove(name);
                else retained.put(name, e);
            });
        } else {
            desired.clear();
            desired.putAll(updates);
            desired.forEach((name, e) -> {
                var previous = retained.get(name);
                if (previous != null && e.replaces(previous)) retained.remove(name);
            });
        }
        enabled = p.available();
        if (!enabled) retained.clear();
        bindingsInvalidated = false;
        revision = p.revision();
        reason = enabled ? null : "project_unavailable";
        minimum = TimeUnit.SECONDS.toMillis(Objects.requireNonNullElse(p.serverMinInterval(), 0L));
        expires = time.start() + TimeUnit.SECONDS.toNanos(90);
    }

    private boolean fresh() {
        long now = now();
        return now < expires && desired.values().stream().allMatch(e -> now < e.validUntil() && now < e.onlineUntil());
    }

    private static long after(long start, long delay) {
        return start > Long.MAX_VALUE - delay ? Long.MAX_VALUE : start + delay;
    }

    private void success(Heartbeat.Time time) {
        state = CONNECTED;
        failures = 0;
        failure = null;
        disconnect = after(time.end(), TimeUnit.MILLISECONDS.toNanos(Heartbeat.connectionMillis(spec.profile(), minimum)));
        earliest = after(time.end(), TimeUnit.MILLISECONDS.toNanos(minimum));
        changed();
        armExpiry();
    }

    private void poll(long seq) {
        Corgi.Project projection;
        Handshake previous;
        boolean hello;
        String validator;
        synchronized (client) {
            client.expireKey();
            if (generation != seq) return;
            running = true;
            previous = plan;
            hello = handshake || spec.manifest() != null && targets.isEmpty();
            projection = hello ? spec : nextProjection();
            validator = fresh() ? tag : null;
        }
        boolean write = false;
        try {
            if (hello) {
                var reply = client.protocol.handshake(projection, 1, selector);
                var result = reply.value();
                synchronized (client) {
                    if (generation != seq) return;
                    var p = result.project();
                    if (id != null && !id.equals(p.id()))
                        throw new CorgiApiException(403, "project_inaccessible", "Project changed", null, false, null);
                    if (!client.bind(this, result)) return;
                    id = p.id();
                    accept(projection, p, reply.time());
                    plan = result;
                    write = handshake && needsSubmission(result);
                    handshake = false;
                    success(reply.time());
                }
                if (write) {
                    var resultItems = client.protocol.submit(projection, result, client.attempts);
                    synchronized (client) {
                        if (generation != seq) return;
                        registration = resultItems;
                        changed();
                    }
                }
            } else {
                var reply = Heartbeat.read(client, projection, previous.project(), validator);
                synchronized (client) {
                    client.expireKey();
                    if (generation != seq) return;
                    if (previous != plan) throw Heartbeat.invalid();
                    var snapshot = reply.snapshot();
                    if (snapshot == null) {
                        if (!fresh() || !Objects.equals(tag, validator)) throw Heartbeat.invalid();
                    } else {
                        var updated = Heartbeat.projectWithAgents(previous.project(), snapshot, snapshot.agents());
                        accept(projection, updated, reply.time());
                        if (projection == spec) plan = new Handshake(previous.ref(), previous.workspace(),
                                previous.apiKey(), previous.supported(), previous.negotiated(), updated);
                    }
                    tag = reply.tag();
                    success(reply.time());
                }
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        } catch (RuntimeException error) {
            synchronized (client) {
                if (generation != seq) return;
                var e = error instanceof CorgiApiException api ? api : Heartbeat.invalid();
                failure = e;
                tag = null;
                if ("AuthenticationError".equals(e.getCategory())) client.invalidate("invalid_key");
                else if (!write && !e.isRetryable()) stop(UNAUTHORIZED, e.getCode());
                else {
                    if (!write) {
                        if (state != DISCONNECTED) state = DEGRADED;
                        if (plan == null) reason = e.getCode();
                    }
                    failures++;
                    long retry = e.getRetryAfter() == null ? 0 : TimeUnit.NANOSECONDS.convert(e.getRetryAfter());
                    earliest = after(now(), Math.max(TimeUnit.MILLISECONDS.toNanos(minimum), retry));
                    changed();
                }
            }
        } finally {
            synchronized (client) {
                if (generation == seq) {
                    running = false;
                    if (refresh != null) {
                        if (failure == null) refresh.complete(null);
                        else refresh.completeExceptionally(failure);
                        refresh = null;
                    }
                    if (client.automaticHeartbeat) schedule(Heartbeat.delayMillis(spec.profile(), failures));
                }
            }
        }
    }
}
