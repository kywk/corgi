package com.whippet.corgi.sdk;

import java.net.URI;
import java.time.*;
import java.util.*;
import java.util.concurrent.*;
import java.util.function.Consumer;
import java.util.function.LongSupplier;

import static com.whippet.corgi.sdk.Status.Connection.*;

/** Owns one immutable credential. State transitions use this monitor, never held over HTTP or callbacks. */
public final class CorgiClient implements AutoCloseable {
    final RegistrationProtocol protocol = new RegistrationProtocol(this);
    final int attempts;
    final boolean automaticHeartbeat;
    final String endpoint;
    final StaticTokenProvider token;
    final HttpTransport transport;
    final Map<String, String> headers, observation;
    final Clock clock;
    final LongSupplier ticker;
    final Duration timeout, initial, maximum;
    final ScheduledThreadPoolExecutor scheduler = new ScheduledThreadPoolExecutor(1, daemon("corgi-check"));
    private final ExecutorService events = Executors.newSingleThreadExecutor(daemon("corgi-event"));
    private final Set<EventStream> streams = new HashSet<>();
    private final Set<Subscription> listeners = new LinkedHashSet<>();
    private final Map<String, ProjectClient> refs = new HashMap<>();
    private final Map<SubprojectClient.Selector, ProjectClient> children = new HashMap<>();
    private final Projects projects = new Projects();
    private String workspace, accessClient;
    private Instant expiresAt;
    private ScheduledFuture<?> keyExpiry;
    private boolean invalid;
    private volatile boolean closed;

    private static ThreadFactory daemon(String name) {
        return task -> {
            Thread thread = new Thread(task, name);
            thread.setDaemon(true);
            return thread;
        };
    }

    CorgiClient(Corgi.Options options, boolean start) {
        attempts = options.attempts;
        automaticHeartbeat = options.automaticHeartbeat;
        URI uri = UrlGuard.parseAndValidate(options.endpoint, options.insecure);
        if (uri.getRawQuery() != null || uri.getRawFragment() != null || uri.getPort() > 65535)
            throw new IllegalArgumentException("Invalid endpoint");
        endpoint = UrlGuard.stripTrailingSlashes(uri.toString());
        token = new StaticTokenProvider(options.apiKey);
        headers = Map.of("Authorization", "Bearer " + options.apiKey, "Accept", "application/json",
                "Content-Type", "application/json");
        transport = new HttpTransport(null, options.retry, options.insecure);
        clock = options.clock;
        ticker = options.ticker;
        var metadata = new HashMap<>(headers);
        metadata.put("Corgi-Sdk-Language", "java");
        metadata.put("Corgi-Sdk-Version", "0.1.0-SNAPSHOT");
        if (options.application != null) metadata.put("Corgi-App-Name", options.application);
        if (options.version != null) metadata.put("Corgi-App-Version", options.version);
        if (options.instanceId != null) metadata.put("Corgi-Instance-Id", options.instanceId);
        observation = Map.copyOf(metadata);
        timeout = options.timeout;
        initial = options.initial;
        maximum = options.maximum;
        scheduler.setRemoveOnCancelPolicy(true);
        if (start) synchronized (this) {
            options.projects.forEach(projects::open);
        }
    }

    public Projects projects() { return projects; }

    public final class Projects {
        private Projects() {}

        public ProjectClient open(String ref) {
            return open(new Corgi.Project(ref));
        }

        private ProjectClient open(Corgi.Project spec) {
            String ref = spec.ref();
            synchronized (CorgiClient.this) {
                checkKey();
                ProjectClient p = refs.computeIfAbsent(ref, key -> new ProjectClient(CorgiClient.this, spec));
                p.explicit = true;
                resize();
                if (p.unstarted() || p.state == UNAUTHORIZED) p.start();
                return p;
            }
        }

        public ProjectInfo.Page list() { return list(null); }

        public ProjectInfo.Page list(String cursor) {
            return get(null, "/v1/projects" + cursorQuery(cursor), ProjectInfo.Page.class);
        }
    }

    static String cursorQuery(String cursor) {
        return cursor == null || cursor.isEmpty() ? "" : "?cursor=" + UrlGuard.encodeQueryParam(cursor);
    }

    public synchronized ProjectClient project(String ref) {
        ProjectClient p = refs.get(ref);
        if (p == null) throw new IllegalArgumentException("Unknown project, use projects().open(ref)");
        return p;
    }

