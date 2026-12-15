package com.whippet.corgi.sdk;

import java.net.URI;
import java.time.*;
import java.util.*;
import java.util.concurrent.*;
import java.util.function.Consumer;
import java.util.function.LongSupplier;

import static com.whippet.corgi.sdk.Availability.State.*;

/** Owns one immutable credential. State transitions use this monitor, never held over HTTP or callbacks. */
public final class CorgiClient implements AutoCloseable {
    final RegistrationProtocol protocol = new RegistrationProtocol(this);
    final int attempts;
    final String endpoint;
    final StaticTokenProvider token;
    final HttpTransport transport;
    final Map<String, String> headers;
    final Clock clock;
    final LongSupplier ticker;
    final Duration interval, timeout, ttl, initial, maximum;
    final ScheduledThreadPoolExecutor scheduler = new ScheduledThreadPoolExecutor(1, daemon("corgi-check"));
    private final ExecutorService events = Executors.newSingleThreadExecutor(daemon("corgi-event"));
    private final Set<EventStream> streams = new HashSet<>();
    private final Set<Subscription> listeners = new LinkedHashSet<>();
    private final Map<String, ProjectClient> refs = new HashMap<>();
    private final Projects projects = new Projects();
    private String workspace, accessClient;
    private Instant expiresAt;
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
        interval = options.interval;
        timeout = options.timeout;
        ttl = options.ttl;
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
                scheduler.setCorePoolSize(distinct().size());
                if (p.state == INITIALIZING || p.state == UNAUTHORIZED) p.start();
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

    private Set<ProjectClient> distinct() { return new LinkedHashSet<>(refs.values()); }

    public synchronized ProjectClient project() {
        Set<ProjectClient> projects = distinct();
        if (projects.size() != 1) throw new IllegalStateException("Select a project explicitly");
        return projects.iterator().next();
    }

    public AgentClient agent(String alias) { return project().agent(alias); }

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
        if (expires != null && (expiresAt == null || expires.isBefore(expiresAt))) expiresAt = expires;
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
        closeStreams();
        distinct().forEach(p -> p.stop(UNAUTHORIZED, reason));
    }

    public final class Subscription implements AutoCloseable {
        private final Consumer<Availability.Change> callback;
        private volatile boolean active = true;
        private Subscription(Consumer<Availability.Change> callback) { this.callback = callback; }
        public void close() {
            synchronized (CorgiClient.this) {
                active = false;
                listeners.remove(this);
            }
        }
    }

    public synchronized Subscription subscribe(Consumer<Availability.Change> callback) {
        checkKey();
        Subscription sub = new Subscription(Objects.requireNonNull(callback));
        listeners.add(sub);
        return sub;
    }

    void publish(Availability.Change change) {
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
        closeStreams();
        distinct().forEach(p -> p.stop(CLOSED, "closed"));
        scheduler.shutdownNow();
        events.shutdownNow();
    }
}
