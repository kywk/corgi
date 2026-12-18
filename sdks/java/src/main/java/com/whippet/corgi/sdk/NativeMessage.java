package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import java.net.URI;
import java.time.Duration;
import java.util.*;
import java.util.regex.Pattern;

/** One native dispatch. Its binding never follows later handshake updates. */
final class NativeMessage {
    record Binding(String name, String id, long revision, String manifestHash) {}
    record Pin(Binding binding, String context) {}
    private static final Pattern ID = Pattern.compile("[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}");
    private final ProjectClient project;
    private final Binding binding, active;
    private final byte[] payload;
    private final boolean child;
    private String taskId, contextId;

    NativeMessage(ProjectClient project, Binding binding, Binding active, SendMessageRequest request) {
        this.project = project;
        child = project.isChild();
        this.binding = binding;
        this.active = active;
        var msg = request.getMessage();
        if (request.getConfiguration() != null || request.getMetadata() != null || msg.getMetadata() != null
                || msg.getRole() != null && !Message.ROLE_USER.equals(msg.getRole()) || msg.getParts().size() != 1)
            throw new IllegalArgumentException("Expected a single native user input");
        var part = msg.getParts().get(0);
        if (part == null || (part.getText() == null) == (part.getData() == null) || part.getUrl() != null
                || part.getRaw() != null || part.getMediaType() != null || part.getFilename() != null || part.getMetadata() != null)
            throw new IllegalArgumentException("Expected text or object input");
        var body = new LinkedHashMap<String, Object>();
        body.put("name", binding.name());
        body.put("bindingId", binding.id());
        body.put("bindingRevision", binding.revision());
        body.put("input", part.getText() != null ? part.getText() : part.getData());
        body.put("messageId", msg.getMessageId() == null ? UUID.randomUUID().toString() : checked(msg.getMessageId()));
        taskId = msg.getTaskId();
        contextId = msg.getContextId();
        if (taskId != null) body.put("taskId", checked(taskId));
        if (contextId != null) body.put("contextId", checked(contextId));
        if (binding.manifestHash() != null) body.put("manifestHash", binding.manifestHash());
        if (!request.getConsumerTools().isEmpty()) body.put("consumerTools", request.getConsumerTools());
        payload = project.client.transport.writeJson(body);
    }

    String digest() {
        return CrJson.textHash(new String(payload, java.nio.charset.StandardCharsets.UTF_8));
    }

    static String checked(String id) {
        if (id == null || !ID.matcher(id).matches()) throw new IllegalArgumentException("Invalid native message identifier");
        return id;
    }

    private URI uri(String action) {
        return URI.create(project.client.endpoint + project.path() + "/messages:" + action);
    }

    SendMessageResponse send(Duration timeout) {
        var client = project.client;
        var target = uri("send");
        var policy = client.transport.retryPolicy();
        byte[] data;
        for (int attempt = 1; ; attempt++) {
            try {
                data = client.transport.sendBytes("POST", target, client.headers, payload,
                        timeout == null ? client.timeout : timeout, false).body();
                break;
            } catch (CorgiApiException e) {
                project.reject(binding, e);
                if (child || attempt >= policy.getMaxAttempts() || !e.isRetryable()
                        || e.getStatusCode() == 0 && !transientNetworkError(e)) throw e;
                project.awaitRetry(binding, active, taskId != null, policy.delayForAttempt(attempt, e.getRetryAfter()));
            }
        }
        var result = new SendMessageResponse();
        result.setTask(decode(client.transport.readJson(data, JsonNode.class)));
        return result;
    }

    private static boolean transientNetworkError(Throwable error) {
        for (Throwable cause = error.getCause(); cause != null; cause = cause.getCause()) {
            if (cause instanceof javax.net.ssl.SSLException || cause instanceof java.net.ProtocolException
                    || cause instanceof java.net.http.HttpTimeoutException) return false;
            if (cause instanceof java.net.SocketException || cause instanceof java.io.EOFException
                    || cause instanceof java.net.UnknownHostException) return true;
        }
        return false;
    }

    EventStream stream(Duration timeout) {
        var client = project.client;
        var headers = new LinkedHashMap<>(client.headers);
        headers.put("Accept", AgentClient.MEDIA_TYPE_SSE);
        try {
            var response = client.transport.sendStream("POST", uri("stream"), headers,
                    payload, timeout == null ? client.timeout : timeout);
            return client.track(new EventStream(response.body(), client.transport.objectMapper(), this));
        } catch (CorgiApiException e) {
            project.reject(binding, e);
            throw e;
        }
    }

    Task decode(JsonNode node) {
        var task = decodeTask(project.client, node, taskId, contextId);
        project.remember(task.getId(), new Pin(binding, task.getContextId()));
        taskId = task.getId();
        contextId = task.getContextId();
        return task;
    }

    static CorgiApiException invalidResponse() {
        return new CorgiApiException(0, "invalid_response", "Invalid native response", null, false, null);
    }

    static Task decodeTask(CorgiClient client, JsonNode node, String taskId, String contextId) {
        String id = node.path("taskId").asText("");
        String context = node.path("contextId").asText("");
        var status = node.path("status");
        var output = node.get("output");
        if (!node.path("taskId").isTextual() || !ID.matcher(id).matches()
                || !node.path("contextId").isTextual() || !ID.matcher(context).matches()
                || !status.isTextual() || status.asText().isEmpty()
                || output != null && !output.isTextual() && !output.isObject()
                || taskId != null && !taskId.equals(id) || contextId != null && !contextId.equals(context))
            throw invalidResponse();
        var task = new Task();
        task.setId(id);
        task.setContextId(context);
        task.setStatus(new TaskStatus(status.textValue(), null, null));
        task.setOutput(output);
        var mapper = client.transport.objectMapper();
        try {
            if (node.has("executionReceipt")) {
                var receipt = node.get("executionReceipt");
                var version = receipt.path("leaseVersion");
                if (!version.isIntegralNumber() || !version.canConvertToLong() || !id.equals(receipt.path("taskId").textValue()))
                    throw invalidResponse();
                task.setExecutionReceipt(mapper.convertValue(receipt, ExecutionReceipt.class));
            }
            if (node.has("toolCall")) {
                if (!node.get("toolCall").isObject() || !"input_required".equals(task.getState())) throw invalidResponse();
                task.setToolCall(mapper.convertValue(node.get("toolCall"), Task.ToolCall.class));
            }
        } catch (IllegalArgumentException e) {
            throw invalidResponse();
        }
        return task;
    }

    void release(EventStream stream) { project.client.release(stream); }

    void reject(CorgiApiException error) { project.reject(binding, error); }
}
