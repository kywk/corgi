package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import java.io.InputStream;
import java.net.URI;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.UUID;

/**
 * Execution-plane client for a Corgi requirement or an independent A2A agent.
 */
public final class AgentClient {
    public static final String A2A_VERSION = "1.0";
    public static final String MEDIA_TYPE_A2A_JSON = "application/a2a+json";
    public static final String MEDIA_TYPE_SSE = "text/event-stream";

    private static final byte[] EMPTY_JSON_OBJECT = "{}".getBytes(StandardCharsets.UTF_8);

    private final ProjectClient project;
    private final String alias;
    private final URI cardUri;
    private volatile URI httpBaseUri;
    private final TokenProvider tokenProvider;
    private final HttpTransport transport;
    private final Duration pollInterval;
    private final HttpTransport.Sleeper sleeper;

    AgentClient(
            URI cardUri,
            URI httpBaseUri,
            TokenProvider tokenProvider,
            HttpTransport transport,
            Duration pollInterval,
            HttpTransport.Sleeper sleeper) {
        if (cardUri == null && httpBaseUri == null) {
            throw new IllegalArgumentException("Either cardUri or httpBaseUri must be provided");
        }
        this.project = null;
        this.alias = null;
        this.cardUri = cardUri;
        this.httpBaseUri = httpBaseUri;
        this.tokenProvider = tokenProvider;
        this.transport = transport;
        this.pollInterval = pollInterval != null ? pollInterval : Duration.ofMillis(500);
        this.sleeper = sleeper != null ? sleeper : d -> Thread.sleep(d.toMillis());
    }

    AgentClient(ProjectClient project, String alias) {
        this.project = project;
        this.alias = alias;
        this.transport = project.client.transport;
        this.tokenProvider = project.client.token;
        this.pollInterval = Duration.ofMillis(500);
        this.sleeper = d -> Thread.sleep(d.toMillis());
        this.cardUri = null;
    }

    private String agentBase() {
        return project.client.endpoint + project.path() + "/agents/" + UrlGuard.encodePathSegment(alias);
    }

    public Status status() {
        if (project == null) throw new IllegalStateException("Availability requires a Corgi project");
        return project.status(alias);
    }

    public boolean isAvailable() { return status().available(); }

    public boolean waitUntilReady(Duration timeout) throws InterruptedException {
        if (project == null) throw new IllegalStateException("Availability requires a Corgi project");
        return project.await(alias, timeout, true);
    }

    public boolean isOnline() { return "online".equals(status().online()); }
    public boolean isReady() { return status().ready(); }
    public boolean waitUntilAvailable(Duration timeout) throws InterruptedException {
        return bound().await(alias, timeout, false);
    }
    public void refresh() throws InterruptedException { bound().refresh(); }
    public AgentInfo info() {
        var s = status();
        return new AgentInfo(s.projectId(), alias, s.bindingId(), s.bindingRevision(),
                s.activeRevision(), s.desiredRevision(), s.pendingApproval());
    }
    public Capabilities capabilities() { return bound().capabilities(alias); }
    public AutoCloseable subscribe(java.util.function.Consumer<StatusEvent> callback) {
        return bound().subscribe(event -> {
            if (alias.equals(event.name())) callback.accept(event);
        });
    }
    private ProjectClient bound() {
        if (project == null) throw new IllegalStateException("Requires a Corgi project");
        return project;
    }

    public SendMessageResponse send(String text) { return sendMessage(SendMessageRequest.ofText(text)); }

    public URI getCardUri() {
        return project == null ? cardUri : URI.create(agentBase() + "/.well-known/agent-card.json");
    }

    public URI getHttpBaseUri() {
        return project == null ? httpBaseUri : URI.create(agentBase() + "/http");
    }

    public AgentCard discoverCard() {
        return discoverCard(RequestOptions.defaults());
    }

    /**
     * Fetches and validates the Agent Card. Sends Bearer + Accept: application/json without A2A-Version,
     * and enforces HTTPS + same-origin for the A2A 1.0 HTTP+JSON interface URL.
     */
    public AgentCard discoverCard(RequestOptions opts) {
        URI cardUri = getCardUri();
        if (cardUri == null) {
            throw new IllegalStateException("Cannot discover Agent Card: this AgentClient was created without a cardUrl");
        }
        RequestOptions effectiveOpts = opts != null ? opts : RequestOptions.defaults();
        Map<String, String> headers = new LinkedHashMap<>();
        headers.put("Accept", "application/json");
        applyBearerAuth(headers, effectiveOpts);

        HttpResponse<byte[]> response = sendBytes(
                "GET",
                cardUri,
                headers,
                null,
                effectiveOpts.getTimeout(),
                true);

        AgentCard card = transport.readJson(response.body(), AgentCard.class);
        URI discoveredHttpBase = extractAndValidateHttpInterface(card, cardUri);
        if (project != null && !getHttpBaseUri().equals(discoveredHttpBase))
            throw new SecurityException("Agent Card changed project or alias");
        this.httpBaseUri = discoveredHttpBase;
        return card;
    }