    // All lifecycle changes, including discovery by formal ID, use the same monitor.
    ProjectClient acquire(SubprojectClient.Selector key, Corgi.Project spec) {
        var child = children.computeIfAbsent(key, k -> new ProjectClient(this, spec, k)).root();
        child.leases++;
        resize();
        return child;
    }

    synchronized void invalidateChild(String parent, String external, String id, String code) {
        var selected = children.get(new SubprojectClient.Selector(parent, external));
        if (selected != null) selected.root().stop(UNAUTHORIZED, code);
        var direct = refs.get(id);
        if (direct != null && direct.plan().map(h -> parent.equals(h.project().parentProjectId())).orElse(false))
            direct.stop(UNAUTHORIZED, code);
    }

    void release(ProjectClient project) {
        var child = project.root();
        if (--child.leases != 0) return;
        children.values().removeIf(value -> value.root() == child);
        if (!child.explicit) {
            refs.values().removeIf(value -> value == child);
            child.stop(CLOSED, "closed");
        }
        resize();
    }

    private void resize() { scheduler.setCorePoolSize(distinct().size() + 1); }

    private Set<ProjectClient> distinct() {
        var all = new LinkedHashSet<>(refs.values());
        children.values().forEach(p -> all.add(p.root()));
        return all;
    }

    public synchronized ProjectClient project() {
        var projects = distinct();
        projects.removeIf(p -> !p.explicit);
        if (projects.size() != 1) throw new IllegalStateException("Select a project explicitly");
        return projects.iterator().next();
    }

    public AgentClient agent(String alias) { return project().agent(alias); }

    public synchronized Status status() {
        expireKey();
        var items = distinct().stream().map(ProjectClient::status).toList();
        var connection = items.stream().map(Status::connection)
                .max(Comparator.comparingInt(c -> c == INITIALIZING ? 1 : c == CONNECTED ? 0 : c.ordinal()))
                .orElse(INITIALIZING);
        return Status.group(connection, null, -1, items.stream().allMatch(Status::enabled),
                null, items, null);
    }

    public boolean waitUntilReady(Duration timeout) throws InterruptedException { return await(null, null, timeout, true); }
    public boolean waitUntilAvailable(Duration timeout) throws InterruptedException { return await(null, null, timeout, false); }

    synchronized boolean await(ProjectClient project, String name, Duration timeout, boolean ready)
            throws InterruptedException {
        if (timeout == null || timeout.isNegative() || timeout.isZero())
            throw RegistrationProtocol.configuration("Positive wait timeout required");
        long start = System.nanoTime();
        while (true) {
            if (Thread.interrupted()) throw new InterruptedException();
            boolean done = true;
            for (var p : project == null ? distinct() : Set.of(project)) {
                Status status = p.status(name);
                if (ready ? status.ready() : status.available()) continue;
                if (p.cannotWait(status)) return false;
                done = false;
            }
            if (done) return true;
            long left = timeout.toNanos() - (System.nanoTime() - start);
            if (left <= 0) return false;
            TimeUnit.NANOSECONDS.timedWait(this, left);
        }
    }

    public void refresh() throws InterruptedException {
        List<CompletableFuture<Void>> pending;
        synchronized (this) {
            pending = distinct().stream().map(ProjectClient::requestRefresh).toList();
        }
        awaitRefresh(CompletableFuture.allOf(pending.toArray(CompletableFuture[]::new)));
    }

    static void awaitRefresh(CompletableFuture<Void> pending) throws InterruptedException {
        try { pending.get(); }
        catch (ExecutionException e) { throw (RuntimeException) e.getCause(); }
    }

    public Diff reloadManifest(ManifestInput input) { return project().reloadManifest(input); }
    public Diff reloadManifest(ManifestInput input, ReloadMode mode) { return project().reloadManifest(input, mode); }

    <T> T get(ProjectClient p, String path, Class<T> type) {
        try {
            var response = transport.sendBytes("GET", URI.create(endpoint + path), headers, null, null, true,
                    () -> { if (p == null) checkKey(); else p.require(); });
            return transport.readJson(response.body(), type);
        } catch (CorgiApiException e) {
            if (e.getStatusCode() == 401) invalidate("invalid_key");
            else if (p != null) p.reject(null, e);
            throw e;
        }
    }

