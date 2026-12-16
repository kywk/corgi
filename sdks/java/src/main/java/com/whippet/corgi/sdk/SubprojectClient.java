package com.whippet.corgi.sdk;

import java.util.concurrent.CompletableFuture;

import static com.whippet.corgi.sdk.Status.Connection.UNAUTHORIZED;

/** One lease on a child connection shared within a single credential. */
public final class SubprojectClient implements AutoCloseable {
    record Selector(String parentId, String external) {}

    private final ProjectClient parent;
    private final String external;
    private ProjectClient project;
    private boolean closed;

    SubprojectClient(ProjectClient parent, String external) {
        this.parent = parent;
        this.external = external;
    }

    private void checkOpen() {
        if (closed) throw new IllegalStateException("Subproject closed");
        parent.client.checkControlKey();
    }

    private ProjectClient connect(boolean refresh) throws InterruptedException {
        CompletableFuture<Void> pending;
        synchronized (parent.client) {
            checkOpen();
            if (project == null) project = parent.acquire(external);
            var child = project.root();
            if (!refresh && child.plan().isPresent()) return child;
            pending = child.requestRefresh();
        }
        CorgiClient.awaitRefresh(pending);
        synchronized (parent.client) {
            checkOpen();
            project.require();
            return project.root();
        }
    }

    private String resolveId() {
        synchronized (parent.client) {
            checkOpen();
            if (project != null && project.id() != null) return project.id();
        }
        var item = parent.subproject(external).orElseThrow(() ->
                new CorgiApiException(404, "project_inaccessible", "Project inaccessible", null, false, null));
        synchronized (parent.client) { checkOpen(); }
        return item.id();
    }

    public Subproject rename(String name, long revision) {
        try {
            return parent.renameSubproject(resolveId(), name, revision);
        } catch (CorgiApiException e) {
            throw new SubprojectException(e, external, null);
        }
    }

    public Subproject archive(String reason, long revision) {
        try {
            return parent.archiveSubproject(resolveId(), reason, revision);
        } catch (CorgiApiException e) {
            throw new SubprojectException(e, external, null);
        }
    }

    /** Update availability without fetching the detail resource. */
    public void refresh() throws InterruptedException {
        try {
            connect(true);
        } catch (CorgiApiException e) {
            throw new SubprojectException(e, external, null);
        }
    }

    /** Join any active heartbeat, then read the server's six-state summary. */
    public Subproject.Detail status() throws InterruptedException {
        try {
            var child = connect(true);
            long revision = child.status().revision();
            var detail = parent.readDetail(child.id(), external);
            boolean reload;
            synchronized (parent.client) {
                checkOpen();
                reload = child.checkDetail(detail, external, revision);
            }
            if (reload) connect(true);
            return detail;
        } catch (CorgiApiException e) {
            synchronized (parent.client) {
                if (!closed && project != null && (e.getStatusCode() == 403 || e.getStatusCode() == 404))
                    project.root().stop(UNAUTHORIZED, e.getCode());
            }
            throw new SubprojectException(e, external, null);
        }
    }

    public SendMessageResponse invoke(String name, SendMessageRequest request) throws InterruptedException {
        try {
            return connect(false).agent(name).sendMessage(request);
        } catch (CorgiApiException e) {
            throw new SubprojectException(e, external, null, name);
        }
    }

    @Override public void close() {
        synchronized (parent.client) {
            if (closed) return;
            closed = true;
            if (project != null) parent.client.release(project);
        }
    }
}
