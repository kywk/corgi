package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import java.net.URI;
import java.util.Map;
import java.util.Objects;
import java.util.function.Function;
import java.util.concurrent.CompletableFuture;

import static com.whippet.corgi.sdk.Status.Connection.UNAUTHORIZED;

/** One lease on a child connection shared within a single credential. */
public final class SubprojectClient implements AutoCloseable {
    record Selector(String parentId, String external) {}

    private final ProjectClient parent;
    private final String external;
    private ProjectClient project;
    private boolean closed;
    private String resolvedId;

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
            if (resolvedId != null) return resolvedId;
        }
        var item = parent.subproject(external).orElseThrow(() ->
                new CorgiApiException(404, "project_inaccessible", "Project inaccessible", null, false, null));
        synchronized (parent.client) {
            checkOpen();
            resolvedId = item.id();
            return resolvedId;
        }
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

    public EventStream streamMessage(String name, SendMessageRequest request) throws InterruptedException {
        try {
            return connect(false).agent(name).streamMessage(request);
        } catch (CorgiApiException e) {
            throw new SubprojectException(e, external, null, name);
        }
    }

    public Task getTask(String name, String taskId) {
        return taskRequest(name, taskId, "", null);
    }

    public Task cancelTask(String name, String taskId) {
        return taskRequest(name, taskId, ":cancel", Map.of());
    }

    public Task submitToolResult(String name, String taskId, ToolResult result) {
        return taskRequest(name, taskId, "/tool-results", Objects.requireNonNull(result));
    }

    public boolean verifyReceipt(String name, String taskId, ExecutionReceipt receipt) {
        return request(name, taskId, "/receipt:verify", Objects.requireNonNull(receipt), node -> {
            if (!node.path("valid").isBoolean() || !node.get("valid").booleanValue()) throw NativeMessage.invalidResponse();
            return true;
        });
    }

    public TaskResources getTaskResources(String name, String taskId) {
        return request(name, taskId, "/resources", null, node -> {
            if (!node.path("skills").isArray()) throw NativeMessage.invalidResponse();
            for (var skill : node.get("skills"))
                if (!skill.path("loaded").isBoolean()) throw NativeMessage.invalidResponse();
            try {
                return parent.client.transport.objectMapper().convertValue(node, TaskResources.class);
            } catch (IllegalArgumentException e) {
                throw NativeMessage.invalidResponse();
            }
        });
    }

    private Task taskRequest(String name, String taskId, String suffix, Object body) {
        return request(name, taskId, suffix, body, node -> NativeMessage.decodeTask(parent.client, node, taskId, null));
    }

    // Historical actions use the original requirement, never the current dispatch binding.
    private <T> T request(String name, String taskId, String suffix, Object body, Function<JsonNode, T> decode) {
        var client = parent.client;
        var path = "/requirements/" + UrlGuard.encodePathSegment(name)
                + "/tasks/" + UrlGuard.encodePathSegment(NativeMessage.checked(taskId)) + suffix;
        try {
            var uri = URI.create(client.endpoint + "/v1/projects/" + resolveId() + path);
            var response = client.transport.sendBytes(body == null ? "GET" : "POST", uri, client.headers,
                    body == null ? null : client.transport.writeJson(body), client.timeout, false);
            synchronized (client) { checkOpen(); }
            if (response.statusCode() != 200) throw NativeMessage.invalidResponse();
            return decode.apply(client.transport.readJson(response.body(), JsonNode.class));
        } catch (CorgiApiException e) {
            if (e.getStatusCode() == 401) client.invalidate("invalid_key");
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