    synchronized void pin(PlanResult.Handshake plan) {
        String ws = plan.workspace().id();
        if (workspace != null && !workspace.equals(ws))
            throw new CorgiApiException(403, "project_inaccessible", "Unexpected workspace", null, false, null);
        if (accessClient != null && !accessClient.equals(plan.project().accessClient()))
            throw new CorgiApiException(403, "access_client_mismatch", "Unexpected client", null, false, null);
        workspace = ws;
        accessClient = plan.project().accessClient();
        Instant expires = plan.apiKey().expiresAt();
        if (expires != null && (expiresAt == null || expires.isBefore(expiresAt))) {
            expiresAt = expires;
            if (keyExpiry != null) keyExpiry.cancel(false);
            keyExpiry = scheduler.schedule(() -> {
                synchronized (this) { expireKey(); }
            }, TimeUnit.NANOSECONDS.convert(Duration.between(clock.instant(), expires)), TimeUnit.NANOSECONDS);
        }
        checkControlKey();
    }

    synchronized void checkControlKey() {
        expireKey();
        if (closed || invalid) throw new CorgiApiException(401, "key_expired", "Expired key", null, false, null);
    }

    boolean bind(ProjectClient p, PlanResult.Handshake plan) {
        pin(plan);
        var info = plan.project();
        ProjectClient existing = refs.get(info.id());
        if (existing != null && !p.matchesScope(existing, info))
            throw new CorgiApiException(403, "project_inaccessible", "Unexpected parent", null, false, null);
        if (existing != null && existing != p && !p.canMerge(existing)) {
            existing.stop(UNAUTHORIZED, "version_conflict");
            p.stop(UNAUTHORIZED, "version_conflict");
            return false;
        }
        if (existing != null && existing != p && existing.id != null) {
            p.mergeInto(existing);
            refs.replaceAll((key, value) -> value == p ? existing : value);
            return false;
        }
        if (existing != null && existing != p) {
            existing.mergeInto(p);
            refs.replaceAll((key, value) -> value == existing ? p : value);
        }
        refs.put(info.id(), p);
        if (info.slug() != null && !info.slug().isBlank() && !info.slug().startsWith("prj_"))
            refs.putIfAbsent(info.slug(), p);
        return true;
    }

    synchronized void checkKey() {
        expireKey();
        if (closed || invalid) throw new IllegalStateException("Client closed or key invalid");
    }

    void expireKey() {
        if (!closed && !invalid && expiresAt != null && !clock.instant().isBefore(expiresAt))
            invalidate("key_expired");
    }

    synchronized void invalidate(String reason) {
        if (closed || invalid) return;
        invalid = true;
        transport.cancelPending();
        closeStreams();
        distinct().forEach(p -> p.stop(UNAUTHORIZED, reason));
    }

    public final class Subscription implements AutoCloseable {
        private final Consumer<StatusEvent> callback;
        private volatile boolean active = true;
        private Subscription(Consumer<StatusEvent> callback) { this.callback = callback; }
        public void close() {
            synchronized (CorgiClient.this) {
                active = false;
                listeners.remove(this);
            }
        }
    }

    public synchronized Subscription subscribe(Consumer<StatusEvent> callback) {
        checkKey();
        Subscription sub = new Subscription(Objects.requireNonNull(callback));
        listeners.add(sub);
        return sub;
    }

    void publish(StatusEvent change) {
        if (closed || listeners.isEmpty()) return;
        var subscribers = List.copyOf(listeners);
        events.execute(() -> {
            for (var sub : subscribers) {
                if (closed || !sub.active) continue;
                try { sub.callback.accept(change); }
                catch (RuntimeException ignored) { /* Isolate subscribers without logging user data. */ }
            }
        });
    }

    synchronized EventStream track(EventStream stream) {
        if (closed || invalid) {
            stream.closeQuietly();
            checkKey();
        }
        streams.add(stream);
        return stream;
    }

    synchronized void release(EventStream stream) { streams.remove(stream); }

    private void closeStreams() {
        List.copyOf(streams).forEach(EventStream::closeQuietly);
    }

    @Override public synchronized void close() {
        if (closed) return;
        closed = true;
        listeners.clear();
        transport.cancelPending();
        closeStreams();
        distinct().forEach(p -> p.stop(CLOSED, "closed"));
        scheduler.shutdownNow();
        events.shutdownNow();
    }
}
