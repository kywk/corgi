package com.whippet.corgi.sdk;

import java.net.URI;
import java.time.*;
import java.util.*;
import java.util.concurrent.*;

import static com.whippet.corgi.sdk.Availability.State.*;

/** Project-local snapshot and polling loop. Mutable state is guarded by the owning client. */
public final class ProjectClient {
    private record Workspace(String id) {}
    private record Key(Instant expiresAt) {}
    private record Item(Integer index, String id, String slug, String name, String parentProjectId,
                        ProjectInfo.Permissions permissions) {}
    private record Failure(Integer index, String code) {}
    private record Hello(Workspace workspace, Key apiKey, List<Item> projects, List<Failure> errors) {}
    private record Flag(String kind, String alias, boolean enabled, boolean available, String reason) {}
    private record Snapshot(String projectId, Long revision, Flag project, List<Flag> targets) {}
    private record Target(Flag flag, long confirmed) {}

    final CorgiClient client;
    private final String ref;
    private ProjectClient delegate;
    String id;
    private boolean authorized, discover, invoke, enabled, running, requested, applied;
    private final Set<String> known = new TreeSet<>();
    private final Map<String, Target> targets = new HashMap<>();
    private final Map<String, Availability> observed = new HashMap<>();
    private long revision = -1, confirmed, generation;
    private String reason = "not_ready";
    Availability.State state = INITIALIZING;
    private ScheduledFuture<?> check, expiry;
    private Duration backoff;

    ProjectClient(CorgiClient client, String ref) {
        this.client = client;
        this.ref = ref;
        backoff = client.initial;
    }

    void mergeInto(ProjectClient other) {
        cancel();
        if (expiry != null) expiry.cancel(false);
        delegate = other;
        other.known.addAll(known);
        if (other.authorized && !other.discover) other.requestAliases();
        client.notifyAll();
    }

    private ProjectClient root() { return delegate == null ? this : delegate.root(); }

    public String id() {
        synchronized (client) { return root().id; }
    }

    public AgentClient agent(String alias) {
        UrlGuard.encodePathSegment(alias);
        synchronized (client) {
            ProjectClient p = root();
            if (p.known.add(alias) && p.authorized && !p.discover && p.invoke) p.requestAliases();
            return new AgentClient(this, alias);
        }
    }

    String path() {
        require(null, false);
        return "/v1/projects/" + id();
    }

    public ProjectInfo info() { return client.get(this, path(), ProjectInfo.class); }
    public AgentListPage listAgents() { return listAgents(null); }
    public AgentListPage listAgents(String cursor) {
        return client.get(this, path() + "/agents" + CorgiClient.cursorQuery(cursor), AgentListPage.class);
    }

    public Availability status() { return status(null); }
    public boolean isAvailable() { return status().available(); }

    Availability status(String alias) {
        synchronized (client) {
            ProjectClient p = root();
            p.expire();
            Availability last = p.observed.get(alias);
            return last == null ? p.current(alias) : last;
        }
    }

    public boolean waitUntilReady(Duration timeout) throws InterruptedException {
        return waitUntilReady(null, timeout);
    }

    boolean waitUntilReady(String alias, Duration timeout) throws InterruptedException {
        long limit = timeout.toNanos(), start = System.nanoTime();
        synchronized (client) {
            while (!status(alias).available()) {
                long remaining = limit - (System.nanoTime() - start);
                if (remaining <= 0 || root().terminal()) return false;
                TimeUnit.NANOSECONDS.timedWait(client, remaining);
            }
            return true;
        }
    }

    void require(String alias, boolean newWork) {
        synchronized (client) {
            Availability project = status();
            if (!root().authorized || (newWork && !project.available()))
                throw new ProjectUnavailableException(project);
            if (newWork) {
                Availability target = status(alias);
                if (!target.available()) throw new AgentUnavailableException(target);
            }
        }
    }

    private Availability current(String alias) {
        Instant now = client.clock.instant();
        if (alias == null) return new Availability(state, enabled, reason, revision, now);
        Target t = targets.get(alias);
        Flag f = t == null ? null : t.flag;
        boolean on = f != null && f.enabled;
        if (state != AVAILABLE) return new Availability(UNAVAILABLE, on, reason, revision, now);
        if (f == null) return new Availability(UNAVAILABLE, false, "not_ready", revision, now);
        boolean ready = invoke && on && f.available;
        return new Availability(ready ? AVAILABLE : UNAVAILABLE, on, !invoke ? "action_denied" : f.reason, revision, now);
    }