    private static void checkProjectCredential(RequestOptions opts) {
        if (opts.getToken() != null || opts.getTokenProvider() != null)
            throw new IllegalArgumentException("Cannot override a project credential");
    }

    private NativeMessage nativeMessage(SendMessageRequest req, RequestOptions opts) {
        checkProjectCredential(opts);
        return project.prepare(alias, req);
    }

    public SendMessageResponse sendMessage(SendMessageRequest req) {
        return sendMessage(req, RequestOptions.defaults());
    }

    /**
     * Uses project messages:send or independent A2A message:send.
     * Generates a UUID v4 {@code messageId} if missing and reuses it across retries for idempotency.
     */
    public SendMessageResponse sendMessage(SendMessageRequest req, RequestOptions opts) {
        if (req == null || req.getMessage() == null) {
            throw new IllegalArgumentException("SendMessageRequest and its message must not be null");
        }
        RequestOptions effectiveOpts = opts != null ? opts : RequestOptions.defaults();
        if (project != null) return nativeMessage(req, effectiveOpts).send(effectiveOpts.getTimeout());
        URI base = resolveHttpBaseUri(effectiveOpts);
        SendMessageRequest normalized = ensureMessageId(req);
        byte[] payload = transport.writeJson(normalized);

        Map<String, String> headers = a2aJsonHeaders(effectiveOpts, true);
        URI target = appendPath(base, "/message:send");
        HttpResponse<byte[]> response = sendBytes(
                "POST",
                target,
                headers,
                payload,
                effectiveOpts.getTimeout(),
                true);
        return transport.readJson(response.body(), SendMessageResponse.class);
    }

    public Task sendAndWait(SendMessageRequest req) {
        return sendAndWait(req, RequestOptions.defaults());
    }

    /**
     * Corgi returns the last native stream task. Independent A2A sends a message and polls {@link #getTask(String, RequestOptions)} with backoff while the task
     * remains in {@code TASK_STATE_SUBMITTED} or {@code TASK_STATE_WORKING}, stopping at
     * {@code TASK_STATE_INPUT_REQUIRED}, {@code TASK_STATE_AUTH_REQUIRED}, or any terminal state.
     */
    public Task sendAndWait(SendMessageRequest req, RequestOptions opts) {
        RequestOptions effectiveOpts = opts != null ? opts : RequestOptions.defaults();
        if (project != null) {
            try (var events = streamMessage(req, effectiveOpts)) {
                Task last = null;
                for (var event : events) last = event.getTask();
                if (last == null) throw new CorgiApiException(0, "missing_task", "Empty native stream", null, false, null);
                return last;
            } catch (java.io.IOException e) {
                throw new CorgiApiException(0, "stream_read_error", "Cannot close stream", null, false, null, e);
            }
        }
        SendMessageResponse sent = sendMessage(req, effectiveOpts);
        Task task = sent.getTask();
        if (task == null) {
            throw new CorgiApiException(0, "missing_task", "sendMessage response did not include a task", null, false, null);
        }

        Duration currentDelay = pollInterval;
        Duration maxPollDelay = Duration.ofMillis(Math.max(pollInterval.toMillis() * 8L, 5000L));

        while (TaskState.isPending(task.getState())) {
            sleepPoll(currentDelay);
            task = getTask(task.getId(), effectiveOpts);
            long nextMs = Math.min(Math.round(currentDelay.toMillis() * 1.5), maxPollDelay.toMillis());
            currentDelay = Duration.ofMillis(Math.max(1L, nextMs));
        }
        return task;
    }

    public EventStream streamMessage(SendMessageRequest req) {
        return streamMessage(req, RequestOptions.defaults());
    }

