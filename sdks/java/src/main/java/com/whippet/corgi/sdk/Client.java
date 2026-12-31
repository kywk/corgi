package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.io.IOException;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.*;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.Map;
import java.util.stream.Collectors;

public final class Client {
    private static final ObjectMapper JSON = new ObjectMapper();
    private static final HttpClient HTTP = HttpClient.newHttpClient();
    private final String base;
    private final String token;

    private final HttpClient http;
    private final Duration requestTimeout;
    /** Null skips Agent Card verification. */
    private final JsonNode cardKeys;

    public Client(String base, String token) {
        this(base, token, HTTP, Duration.ofSeconds(30));
    }

    public Client(String base, String token, HttpClient http, Duration requestTimeout) {
        this.cardKeys = null;
        if (http.followRedirects() != HttpClient.Redirect.NEVER)
            throw new IllegalArgumentException("Redirects must be disabled");
        if (requestTimeout.isZero() || requestTimeout.isNegative())
            throw new IllegalArgumentException("Timeout must be positive");
        this.http = http;
        this.requestTimeout = requestTimeout;
        URI uri = URI.create(base);
        if (uri.getHost() == null || uri.getUserInfo() != null || uri.getQuery() != null ||
                uri.getFragment() != null || !uri.getScheme().matches("https?"))
            throw new IllegalArgumentException("Invalid gateway URL");
        this.base = base.replaceAll("/+$", "") + "/v1";
        this.token = token;
    }

    private Client(Client other, JsonNode cardKeys) {
        base = other.base;
        token = other.token;
        http = other.http;
        requestTimeout = other.requestTimeout;
        this.cardKeys = cardKeys;
    }

    /**
     * Returns a Client whose getCard, supportsRecovery and getTaskByMessageId throw
     * {@link UnverifiedCardException} unless one of these keys signed the Agent Card. An empty set
     * rejects every card.
     */
    public Client withCardKeys(JsonNode jwks) { return new Client(this, jwks.deepCopy()); }

    public record AgentResult(JsonNode data, String etag, boolean notModified) {}

    public static final class ProblemDetail extends IOException {
        public final int status;
        public final String type, title, detail, instance;
        public final JsonNode body;
        /** Stable name of the reason, or null. */
        public final String code;
        /** Values that detail uses. A missing node when there are none. */
        public final JsonNode params;
        /** How long a 429 or 503 asks to wait, or null. */
        public final Duration retryAfter;

        private ProblemDetail(int status, JsonNode body, HttpHeaders headers) {
            super("HTTP " + status + " " + body.path("title").asText("") + " " + body.path("detail").asText(""));
            this.status = status;
            this.body = body;
            type = body.path("type").asText("about:blank");
            title = body.path("title").asText(null);
            detail = body.path("detail").asText(null);
            instance = body.path("instance").asText(null);
            code = body.path("code").asText(null);
            params = body.path("params");
            retryAfter = headers.firstValue("Retry-After").filter(value -> value.matches("\\d{1,9}"))
                    .map(value -> Duration.ofSeconds(Long.parseLong(value))).orElse(null);
        }
    }

    private static String encode(String value) {
        return URLEncoder.encode(value, StandardCharsets.UTF_8).replace("+", "%20");
    }

    private static String segment(String value) {
        if (value.isBlank() || value.equals(".") || value.equals("..") || value.contains("/") || value.contains("\\"))
            throw new IllegalArgumentException("Invalid path segment");
        return encode(value);
    }

    private static String project(String p) { return "/projects/" + segment(p); }
    private static String children(String p) { return project(p) + "/subprojects"; }

    private HttpRequest.Builder request(String path) {
        var req = HttpRequest.newBuilder(URI.create(base + path)).timeout(requestTimeout);
        if (token != null) req.header("Authorization", "Bearer " + token);
        return req;
    }