    private void changed() {
        observe(null);
        known.forEach(this::observe);
        client.notifyAll();
    }

    private void observe(String alias) {
        Availability next = current(alias);
        Availability old = observed.put(alias, next);
        if (old == null) old = new Availability(INITIALIZING, false, "not_ready", -1, next.observedAt());
        if (id != null && (old.state() != next.state() || !Objects.equals(old.reason(), next.reason())
                || old.enabled() != next.enabled()))
            client.publish(new Availability.Change(id, alias, old, next));
    }

    private void expire() {
        client.expireKey();
        if (!authorized || revision < 0) return;
        long now = client.ticker.getAsLong(), ttl = client.ttl.toNanos();
        boolean dirty = false;
        if (now - confirmed >= ttl && !"snapshot_expired".equals(reason)) {
            state = UNAVAILABLE;
            reason = "snapshot_expired";
            dirty = true;
        }
        if (!discover) {
            for (var entry : targets.entrySet()) {
                Target t = entry.getValue();
                if (now - t.confirmed >= ttl && !"snapshot_expired".equals(t.flag.reason)) {
                    entry.setValue(disabled(t, "snapshot_expired"));
                    dirty = true;
                }
            }
        }
        if (dirty) changed();
    }

    private Target disabled(Target t, String why) {
        Flag f = t.flag;
        return new Target(new Flag(f.kind, f.alias, f.enabled && !"target_disabled".equals(why), false, why), t.confirmed);
    }

    private boolean terminal() { return state == CLOSED || state == ARCHIVED || state == UNAUTHORIZED; }

    void start() {
        state = HANDSHAKING;
        reason = "not_ready";
        changed();
        schedule(Duration.ZERO);
    }

    private void requestAliases() {
        if (running) requested = true;
        else refresh();
    }