    /**
     * Streams project messages:stream tasks or independent A2A message:stream events without retries.
     */
    public EventStream streamMessage(SendMessageRequest req, RequestOptions opts) {
        if (req == null || req.getMessage() == null) {
            throw new IllegalArgumentException("SendMessageRequest and its message must not be null");
        }
        RequestOptions effectiveOpts = opts != null ? opts : RequestOptions.defaults();
        if (project != null) return nativeMessage(req, effectiveOpts).stream(effectiveOpts.getTimeout());
        URI base = resolveHttpBaseUri(effectiveOpts);
        SendMessageRequest normalized = ensureMessageId(req);
        byte[] payload = transport.writeJson(normalized);

        Map<String, String> headers = a2aStreamHeaders(effectiveOpts);
        URI target = appendPath(base, "/message:stream");
        HttpResponse<InputStream> response = sendStream(
                "POST",
                target,
                headers,
                payload,
                effectiveOpts.getTimeout());
        return new EventStream(response.body(), transport.objectMapper());
    }

    private Task nativeTask(String taskId, RequestOptions opts, boolean cancel) {
        checkProjectCredential(opts);
        var client = project.client;
        var target = URI.create(client.endpoint + project.path() + "/requirements/" + UrlGuard.encodePathSegment(alias)
                + "/tasks/" + UrlGuard.encodePathSegment(NativeMessage.checked(taskId)) + (cancel ? ":cancel" : ""));
        var response = sendBytes(cancel ? "POST" : "GET", target, client.headers, cancel ? EMPTY_JSON_OBJECT : null,
                opts.getTimeout() == null ? client.timeout : opts.getTimeout(), !cancel);
        if (response.statusCode() != 200) throw NativeMessage.invalidResponse();
        return NativeMessage.decodeTask(client, transport.readJson(response.body(), JsonNode.class), taskId, null);
    }

    public Task getTask(String taskId) {
        return getTask(taskId, RequestOptions.defaults());
    }

    public Task getTask(String taskId, RequestOptions opts) {
        RequestOptions effectiveOpts = opts != null ? opts : RequestOptions.defaults();
        if (project != null) return nativeTask(taskId, effectiveOpts, false);
        URI base = resolveHttpBaseUri(effectiveOpts);
        URI target = appendPath(base, "/tasks/" + UrlGuard.encodePathSegment(taskId));
        Map<String, String> headers = a2aJsonHeaders(effectiveOpts, false);

        HttpResponse<byte[]> response = sendBytes(
                "GET",
                target,
                headers,
                null,
                effectiveOpts.getTimeout(),
                true);
        return transport.readJson(response.body(), Task.class);
    }

    public TaskListPage listTasks(ListTasksQuery query) {
        return listTasks(query, RequestOptions.defaults());
    }

    public TaskListPage listTasks(ListTasksQuery query, RequestOptions opts) {
        RequestOptions effectiveOpts = opts != null ? opts : RequestOptions.defaults();
        URI base = resolveHttpBaseUri(effectiveOpts);
        StringBuilder path = new StringBuilder("/tasks");
        if (query != null) {
            StringBuilder qs = new StringBuilder();
            appendQuery(qs, "contextId", query.getContextId());
            appendQuery(qs, "status", query.getStatus());
            if (query.getPageSize() != null) {
                appendQuery(qs, "pageSize", query.getPageSize().toString());
            }
            appendQuery(qs, "pageToken", query.getPageToken());
            if (query.getHistoryLength() != null) {
                appendQuery(qs, "historyLength", query.getHistoryLength().toString());
            }
            if (query.getIncludeArtifacts() != null) {
                appendQuery(qs, "includeArtifacts", query.getIncludeArtifacts().toString());
            }
            if (qs.length() > 0) {
                path.append('?').append(qs);
            }
        }
        URI target = appendPath(base, path.toString());
        Map<String, String> headers = a2aJsonHeaders(effectiveOpts, false);

        HttpResponse<byte[]> response = sendBytes(
                "GET",
                target,
                headers,
                null,
                effectiveOpts.getTimeout(),
                true);
        return transport.readJson(response.body(), TaskListPage.class);
    }

    public SendMessageResponse resumeInput(String taskId, String contextId, Map<String, Object> data) {
        return resumeInput(taskId, contextId, data, RequestOptions.defaults());
    }