    private HttpResponse<byte[]> execute(HttpRequest.Builder req) throws IOException, InterruptedException {
        var res = http.send(req.build(), HttpResponse.BodyHandlers.ofByteArray());
        int status = res.statusCode();
        if (status == 304 && res.request().headers().firstValue("If-None-Match").isPresent()) return res;
        if (status < 200 || status >= 300) throw problem(status, res.body(), res.headers());
        return res;
    }

    private static ProblemDetail problem(int status, byte[] bytes, HttpHeaders headers) {
        JsonNode body;
        try { body = JSON.readTree(bytes); }
        catch (IOException invalid) { body = JSON.createObjectNode(); }
        return new ProblemDetail(status, body, headers);
    }

    private JsonNode call(HttpRequest.Builder req, String method, Object body) throws IOException, InterruptedException {
        var res = exchange(req, method, body);
        return res.statusCode() == 204 ? null : JSON.readTree(res.body());
    }

    private byte[] callRaw(HttpRequest.Builder req, String method, Object body) throws IOException, InterruptedException {
        return StrictJson.requireValid(exchange(req, method, body).body());
    }

    private HttpResponse<byte[]> exchange(HttpRequest.Builder req, String method, Object body)
            throws IOException, InterruptedException {
        if (body != null) {
            req.setHeader("Content-Type", req.build().headers().firstValue("A2A-Version").isPresent()
                    ? "application/a2a+json" : "application/json");
            req.method(method, HttpRequest.BodyPublishers.ofByteArray(JSON.writeValueAsBytes(body)));
        }
        return execute(req);
    }

    public AgentResult listAgents(String p, String etag) throws IOException, InterruptedException {
        return listAgents(p, etag, null);
    }

    public AgentResult listAgents(String p, String etag, String cursor) throws IOException, InterruptedException {
        var req = request(project(p) + "/agents" + (cursor == null || cursor.isEmpty() ? "" : "?cursor=" + encode(cursor)));
        if (etag != null && !etag.isEmpty()) req.header("If-None-Match", etag);
        var res = execute(req);
        boolean cached = res.statusCode() == 304;
        return new AgentResult(cached ? null : JSON.readTree(res.body()), res.headers().firstValue("ETag").orElse(null), cached);
    }

    public JsonNode getAgent(String p, String alias) throws IOException, InterruptedException {
        return call(request(project(p) + "/agents/" + segment(alias)), "GET", null);
    }

    public JsonNode fetchJWKS() throws IOException, InterruptedException {
        return call(request("/.well-known/jwks.json"), "GET", null);
    }

    public JsonNode listSubprojects(String p, Map<String, String> filters) throws IOException, InterruptedException {
        String query = filters.entrySet().stream().map(e -> encode(e.getKey()) + "=" + encode(e.getValue()))
                .collect(Collectors.joining("&"));
        return call(request(children(p) + (query.isEmpty() ? "" : "?" + query)), "GET", null);
    }

    /**
     * Sends the request at most once. When the connection drops after sending, the outcome is
     * unknown. Retry with the same key, or look the subproject up by externalProjectId first.
     */
    public JsonNode createSubproject(String p, String externalProjectId, String name, String key)
            throws IOException, InterruptedException {
        if (key.isBlank()) throw new IllegalArgumentException("Missing Idempotency-Key");
        return call(request(children(p)).header("Idempotency-Key", key), "POST",
                Map.of("externalProjectId", externalProjectId, "name", name));
    }

    public JsonNode getSubproject(String p, String id) throws IOException, InterruptedException {
        return call(request(children(p) + "/" + segment(id)), "GET", null);
    }

    public JsonNode updateSubproject(String p, String id, String name, long revision) throws IOException, InterruptedException {
        return call(request(children(p) + "/" + segment(id)), "PATCH", Map.of("name", name, "revision", revision));
    }

