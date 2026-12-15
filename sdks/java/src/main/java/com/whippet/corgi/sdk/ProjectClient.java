package com.whippet.corgi.sdk;

import java.time.*;
import java.util.*;
import java.util.concurrent.*;
import com.whippet.corgi.sdk.PlanResult.*;
import com.whippet.corgi.sdk.RegistrationResult.Registration;
import static com.whippet.corgi.sdk.Availability.State.*;

/** Project-local handshake and registration state, guarded by the owning client. */
public final class ProjectClient {
    final CorgiClient client;
    private final Corgi.Project spec;
    private final Set<String> required = new LinkedHashSet<>();
    private final Map<String, Availability> observed = new HashMap<>();
    private final Map<String, NativeMessage.Pin> tasks = recentPins();
    private final Map<String, NativeMessage.Binding> messages = recentPins();
    private final Map<NativeMessage.Binding, String> rejected = new HashMap<>();
    private ProjectClient delegate;
    private Handshake plan;
    private Registration registration;
    private CorgiApiException failure;
    private boolean running, submitted;
    private long generation, confirmed;
    private ScheduledFuture<?> check, expiry;
    private String reason = "not_ready";
    String id;
    Availability.State state = INITIALIZING;

    // Long-running clients retain only recent identifiers, never input or output.
    private static <T> Map<String, T> recentPins() {
        return new LinkedHashMap<>(16, 0.75f, true) {
            @Override protected boolean removeEldestEntry(Map.Entry<String, T> eldest) {
                return size() > 10_000;
            }
        };
    }

    ProjectClient(CorgiClient client, Corgi.Project spec) {
        this.client = client;
        this.spec = spec;
        if (spec.manifest() != null) {
            for (var agent : spec.manifest().document().path("agents"))
                if (agent.path("required").asBoolean(true)) required.add(agent.get("name").asText());
        }
    }

    boolean canMerge(ProjectClient other) {
        return spec.source() == Corgi.Source.DISCOVER && other.spec.source() == Corgi.Source.DISCOVER;
    }

    void mergeInto(ProjectClient other) {
        cancel();
        delegate = other;
        client.notifyAll();
    }

    private ProjectClient root() { return delegate == null ? this : delegate.root(); }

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
        UrlGuard.encodePathSegment(name);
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

    public Availability status() { return status(null); }
    public boolean isAvailable() { return status().available(); }

    Availability status(String name) {
        synchronized (client) {
            var p = root();
            p.expire();
            return p.current(name);
        }
    }

    public boolean waitUntilReady(Duration timeout) throws InterruptedException {
        return waitUntilReady(null, timeout);
    }

    boolean waitUntilReady(String name, Duration timeout) throws InterruptedException {
        long limit = timeout.toNanos(), start = System.nanoTime();
        synchronized (client) {
            while (true) {
                var p = root();
                if (status(name).available() && (name != null || p.required.stream().allMatch(n -> status(n).available())))
                    return true;
                long remaining = limit - (System.nanoTime() - start);
                if (remaining <= 0 || p.terminal() || p.failure != null && !p.failure.isRetryable()) return false;
                TimeUnit.NANOSECONDS.timedWait(client, remaining);
            }
        }
    }