    /**
     * Resumes a task in {@code TASK_STATE_INPUT_REQUIRED} using the original {@code taskId} and
     * {@code contextId} with a freshly generated UUID v4 {@code messageId} and a single data part.
     */
    public SendMessageResponse resumeInput(
            String taskId,
            String contextId,
            Map<String, Object> data,
            RequestOptions opts) {
        if (taskId == null || taskId.isBlank()) {
            throw new IllegalArgumentException("taskId must not be blank");
        }
        if (contextId == null || contextId.isBlank()) {
            throw new IllegalArgumentException("contextId must not be blank");
        }
        if (data == null) {
            throw new IllegalArgumentException("data must not be null");
        }
        Message message = Message.builder()
                .messageId(UUID.randomUUID().toString())
                .role(Message.ROLE_USER)
                .taskId(taskId)
                .contextId(contextId)
                .parts(List.of(Part.data(data)))
                .build();
        SendMessageRequest request = SendMessageRequest.builder()
                .message(message)
                .build();
        return sendMessage(request, opts);
    }

    public Task cancelTask(String taskId) {
        return cancelTask(taskId, RequestOptions.defaults());
    }

    public Task cancelTask(String taskId, RequestOptions opts) {
        RequestOptions effectiveOpts = opts != null ? opts : RequestOptions.defaults();
        if (project != null) return nativeTask(taskId, effectiveOpts, true);
        URI base = resolveHttpBaseUri(effectiveOpts);
        URI target = appendPath(base, "/tasks/" + UrlGuard.encodePathSegment(taskId) + ":cancel");
        Map<String, String> headers = a2aJsonHeaders(effectiveOpts, true);

        HttpResponse<byte[]> response = sendBytes(
                "POST",
                target,
                headers,
                EMPTY_JSON_OBJECT,
                effectiveOpts.getTimeout(),
                false);
        return transport.readJson(response.body(), Task.class);
    }

    public EventStream subscribeTask(String taskId) {
        return subscribeTask(taskId, RequestOptions.defaults());
    }

    public EventStream subscribeTask(String taskId, RequestOptions opts) {
        RequestOptions effectiveOpts = opts != null ? opts : RequestOptions.defaults();
        URI base = resolveHttpBaseUri(effectiveOpts);
        URI target = appendPath(base, "/tasks/" + UrlGuard.encodePathSegment(taskId) + ":subscribe");
        Map<String, String> headers = a2aStreamHeaders(effectiveOpts);

        HttpResponse<InputStream> response = sendStream(
                "POST",
                target,
                headers,
                EMPTY_JSON_OBJECT,
                effectiveOpts.getTimeout());
        return new EventStream(response.body(), transport.objectMapper());
    }

    public ArtifactDownload downloadArtifact(String downloadUrl) {
        return downloadArtifact(downloadUrl, RequestOptions.defaults());
    }

    /**
     * Downloads a protected artifact after validating same-origin and HTTPS, preserving signed query parameters,
     * and attaching a single Authorization: Bearer header without following redirects.
     */
    public ArtifactDownload downloadArtifact(String downloadUrl, RequestOptions opts) {
        RequestOptions effectiveOpts = opts != null ? opts : RequestOptions.defaults();
        URI trustedOrigin = getHttpBaseUri() != null ? getHttpBaseUri() : cardUri;
        URI target = UrlGuard.parseAndValidate(downloadUrl, transport.isAllowInsecureHttp());
        UrlGuard.validateSameOrigin(trustedOrigin, target, transport.isAllowInsecureHttp());
        if (project != null) {
            String expectedPath = URI.create(project.client.endpoint + "/artifacts/download").getRawPath();
            String query = target.getRawQuery();
            int matches = 0;
            if (query != null) {
                for (String item : query.split("&")) {
                    String[] pair = item.split("=", 2);
                    if (!java.net.URLDecoder.decode(pair[0], StandardCharsets.UTF_8).equals("project")) continue;
                    if (pair.length != 2 || !pair[1].equals(project.id()))
                        throw new SecurityException("Artifact URL outside bound project");
                    matches++;
                }
            }
            if (!expectedPath.equals(target.getRawPath()) || matches != 1)
                throw new SecurityException("Invalid project artifact URL");
        }

        Map<String, String> headers = new LinkedHashMap<>();
        applyBearerAuth(headers, effectiveOpts);

        HttpResponse<byte[]> response = sendBytes(
                "GET",
                target,
                headers,
                null,
                effectiveOpts.getTimeout(),
                true);

        String contentType = response.headers().firstValue("Content-Type").orElse(null);
        String contentDisposition = response.headers().firstValue("Content-Disposition").orElse(null);
        return new ArtifactDownload(response.body(), contentType, contentDisposition);
    }