    public JsonNode archiveSubproject(String p, String id, String reason, long revision) throws IOException, InterruptedException {
        return call(request(children(p) + "/" + segment(id) + "/archive"), "POST", Map.of("reason", reason, "revision", revision));
    }

    public static void revokeAllClientKeys(String base, String session, String workspace, String client, String reason)
            throws IOException, InterruptedException {
        if (session.isBlank() || session.matches(".*[;\\s].*")) throw new IllegalArgumentException("Invalid session");
        var admin = new Client(base, null);
        var req = admin.request("/admin/workspaces/" + segment(workspace) + "/access-clients/" + segment(client) + "/revoke-all");
        admin.call(req.header("Cookie", "gateway_admin_session=" + session), "POST", Map.of("reason", reason));
    }

    private String agentPath(JsonNode agent) {
        String prefix = base + "/projects/";
        String alias = "/agents/" + segment(agent.path("alias").asText(""));
        String suffix = alias + "/.well-known/agent-card.json";
        String card = agent.path("cardUrl").asText("");
        if (!card.startsWith(prefix) || !card.endsWith(suffix) || card.length() <= prefix.length() + suffix.length())
            throw new IllegalArgumentException("Untrusted card URL");
        String id = card.substring(prefix.length(), card.length() - suffix.length());
        if (!segment(id).equals(id)) throw new IllegalArgumentException("Invalid project ID");
        return project(id) + alias;
    }

    private HttpRequest.Builder a2a(JsonNode agent, String path) {
        return request(agentPath(agent) + "/http/v1/" + path)
                .header("A2A-Version", "1.0").header("A2A-Extensions", Receipt.URI + ", " + Resources.URI + ", " + Usage.URI);
    }

    private static final String RECOVERY = "https://corgi.internal/ext/recovery/v1";

    private HttpRequest.Builder cardRequest(JsonNode agent) {
        return request(agentPath(agent) + "/.well-known/agent-card.json");
    }

    /**
     * Returns the exact bytes of the Agent Card. After {@link #withCardKeys}, throws
     * {@link UnverifiedCardException} unless the card passes {@link Card#verify}.
     */
    public byte[] getCard(JsonNode agent) throws IOException, InterruptedException {
        byte[] card = execute(cardRequest(agent)).body();
        if (cardKeys != null && !Card.verify(card, cardKeys)) throw new UnverifiedCardException();
        return StrictJson.requireValid(card);
    }

    public boolean supportsRecovery(JsonNode agent) throws IOException, InterruptedException {
        var card = cardKeys == null ? call(cardRequest(agent), "GET", null) : JSON.readTree(getCard(agent));
        if (card == null) return false;
        var extensions = card.at("/capabilities/extensions");
        if (!extensions.isArray()) return false;
        for (var extension : extensions) {
            var lookup = extension.at("/params/lookupByMessageId");
            if (RECOVERY.equals(extension.path("uri").textValue()) && lookup.isBoolean() && lookup.booleanValue()
                    && "taskLifetime".equals(extension.at("/params/retention").textValue())) return true;
        }
        return false;
    }

    /** Returns null when acceptance is unknown. */
    public JsonNode getTaskByMessageId(JsonNode agent, String messageId) throws IOException, InterruptedException {
        requireMessageId(messageId);
        JsonNode target = agent.deepCopy();
        if (!supportsRecovery(target)) throw new IOException("Recovery v1 unsupported");
        return lookupMessage(target, messageId);
    }

    /**
     * Same as getTaskByMessageId without reading the Agent Card, so it also works while the alias is
     * paused and serves no card. It never verifies the card, even after {@link #withCardKeys}. Use it
     * to reconcile messages sent to an Agent that you already know to support recovery/v1. A Gateway
     * that does not echo the extension causes an exception, never null.
     */
    public JsonNode recoverTask(JsonNode agent, String messageId) throws IOException, InterruptedException {
        requireMessageId(messageId);
        return lookupMessage(agent, messageId);
    }

