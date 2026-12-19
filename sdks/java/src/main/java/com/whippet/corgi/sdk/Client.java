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

    public Client(String base, String token) {
        this(base, token, HTTP, Duration.ofSeconds(30));
    }

    public Client(String base, String token, HttpClient http, Duration requestTimeout) {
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

    public record AgentResult(JsonNode data, String etag, boolean notModified) {}

    public static final class ProblemDetail extends IOException {
        public final int status;
        public final String type, title, detail, instance;
        public final JsonNode body;

        private ProblemDetail(int status, JsonNode body) {
            super("HTTP " + status + " " + body.path("title").asText("") + " " + body.path("detail").asText(""));
            this.status = status;
            this.body = body;
            type = body.path("type").asText("about:blank");
            title = body.path("title").asText(null);
            detail = body.path("detail").asText(null);
            instance = body.path("instance").asText(null);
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
        if (status < 200 || status >= 300) throw problem(status, res.body());
        return res;
    }

    private static ProblemDetail problem(int status, byte[] bytes) {
        JsonNode body;
        try { body = JSON.readTree(bytes); }
        catch (IOException invalid) { body = JSON.createObjectNode(); }
        return new ProblemDetail(status, body);
    }

    private JsonNode call(HttpRequest.Builder req, String method, Object body) throws IOException, InterruptedException {
        if (body != null) {
            req.setHeader("Content-Type", req.build().headers().firstValue("A2A-Version").isPresent()
                    ? "application/a2a+json" : "application/json");
            req.method(method, HttpRequest.BodyPublishers.ofByteArray(JSON.writeValueAsBytes(body)));
        }
        var res = execute(req);
        return res.statusCode() == 204 ? null : JSON.readTree(res.body());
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

    private HttpRequest.Builder a2a(JsonNode agent, String path) {
        String prefix = base + "/projects/";
        String alias = "/agents/" + segment(agent.path("alias").asText(""));
        String suffix = alias + "/.well-known/agent-card.json";
        String card = agent.path("cardUrl").asText("");
        if (!card.startsWith(prefix) || !card.endsWith(suffix) || card.length() <= prefix.length() + suffix.length())
            throw new IllegalArgumentException("Untrusted card URL");
        String id = card.substring(prefix.length(), card.length() - suffix.length());
        if (!segment(id).equals(id)) throw new IllegalArgumentException("Invalid project ID");
        return request(project(id) + alias + "/http/v1/" + path)
                .header("A2A-Version", "1.0").header("A2A-Extensions", Receipt.URI);
    }

    public EventStream streamMessage(JsonNode agent, Object body) throws IOException, InterruptedException {
        var req = a2a(agent, "message:stream")
                .header("Accept", "text/event-stream")
                .header("Content-Type", "application/a2a+json")
                .POST(HttpRequest.BodyPublishers.ofByteArray(JSON.writeValueAsBytes(java.util.Objects.requireNonNull(body))));
        var res = http.send(req.build(), HttpResponse.BodyHandlers.ofInputStream());
        if (res.statusCode() < 200 || res.statusCode() >= 300) {
            try (var input = res.body()) {
                throw problem(res.statusCode(), input.readAllBytes());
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
}