    private HttpResponse<byte[]> sendBytes(String method, URI uri, Map<String, String> headers,
                                           byte[] body, Duration timeout, boolean retry) {
        try {
            return transport.sendBytes(method, uri, headers, body, timeout, retry, () -> {
                if (project != null) project.require();
            });
        } catch (CorgiApiException e) {
            if (project != null) project.reject(null, e);
            throw e;
        }
    }

    private HttpResponse<InputStream> sendStream(String method, URI uri, Map<String, String> headers,
                                                 byte[] body, Duration timeout) {
        if (project != null) project.require();
        try {
            return transport.sendStream(method, uri, headers, body, timeout);
        } catch (CorgiApiException e) {
            if (project != null) project.reject(null, e);
            throw e;
        }
    }

    private URI resolveHttpBaseUri(RequestOptions opts) {
        URI base = getHttpBaseUri();
        if (base != null) {
            return base;
        }
        discoverCard(opts);
        return this.httpBaseUri;
    }

    private URI extractAndValidateHttpInterface(AgentCard card, URI expectedOrigin) {
        if (card == null || card.getSupportedInterfaces().isEmpty()) {
            throw new CorgiApiException(0, "invalid_agent_card", "Agent Card has no supportedInterfaces", null, false, null);
        }
        for (AgentCard.AgentInterface iface : card.getSupportedInterfaces()) {
            if (iface == null) {
                continue;
            }
            if (A2A_VERSION.equals(iface.getProtocolVersion())
                    && "HTTP+JSON".equals(iface.getProtocolBinding())) {
                String rawUrl = iface.getUrl();
                URI candidate = UrlGuard.parseAndValidate(rawUrl, transport.isAllowInsecureHttp());
                UrlGuard.validateSameOrigin(expectedOrigin, candidate, transport.isAllowInsecureHttp());
                return URI.create(UrlGuard.stripTrailingSlashes(candidate.toString()));
            }
        }
        throw new CorgiApiException(
                0,
                "unsupported_interface",
                "Agent Card does not advertise a valid A2A 1.0 HTTP+JSON interface",
                null,
                false,
                null);
    }

    private SendMessageRequest ensureMessageId(SendMessageRequest req) {
        Message msg = req.getMessage();
        if (msg.getMessageId() != null && !msg.getMessageId().isBlank()) {
            if (msg.getRole() == null || msg.getRole().isBlank()) {
                return req.withMessage(msg.withMessageId(msg.getMessageId()));
            }
            return req;
        }
        String generatedId = UUID.randomUUID().toString();
        return req.withMessage(msg.withMessageId(generatedId));
    }

    private Map<String, String> a2aJsonHeaders(RequestOptions opts, boolean withContentType) {
        Map<String, String> headers = new LinkedHashMap<>();
        headers.put("A2A-Version", A2A_VERSION);
        headers.put("Accept", MEDIA_TYPE_A2A_JSON);
        if (withContentType) {
            headers.put("Content-Type", MEDIA_TYPE_A2A_JSON);
        }
        applyBearerAuth(headers, opts);
        return headers;
    }

    private Map<String, String> a2aStreamHeaders(RequestOptions opts) {
        Map<String, String> headers = new LinkedHashMap<>();
        headers.put("A2A-Version", A2A_VERSION);
        headers.put("Content-Type", MEDIA_TYPE_A2A_JSON);
        headers.put("Accept", MEDIA_TYPE_SSE);
        applyBearerAuth(headers, opts);
        return headers;
    }

    private void applyBearerAuth(Map<String, String> headers, RequestOptions opts) {
        if (project != null) checkProjectCredential(opts);
        String token = opts.resolveToken(tokenProvider);
        if (token != null && !token.isBlank()) {
            headers.put("Authorization", "Bearer " + token);
        }
    }

    private static URI appendPath(URI base, String suffix) {
        String cleanBase = UrlGuard.stripTrailingSlashes(base.toString());
        return URI.create(cleanBase + suffix);
    }

    private static void appendQuery(StringBuilder qs, String key, String value) {
        if (value == null || value.isEmpty()) {
            return;
        }
        if (qs.length() > 0) {
            qs.append('&');
        }
        qs.append(UrlGuard.encodeQueryParam(key))
                .append('=')
                .append(UrlGuard.encodeQueryParam(value));
    }

    private void sleepPoll(Duration delay) {
        if (delay == null || delay.isZero() || delay.isNegative()) {
            return;
        }
        try {
            sleeper.sleep(delay);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new CorgiApiException(0, "interrupted", "Polling interrupted", null, false, null, e);
        }
    }
}