    private static void requireMessageId(String id) {
        if (id == null || id.isEmpty() || !StandardCharsets.UTF_8.newEncoder().canEncode(id))
            throw new IllegalArgumentException("Invalid message ID");
    }

    private JsonNode lookupMessage(JsonNode agent, String messageId) throws IOException, InterruptedException {
        String encoded = java.util.Base64.getUrlEncoder().withoutPadding()
                .encodeToString(messageId.getBytes(StandardCharsets.UTF_8));
        var response = execute(a2a(agent, "tasks?pageSize=1").setHeader("A2A-Extensions", RECOVERY)
                .header("Corgi-Message-Id", encoded));
        var headers = response.headers();
        boolean echoed = headers.allValues("A2A-Extensions").stream()
                .flatMap(value -> java.util.Arrays.stream(value.split(","))).map(String::trim).anyMatch(RECOVERY::equals);
        var lookup = String.join(",", headers.allValues("Corgi-Lookup"));
        var tasks = JSON.readTree(response.body()).path("tasks");
        if (!echoed || !tasks.isArray()) throw new IOException("Incomplete recovery response");
        if ("unknown".equals(lookup) && tasks.isEmpty()) return null;
        if ("found".equals(lookup) && tasks.size() == 1 && tasks.get(0).path("id").isTextual()) {
            segment(tasks.get(0).path("id").textValue());
            return tasks.get(0);
        }
        throw new IOException("Inconsistent recovery response");
    }

    public EventStream streamMessage(JsonNode agent, Object body) throws IOException, InterruptedException {
        return stream(a2a(agent, "message:stream"), body);
    }

    public EventStream subscribeToTask(JsonNode agent, String id) throws IOException, InterruptedException {
        return stream(a2a(agent, "tasks/" + segment(id) + ":subscribe"), Map.of());
    }

    private EventStream stream(HttpRequest.Builder builder, Object body) throws IOException, InterruptedException {
        var req = builder
                .header("Accept", "text/event-stream")
                .header("Content-Type", "application/a2a+json")
                .POST(HttpRequest.BodyPublishers.ofByteArray(JSON.writeValueAsBytes(java.util.Objects.requireNonNull(body))));
        var res = http.send(req.build(), HttpResponse.BodyHandlers.ofInputStream());
        if (res.statusCode() < 200 || res.statusCode() >= 300) {
            try (var input = res.body()) {
                throw problem(res.statusCode(), input.readAllBytes(), res.headers());
            }
        }
        return new EventStream(res.body(), JSON);
    }

    public JsonNode sendMessage(JsonNode agent, Object body) throws IOException, InterruptedException {
        return call(a2a(agent, "message:send"), "POST", java.util.Objects.requireNonNull(body));
    }

    public JsonNode getTask(JsonNode agent, String id) throws IOException, InterruptedException {
        return call(a2a(agent, "tasks/" + segment(id)), "GET", null);
    }

    public JsonNode cancelTask(JsonNode agent, String id) throws IOException, InterruptedException {
        return call(a2a(agent, "tasks/" + segment(id) + ":cancel"), "POST", Map.of());
    }

    /** Same request as sendMessage, returning the exact response bytes. */
    public byte[] sendMessageRaw(JsonNode agent, Object body) throws IOException, InterruptedException {
        return callRaw(a2a(agent, "message:send"), "POST", java.util.Objects.requireNonNull(body));
    }

    /** Same request as getTask, returning the exact response bytes. */
    public byte[] getTaskRaw(JsonNode agent, String id) throws IOException, InterruptedException {
        return callRaw(a2a(agent, "tasks/" + segment(id)), "GET", null);
    }

    /** Same request as cancelTask, returning the exact response bytes. */
    public byte[] cancelTaskRaw(JsonNode agent, String id) throws IOException, InterruptedException {
        return callRaw(a2a(agent, "tasks/" + segment(id) + ":cancel"), "POST", Map.of());
    }
}