    public void refresh() {
        synchronized (client) {
            ProjectClient p = root();
            if (p.terminal()) return;
            if (p.running) {
                // A caller may have observed the new snapshot before poll() scheduled its next run.
                if (p.applied) p.requested = true;
            } else p.schedule(Duration.ZERO);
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
        running = false;
        requested = false;
    }

    void stop(Availability.State next, String why) {
        cancel();
        if (expiry != null) expiry.cancel(false);
        state = next;
        reason = why;
        authorized = false;
        targets.clear();
        changed();
    }

    private void poll(long seq) {
        boolean handshake;
        synchronized (client) {
            client.expireKey();
            if (generation != seq) return;
            running = true;
            applied = false;
            handshake = !authorized;
        }
        Duration delay = client.interval;
        try {
            if (handshake) {
                String input = id == null ? ref : id;
                Hello hello = fetch("/v1/handshake", Map.of("projects", List.of(input)), Hello.class);
                synchronized (client) {
                    if (seq != generation || !accept(hello, input)) return;
                }
            }
            String path = "/v1/projects/" + id + "/availability";
            Snapshot snapshot = fetch(path, null, Snapshot.class);
            List<String> precise;
            synchronized (client) {
                if (generation != seq) return;
                apply(snapshot, null);
                applied = true;
                if (generation != seq) return;
                requested = false;
                precise = !discover && invoke ? List.copyOf(known) : List.of();
            }
            for (String name : precise) {
                try {
                    Snapshot partial = fetch(path + "?alias=" + UrlGuard.encodeQueryParam(name), null, Snapshot.class);
                    synchronized (client) {
                        if (generation != seq) return;
                        apply(partial, name);
                        if (generation != seq) return;
                    }
                } catch (CorgiApiException e) {
                    if (!(e.getStatusCode() == 404 && "target_inaccessible".equals(e.getCode()))
                            && !(e.getStatusCode() == 403 && ("action_denied".equals(e.getCode())
                            || "target_disabled".equals(e.getCode())))) throw e;
                    synchronized (client) {
                        if (generation != seq) return;
                        targets.remove(name);
                        changed();
                    }
                }
            }
            synchronized (client) {
                if (generation == seq) backoff = client.initial;
            }
        } catch (RuntimeException failure) {
            synchronized (client) {
                if (generation != seq) return;
                requested = false;
                expire();
                delay = backoff;
                backoff = backoff.compareTo(client.maximum.dividedBy(2)) > 0 ? client.maximum : backoff.multipliedBy(2);
                if (failure instanceof CorgiApiException e) {
                    handleRejection(null, e, false, false);
                    if (e.getRetryAfter() != null && e.getRetryAfter().compareTo(delay) > 0) delay = e.getRetryAfter();
                    if (!e.isRetryable() && !terminal()) delay = client.interval;
                }
                if (!terminal() && (revision < 0 || !authorized)) {
                    state = UNAVAILABLE;
                    reason = "check_failed";
                    changed();
                }
            }
        } finally {
            synchronized (client) {
                if (generation == seq) {
                    running = false;
                    schedule(requested ? Duration.ZERO : delay);
                    requested = false;
                }
            }
        }
    }

    private <T> T fetch(String path, Object body, Class<T> type) {
        client.checkKey();
        var response = client.transport.check(URI.create(client.endpoint + path), client.headers,
                body == null ? null : client.transport.writeJson(body), client.timeout);
        return client.transport.readJson(response.body(), type);
    }

    private boolean accept(Hello hello, String input) {
        if (hello.errors != null && hello.errors.stream().anyMatch(e -> Objects.equals(e.index, 0))) {
            stop(UNAUTHORIZED, "project_inaccessible");
            return false;
        }
        Item item = hello.projects.stream().filter(p -> Objects.equals(p.index, 0)).findFirst().orElseThrow();
        if (!item.permissions.access() || !item.id.startsWith("prj_")
                || !input.equals(input.startsWith("prj_") ? item.id : item.slug)) {
            stop(UNAUTHORIZED, "project_inaccessible");
            return false;
        }
        Corgi.validateRef(item.id);
        var actions = Set.copyOf(item.permissions.actions());
        var info = new ProjectInfo(item.id, item.slug, item.name, item.parentProjectId, item.permissions);
        if (!client.bind(this, hello.workspace.id, hello.apiKey.expiresAt, info)) return false;
        id = item.id;
        discover = actions.contains("discover");
        invoke = actions.contains("invoke");
        authorized = true;
        return true;
    }

    private void apply(Snapshot snapshot, String alias) {
        client.expireKey();
        if (terminal()) return;
        if (!id.equals(snapshot.projectId) || snapshot.revision == null || snapshot.revision < revision)
            throw new IllegalArgumentException("Mismatched or stale snapshot");
        Flag project = Objects.requireNonNull(snapshot.project);
        long now = client.ticker.getAsLong();
        Map<String, Target> next = new HashMap<>();
        for (Flag flag : snapshot.targets) {
            if (alias != null && !alias.equals(flag.alias)) continue;
            if (alias == null && !discover) continue;
            UrlGuard.encodePathSegment(flag.alias);
            next.put(flag.alias, new Target(flag, now));
        }
        revision = snapshot.revision;
        if (alias != null) {
            targets.remove(alias);
        } else {
            if (discover) targets.clear();
            else if (state != AVAILABLE || !project.available) {
                targets.replaceAll((name, previous) -> disabled(previous, "not_ready"));
            }
            confirmed = now;
            enabled = project.enabled;
            reason = project.reason;
            if ("project_archived".equals(reason) || "archived".equals(reason)) {
                stop(ARCHIVED, reason);
                return;
            }
            state = !enabled || "project_suspended".equals(reason) ? SUSPENDED
                    : project.available ? AVAILABLE : UNAVAILABLE;
            if (expiry != null) expiry.cancel(false);
            expiry = client.scheduler.schedule(() -> {
                synchronized (client) { expire(); }
            }, client.ttl.toNanos(), TimeUnit.NANOSECONDS);
        }
        known.addAll(next.keySet());
        targets.putAll(next);
        changed();
    }

    void reject(String alias, CorgiApiException error, boolean newWork) {
        synchronized (client) {
            root().handleRejection(alias, error, newWork, true);
        }
    }

    private void handleRejection(String alias, CorgiApiException error, boolean newWork, boolean external) {
        if (error.getStatusCode() == 401) { client.invalidate("invalid_key"); return; }
        if (terminal()) return;
        String code = error.getCode();
        if (error.getStatusCode() == 404 && "project_inaccessible".equals(code)) {
            stop(UNAUTHORIZED, code);
            return;
        }
        if (error.getStatusCode() == 403 && "project_suspended".equals(code)) {
            state = SUSPENDED;
            reason = code;
            enabled = false;
        } else if (alias != null && ((error.getStatusCode() == 403 && ("target_disabled".equals(code)
                || (newWork && "action_denied".equals(code))))
                || (error.getStatusCode() == 404 && "target_inaccessible".equals(code)))) {
            targets.computeIfPresent(alias, (key, t) -> disabled(t, code));
        } else return;
        changed();
        if (external) {
            cancel();
            schedule(Duration.ZERO);
        }
    }
}