    void require() {
        synchronized (client) {
            Availability project = status();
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
                if (pin == null || !pin.binding().name().equals(name) || !pin.context().equals(msg.getContextId()))
                    throw new CorgiApiException(0, "version_mismatch", "Unknown task or mismatched context", null, false, null);
                binding = pin.binding();
                if (p.rejected.containsKey(binding))
                    throw new CorgiApiException(0, p.rejected.get(binding), "Binding unavailable", null, false, null);
            }
            var call = new NativeMessage(p, binding, active, request, p.spec.manifest());
            if (msg.getMessageId() != null) {
                var previous = p.messages.putIfAbsent(msg.getMessageId(), binding);
                if (previous != null && !previous.equals(binding))
                    throw new CorgiApiException(0, "version_mismatch", "Message binding changed", null, false, null);
            }
            return call;
        }
    }

    private NativeMessage.Binding activeBinding(String name, boolean resume) {
        var project = status();
        if (!project.available()) throw new ProjectUnavailableException(project);
        var status = current(name, resume ? "resume" : "invoke");
        if (!status.available()) throw new AgentUnavailableException(status);
        var agent = plan.project().agents().stream().filter(a -> name.equals(a.name())).findFirst().orElseThrow();
        return new NativeMessage.Binding(name, agent.bindingId(), agent.bindingRevision());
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
                if (rejected.containsKey(binding))
                    throw new CorgiApiException(0, rejected.get(binding), "Binding unavailable", null, false, null);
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

    private Availability current(String name) { return current(name, "invoke"); }

    private Availability current(String name, String action) {
        Instant now = client.clock.instant();
        long revision = plan == null ? -1 : plan.project().revision();
        if (name == null) return new Availability(state, state == AVAILABLE, reason, revision, now);
        if (state != AVAILABLE) return new Availability(UNAVAILABLE, false, reason, revision, now);
        for (var agent : plan.project().agents()) {
            if (!name.equals(agent.name())) continue;
            if (agent.registration() != null && !"enabled".equals(agent.registration()))
                return new Availability(UNAVAILABLE, agent.enabled(), agent.error() != null
                        ? agent.error().code() : agent.registration(), revision, now);
            if (agent.available() && agent.error() == null) {
                String denial = rejected.get(new NativeMessage.Binding(name, agent.bindingId(), agent.bindingRevision()));
                if (agent.statusValidUntil() != null && !now.isBefore(agent.statusValidUntil())) denial = "snapshot_expired";
                if (denial == null && !plan.project().permissions().actions().contains(action)) denial = "permission_denied";
                return new Availability(denial == null ? AVAILABLE : UNAVAILABLE, true, denial, revision, now);
            }
        }
        if (registration != null) {
            for (var item : registration.items()) {
                if ("agent".equals(item.kind()) && name.equals(item.name()) && !"enabled".equals(item.status()))
                    return new Availability(UNAVAILABLE, false, item.error() == null ? item.status() : item.error().code(),
                            revision, now);
            }
        }
        for (var agent : plan.project().agents()) {
            if (!name.equals(agent.name())) continue;
            String why = agent.error() == null ? agent.reason() : agent.error().code();
            if (why == null) why = agent.enabled() ? "agent_unavailable" : "unassigned";
            return new Availability(UNAVAILABLE, agent.enabled(), why, revision, now);
        }
        return new Availability(UNAVAILABLE, false, "unassigned", revision, now);
    }

    private void changed() {
        observe(null);
        var names = new TreeSet<String>();
        for (String name : observed.keySet()) if (name != null) names.add(name);
        if (plan != null) for (var agent : plan.project().agents()) names.add(agent.name());
        names.forEach(this::observe);
        client.notifyAll();
    }

    private void observe(String name) {
        Availability next = current(name);
        Availability old = observed.put(name, next);
        if (old == null) old = new Availability(INITIALIZING, false, "not_ready", -1, next.observedAt());
        if (id != null && (old.state() != next.state() || !Objects.equals(old.reason(), next.reason())
                || old.enabled() != next.enabled()))
            client.publish(new Availability.Change(id, name, old, next));
    }

    private void expire() {
        client.expireKey();
        if (plan != null && state == AVAILABLE && client.ticker.getAsLong() - confirmed >= client.ttl.toNanos()) {
            state = UNAVAILABLE;
            reason = "snapshot_expired";
            changed();
        }
    }

    private boolean terminal() { return state == CLOSED || state == ARCHIVED || state == UNAUTHORIZED; }

    void start() {
        state = HANDSHAKING;
        reason = "not_ready";
        failure = null;
        changed();
        schedule(Duration.ZERO);
    }

    public void refresh() {
        synchronized (client) {
            ProjectClient p = root();
            if (!p.terminal() && !p.running) p.schedule(Duration.ZERO);
        }
    }

    private void schedule(Duration delay) {
        if (check != null) check.cancel(false);
        long seq = ++generation;
        long nanos = delay.compareTo(Duration.ofNanos(Long.MAX_VALUE)) > 0 ? Long.MAX_VALUE : delay.toNanos();
        check = client.scheduler.schedule(() -> poll(seq), nanos, TimeUnit.NANOSECONDS);
    }

    private void cancel() {
        generation++;
        if (check != null) check.cancel(true);
        if (expiry != null) expiry.cancel(false);
        running = false;
    }

    void stop(Availability.State next, String why) {
        cancel();
        state = next;
        reason = why;
        plan = null;
        tasks.clear();
        messages.clear();
        rejected.clear();
        registration = null;
        submitted = false;
        changed();
    }

    private boolean needsSubmission(Handshake hello) {
        if (submitted || spec.manifest() == null || spec.registration() == Corgi.Registration.VERIFY_ONLY)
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

    private void poll(long seq) {
        synchronized (client) {
            client.expireKey();
            if (generation != seq) return;
            running = true;
        }
        boolean write = false;
        Duration delay = client.interval;
        try {
            Handshake hello = client.protocol.handshake(spec, client.attempts);
            synchronized (client) {
                if (generation != seq) return;
                var p = hello.project();
                if (id != null && !id.equals(p.id()))
                    throw new CorgiApiException(403, "project_inaccessible", "Project changed", null, false, null);
                if (plan != null && p.revision() < plan.project().revision())
                    throw new CorgiApiException(409, "revision_conflict", "Stale response", null, false, null);
                if (!client.bind(this, hello)) return;
                id = p.id();
                plan = hello;
                if (!submitted || registration != null) failure = null;
                confirmed = client.ticker.getAsLong();
                state = p.available() ? AVAILABLE : UNAVAILABLE;
                reason = p.available() ? null : "project_unavailable";
                if (expiry != null) expiry.cancel(false);
                expiry = client.scheduler.schedule(() -> {
                    synchronized (client) { expire(); }
                }, client.ttl.toNanos(), TimeUnit.NANOSECONDS);
                if (p.serverMinInterval() != null && p.serverMinInterval() > delay.getSeconds())
                    delay = Duration.ofSeconds(p.serverMinInterval());
                write = needsSubmission(hello);
                changed();
            }
            if (write) {
                var result = client.protocol.submit(spec, hello, client.attempts);
                synchronized (client) {
                    if (generation != seq) return;
                    registration = result;
                    submitted = true;
                    changed();
                }
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            delay = null;
        } catch (CorgiApiException e) {
            synchronized (client) {
                if (generation != seq) return;
                failure = e;
                if (e.getStatusCode() == 401 || "AuthenticationError".equals(e.getCategory())) {
                    client.invalidate("invalid_key");
                } else if (!write && !e.isRetryable()) {
                    stop(UNAUTHORIZED, e.getCode());
                } else {
                    if (!write && plan == null) {
                        state = UNAVAILABLE;
                        reason = e.getCode();
                    }
                    if (write && !e.isRetryable()) submitted = true;
                    if (e.getRetryAfter() != null && e.getRetryAfter().compareTo(delay) > 0) delay = e.getRetryAfter();
                    changed();
                }
            }
        } finally {
            synchronized (client) {
                if (generation == seq) {
                    running = false;
                    if (delay != null) schedule(delay);
                }
            }
        }
    }

    void reject(NativeMessage.Binding binding, CorgiApiException error) {
        synchronized (client) {
            if (error.getStatusCode() == 401) client.invalidate("invalid_key");
            else if (!root().terminal() && "project_inaccessible".equals(error.getCode()))
                root().stop(UNAUTHORIZED, error.getCode());
            else if (binding != null && !terminal() && Set.of("version_mismatch", "resource_revoked",
                    "binding_disabled", "binding_conflict", "version_conflict").contains(error.getCode())) {
                rejected.put(binding, error.getCode());
                changed();
            }
        }
    }
}
