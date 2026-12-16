package com.whippet.corgi.sdk.admin;

import com.whippet.corgi.sdk.HttpTransport;
import com.whippet.corgi.sdk.RequestOptions;
import com.whippet.corgi.sdk.RetryPolicy;
import com.whippet.corgi.sdk.StaticTokenProvider;
import com.whippet.corgi.sdk.TokenProvider;
import com.whippet.corgi.sdk.Subproject;
import java.time.Instant;
import com.whippet.corgi.sdk.UrlGuard;

import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * Isolated administration-plane client for Corgi consumer registration, Workspace API key governance,
 * and production key request approval workflows.
 *
 * <p>Supports Bearer token authentication (bootstrap / automation) and Session Cookie authentication
 * ({@code gateway_admin_session} via {@link #loginWithToken(String)} or {@link #loginWithLdap(String, String)}).
 */
public final class CorgiAdminClient {
    public static final String SESSION_COOKIE_NAME = "gateway_admin_session";
    private static final byte[] EMPTY_JSON_OBJECT = "{}".getBytes(StandardCharsets.UTF_8);

    private final URI baseUri;
    private final TokenProvider tokenProvider;
    private final String origin;
    private final HttpTransport transport;
    private volatile String sessionCookie;

    private CorgiAdminClient(Builder builder) {
        if (builder.baseUrl == null || builder.baseUrl.isBlank()) {
            throw new IllegalArgumentException("baseUrl must not be blank");
        }
        URI validated = UrlGuard.parseAndValidate(builder.baseUrl, builder.allowInsecureHttp);
        this.baseUri = URI.create(UrlGuard.stripTrailingSlashes(validated.toString()));
        this.tokenProvider = builder.tokenProvider;
        this.origin = builder.origin != null && !builder.origin.isBlank() ? builder.origin.trim() : null;
        this.transport = new HttpTransport(builder.httpClient, builder.retryPolicy, builder.allowInsecureHttp);
    }

    public static Builder builder() {
        return new Builder();
    }

    public String getSessionCookie() {
        return sessionCookie;
    }

    // ---- Session & Login ----

    public AdminSession loginWithToken(String adminToken) {
        return loginWithToken(adminToken, null, RequestOptions.defaults());
    }

    public AdminSession loginWithToken(String adminToken, String reason) {
        return loginWithToken(adminToken, reason, RequestOptions.defaults());
    }

    public AdminSession loginWithToken(String adminToken, String reason, RequestOptions opts) {
        if (adminToken == null || adminToken.isBlank()) {
            throw new IllegalArgumentException("adminToken must not be blank");
        }
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("admin_token", adminToken);
        if (reason != null && !reason.isBlank()) {
            body.put("reason", reason);
        }
        HttpResponse<byte[]> response = sendJson(
                "POST",
                "/v1/admin/session",
                transport.writeJson(body),
                opts,
                false,
                false);
        captureSessionCookie(response);
        return transport.readJson(response.body(), AdminSession.class);
    }

    public AdminSession loginWithLdap(String username, String password) {
        return loginWithLdap(username, password, RequestOptions.defaults());
    }

    public AdminSession loginWithLdap(String username, String password, RequestOptions opts) {
        if (username == null || username.isBlank()) {
            throw new IllegalArgumentException("username must not be blank");
        }
        if (password == null || password.isEmpty()) {
            throw new IllegalArgumentException("password must not be empty");
        }
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("username", username);
        body.put("password", password);
        HttpResponse<byte[]> response = sendJson(
                "POST",
                "/v1/admin/session/ldap",
                transport.writeJson(body),
                opts,
                false,
                false);
        captureSessionCookie(response);
        return transport.readJson(response.body(), AdminSession.class);
    }

    public AdminSession getSession() {
        return getSession(RequestOptions.defaults());
    }

    public AdminSession getSession(RequestOptions opts) {
        HttpResponse<byte[]> response = sendJson("GET", "/v1/admin/session", null, opts, true, true);
        return transport.readJson(response.body(), AdminSession.class);
    }

    public void logout() {
        logout(RequestOptions.defaults());
    }

    public void logout(RequestOptions opts) {
        HttpResponse<byte[]> response = sendJson("DELETE", "/v1/admin/session", null, opts, true, false);
        captureSessionCookie(response);
        this.sessionCookie = null;
    }

    // ---- Consumers ----

    public List<ConsumerView> listConsumers(String workspaceId, String projectId) {
        return listConsumers(workspaceId, projectId, RequestOptions.defaults());
    }

    public List<ConsumerView> listConsumers(String workspaceId, String projectId, RequestOptions opts) {
        String path = projectPath(workspaceId, projectId) + "/consumers";
        HttpResponse<byte[]> response = sendJson("GET", path, null, opts, true, true);
        ConsumersEnvelope envelope = transport.readJson(response.body(), ConsumersEnvelope.class);
        return envelope != null && envelope.consumers != null ? envelope.consumers : Collections.emptyList();
    }

    public ConsumerView getConsumer(String workspaceId, String projectId, String consumerId) {
        return getConsumer(workspaceId, projectId, consumerId, RequestOptions.defaults());
    }

    public ConsumerView getConsumer(String workspaceId, String projectId, String consumerId, RequestOptions opts) {
        String path = projectPath(workspaceId, projectId) + "/consumers/" + UrlGuard.encodePathSegment(consumerId);
        HttpResponse<byte[]> response = sendJson("GET", path, null, opts, true, true);
        return transport.readJson(response.body(), ConsumerView.class);
    }

    public ConsumerView putConsumer(String workspaceId, String projectId, String consumerId, ConsumerGrant grant) {
        return putConsumer(workspaceId, projectId, consumerId, grant, RequestOptions.defaults());
    }

    public ConsumerView putConsumer(
            String workspaceId,
            String projectId,
            String consumerId,
            ConsumerGrant grant,
            RequestOptions opts) {
        if (grant == null) {
            throw new IllegalArgumentException("grant must not be null");
        }
        String path = projectPath(workspaceId, projectId) + "/consumers/" + UrlGuard.encodePathSegment(consumerId);
        HttpResponse<byte[]> response = sendJson("PUT", path, transport.writeJson(grant), opts, true, false);
        return transport.readJson(response.body(), ConsumerView.class);
    }

    public record AccessClient(String accessClient, String name, boolean enabled, List<ProjectGrant> grants) {}
    public record AccessClients(List<AccessClient> items, long revision) {}
    public record AccessClientUpdate(String name, boolean enabled, List<ProjectGrant> grants, long revision) {
        public AccessClientUpdate {
            grants = List.copyOf(grants);
            if (grants.stream().map(ProjectGrant::projectId).distinct().count() != grants.size())
                throw new IllegalArgumentException("Duplicate project");
        }
    }
    public record AccessClientResult(String accessClient, String name, boolean enabled,
                                     List<ProjectGrant> grants, long revision) {}

    public record SubprojectClient(String accessClient, String name, boolean createSubproject,
                                   int rateLimit, long revision) {}
    public record ManagedSubproject(String id, String parentProjectId, String externalProjectId, String name,
                                    Subproject.Status status, long revision, int configured, int available,
                                    int total, Subproject.Permissions permissions, String workspaceId,
                                    String accessClient, Instant createdAt, Instant lastUsedAt) {}
    public record SubprojectRejection(Instant at, String code) {}
    public record Subprojects(long revision, int limit, int activeCount, int pendingCount,
                              SubprojectRejection latestRejection,
                              List<SubprojectClient> clients, List<ManagedSubproject> subprojects) {
        public Subprojects {
            clients = List.copyOf(clients);
            subprojects = List.copyOf(subprojects);
        }
    }

    public record SubprojectPolicy(long revision, Integer limit, String accessClient, Boolean createSubproject) {
        public SubprojectPolicy {
            if (revision < 1 || limit != null && limit < 1 || limit == null && accessClient == null
                    || (accessClient == null) != (createSubproject == null)
                    || accessClient != null && accessClient.isBlank())
                throw new IllegalArgumentException("Expected positive revision and limit or a paired client grant");
        }
    }

    public record SubprojectRatePolicy(long revision, int rateLimit) {
        public SubprojectRatePolicy {
            if (revision < 1 || rateLimit < 1)
                throw new IllegalArgumentException("Expected positive revision and rate limit");
        }
    }

    public record SubprojectPolicyResult(long revision, String auditId) {}

    public Subprojects listSubprojects(String ws, String project) {
        return read(projectPath(ws, project) + "/subprojects", Subprojects.class);
    }

    public SubprojectPolicyResult updateSubprojectPolicy(String ws, String project, SubprojectPolicy policy) {
        return write("PATCH", projectPath(ws, project) + "/subproject-policy",
                policy, SubprojectPolicyResult.class, null);
    }

    public SubprojectPolicyResult updateSubprojectRateLimit(String ws, String accessClient, SubprojectRatePolicy policy) {
        var path = workspace(ws) + "/access-clients/" + UrlGuard.encodePathSegment(accessClient) + "/subproject-policy";
        return write("PATCH", path, policy, SubprojectPolicyResult.class, null);
    }

    public record BindingChange(String name, String publicationId, long publicationRevision, boolean enabled) {
        public BindingChange {
            if (name == null || !name.matches("[a-z0-9]+(?:-[a-z0-9]+)*")
                    || publicationId == null || publicationId.isBlank() || publicationRevision < 1)
                throw new IllegalArgumentException("Invalid subproject binding");
        }
    }

    public record BindingPlan(String projectId, long revision, List<BindingChange> bindings) {
        public BindingPlan {
            bindings = List.copyOf(bindings);
            if (projectId == null || !projectId.startsWith("prj_") || revision < 1 || bindings.size() > 100
                    || bindings.stream().map(BindingChange::name).distinct().count() != bindings.size())
                throw new IllegalArgumentException("Invalid subproject plan");
        }
    }

    public record BindingView(String name, String requirementId, long requirementRevision,
                              List<String> skills, boolean enabled, List<String> missing,
                              String bindingId, Long bindingRevision, String publicationId,
                              Long publicationRevision, BindingChange proposed) {
        public BindingView {
            skills = List.copyOf(skills);
            missing = List.copyOf(missing);
        }
    }

    public record LocalPublication(String publicationId, long publicationRevision, String alias, String agentId,
                                   String providerId, String modelId) {}

    public record BindingResult(String projectId, long revision, String previewHash,
                                List<BindingView> bindings, List<LocalPublication> publications, String auditId) {
        public BindingResult {
            bindings = List.copyOf(bindings);
            publications = List.copyOf(publications);
        }
    }

    public BindingResult previewSubprojectBindings(String ws, BindingPlan plan) {
        return write("POST", workspace(ws) + "/subproject-bindings/preview", plan, BindingResult.class, null);
    }

    public BindingResult applySubprojectBindings(String ws, BindingPlan plan, String previewHash) {
        if (plan.bindings().isEmpty() || previewHash == null || !previewHash.matches("sha256:[0-9a-f]{64}"))
            throw new IllegalArgumentException("Expected bindings and preview hash");
        var body = Map.of("projectId", plan.projectId(), "revision", plan.revision(),
                "bindings", plan.bindings(), "previewHash", previewHash);
        return write("POST", workspace(ws) + "/subproject-bindings/apply", body, BindingResult.class, null);
    }

    public record Keys(List<ApiKey> items, long revision,
                       @com.fasterxml.jackson.annotation.JsonProperty("next_cursor") String nextCursor) {}
    public record Requests(List<KeyRequest> items, long revision,
                           @com.fasterxml.jackson.annotation.JsonProperty("next_cursor") String nextCursor) {}
    public record SwitchState(long revision, Boolean enabled, Boolean available, String reason, String alias,
                              List<String> affectedTargets) {}

    private static String workspace(String ws) {
        return "/v1/admin/workspaces/" + UrlGuard.encodePathSegment(ws);
    }

    private static String key(String ws, String lineage) {
        return workspace(ws) + "/api-keys/" + UrlGuard.encodePathSegment(lineage);
    }

    private <T> T read(String path, Class<T> type) {
        return transport.readJson(sendJson("GET", path, null, null, true, true).body(), type);
    }

    private <T> T write(String method, String path, Object data, Class<T> type, RequestOptions opts) {
        if (data == null) throw new IllegalArgumentException("Request body required");
        var response = sendJson(method, path, transport.writeJson(data), opts, true, false);
        return transport.readJson(response.body(), type);
    }

    public AccessClients listAccessClients(String ws) {
        return read(workspace(ws) + "/access-clients", AccessClients.class);
    }

    public AccessClientResult putAccessClient(String ws, String accessClient, AccessClientUpdate update) {
        String path = workspace(ws) + "/access-clients/" + UrlGuard.encodePathSegment(accessClient);
        return write("PUT", path, update, AccessClientResult.class, null);
    }

    public Keys listKeys(String ws) { return listKeys(ws, null); }

    public Keys listKeys(String ws, String cursor) {
        return read(workspace(ws) + "/api-keys" + query(null, cursor), Keys.class);
    }

    public ApiKey getKey(String ws, String lineage) {
        return read(key(ws, lineage), ApiKey.class);
    }

    public IssuedKey createKey(String ws, CreateKeyRequest request) {
        return write("POST", workspace(ws) + "/api-keys", request, IssuedKey.class, null);
    }

    public ApiKey updateKey(String ws, String lineage, UpdateKeyRequest request) {
        return write("PATCH", key(ws, lineage), request, ApiKey.class, null);
    }

    public IssuedKey rotateKey(String ws, String lineage, RotateKeyRequest request) {
        return write("POST", key(ws, lineage) + "/rotate", request, IssuedKey.class, null);
    }

    public ApiKey claimKey(String ws, String lineage, long revision, String owningTeam) {
        return write("POST", key(ws, lineage) + "/claim", owningTeam == null ? Map.of("revision", revision)
                : Map.of("revision", revision, "owningTeam", owningTeam), ApiKey.class, null);
    }

    public IssuedKey issueKeyRequest(String ws, String id, long revision) {
        String path = workspace(ws) + "/key-requests/" + UrlGuard.encodePathSegment(id) + "/issue";
        return write("POST", path, Map.of("revision", revision), IssuedKey.class, null);
    }

    private static Map<String, Object> reason(long revision, String reason) {
        if (reason == null || reason.isBlank()) throw new IllegalArgumentException("Reason required");
        return Map.of("revision", revision, "reason", reason);
    }

    public ApiKey suspendKey(String ws, String lineage, long revision, String reason) {
        return write("POST", key(ws, lineage) + "/suspend", reason(revision, reason), ApiKey.class, null);
    }

    public ApiKey resumeKey(String ws, String lineage, long revision, String reason) {
        return write("POST", key(ws, lineage) + "/resume", reason(revision, reason), ApiKey.class, null);
    }

    public ApiKey revokeKey(String ws, String lineage, long revision, String reason) {
        return write("POST", key(ws, lineage) + "/revoke", reason(revision, reason), ApiKey.class, null);
    }

    private static String query(String status, String cursor) {
        StringBuilder qs = new StringBuilder();
        appendQuery(qs, "status", status);
        appendQuery(qs, "cursor", cursor);
        return qs.isEmpty() ? "" : "?" + qs;
    }

    public Requests listKeyRequests(String ws) { return listKeyRequests(ws, null, null); }

    public Requests listKeyRequests(String ws, String status, String cursor) {
        return read(workspace(ws) + "/key-requests" + query(status, cursor), Requests.class);
    }

    public KeyRequest createKeyRequest(String ws, CreateKeyRequest request) {
        return write("POST", workspace(ws) + "/key-requests", request, KeyRequest.class, null);
    }

    public KeyRequest approveKeyRequest(String ws, String id, long revision, String note) {
        return approveKeyRequest(ws, id, revision, note, null);
    }

    public KeyRequest approveKeyRequest(String ws, String id, long revision, String note, RequestOptions opts) {
        String path = workspace(ws) + "/key-requests/" + UrlGuard.encodePathSegment(id) + "/approve";
        return write("POST", path, note == null ? Map.of("revision", revision)
                : Map.of("revision", revision, "note", note), KeyRequest.class, opts);
    }

    public KeyRequest rejectKeyRequest(String ws, String id, long revision, String reason) {
        String path = workspace(ws) + "/key-requests/" + UrlGuard.encodePathSegment(id) + "/reject";
        return write("POST", path, reason(revision, reason), KeyRequest.class, null);
    }

    public SwitchState projectAvailability(String ws, String project) {
        return read(projectPath(ws, project) + "/availability", SwitchState.class);
    }

    public SwitchState setProjectAvailability(String ws, String project, boolean enabled, long revision) {
        return write("PUT", projectPath(ws, project) + "/availability",
                Map.of("enabled", enabled, "revision", revision), SwitchState.class, null);
    }

    private static String publication(String ws, String project, String alias) {
        return projectPath(ws, project) + "/publications/" + UrlGuard.encodePathSegment(alias) + "/availability";
    }

    public SwitchState publicationAvailability(String ws, String project, String alias) {
        return read(publication(ws, project, alias), SwitchState.class);
    }

    public SwitchState setPublicationAvailability(String ws, String project, String alias, boolean enabled, long revision) {
        return write("PUT", publication(ws, project, alias),
                Map.of("enabled", enabled, "revision", revision), SwitchState.class, null);
    }

    // ---- Internal Helpers ----

    private HttpResponse<byte[]> sendJson(
            String method,
            String path,
            byte[] body,
            RequestOptions opts,
            boolean includeAuth,
            boolean allowRetry) {
        RequestOptions effectiveOpts = opts != null ? opts : RequestOptions.defaults();
        URI target = URI.create(baseUri.toString() + path);
        Map<String, String> headers = new LinkedHashMap<>();
        headers.put("Accept", "application/json");
        if (body != null && body.length > 0) {
            headers.put("Content-Type", "application/json");
        }
        if (origin != null) {
            headers.put("Origin", origin);
        }
        if (includeAuth) {
            applyAuth(headers, effectiveOpts);
        }
        return transport.sendBytes(method, target, headers, body, effectiveOpts.getTimeout(), allowRetry);
    }

    private void applyAuth(Map<String, String> headers, RequestOptions opts) {
        // Explicit per-request token override takes precedence.
        String overrideToken = opts.resolveToken(null);
        if (overrideToken != null && !overrideToken.isBlank()) {
            headers.put("Authorization", "Bearer " + overrideToken);
            return;
        }
        String cookie = this.sessionCookie;
        if (cookie != null && !cookie.isBlank()) {
            headers.put("Cookie", SESSION_COOKIE_NAME + "=" + cookie);
            return;
        }
        String defaultToken = opts.resolveToken(tokenProvider);
        if (defaultToken != null && !defaultToken.isBlank()) {
            headers.put("Authorization", "Bearer " + defaultToken);
        }
    }

    private void captureSessionCookie(HttpResponse<?> response) {
        List<String> setCookies = response.headers().allValues("Set-Cookie");
        for (String header : setCookies) {
            if (header == null || header.isBlank()) {
                continue;
            }
            String[] parts = header.split(";");
            if (parts.length == 0) {
                continue;
            }
            String first = parts[0].trim();
            int eq = first.indexOf('=');
            if (eq <= 0) {
                continue;
            }
            String name = first.substring(0, eq).trim();
            if (!SESSION_COOKIE_NAME.equals(name)) {
                continue;
            }
            String value = first.substring(eq + 1).trim();
            boolean expired = false;
            for (int i = 1; i < parts.length; i++) {
                String attr = parts[i].trim().toLowerCase(Locale.ROOT);
                if (attr.equals("max-age=0")) {
                    expired = true;
                    break;
                }
            }
            if (expired || value.isEmpty()) {
                this.sessionCookie = null;
            } else {
                this.sessionCookie = value;
            }
        }
    }

    private static String projectPath(String workspaceId, String projectId) {
        return "/v1/admin/workspaces/"
                + UrlGuard.encodePathSegment(workspaceId)
                + "/projects/"
                + UrlGuard.encodePathSegment(projectId);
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

    private static final class ConsumersEnvelope {
        public List<ConsumerView> consumers;
    }

    public static final class Builder {
        private String baseUrl;
        private TokenProvider tokenProvider;
        private String origin;
        private HttpClient httpClient;
        private boolean allowInsecureHttp;
        private RetryPolicy retryPolicy;

        private Builder() {}

        public Builder baseUrl(String baseUrl) {
            this.baseUrl = baseUrl;
            return this;
        }

        public Builder tokenProvider(TokenProvider tokenProvider) {
            this.tokenProvider = tokenProvider;
            return this;
        }

        public Builder token(String staticToken) {
            this.tokenProvider = new StaticTokenProvider(staticToken);
            return this;
        }

        public Builder origin(String origin) {
            this.origin = origin;
            return this;
        }

        public Builder httpClient(HttpClient httpClient) {
            this.httpClient = httpClient;
            return this;
        }

        public Builder allowInsecureHttp(boolean allowInsecureHttp) {
            this.allowInsecureHttp = allowInsecureHttp;
            return this;
        }

        public Builder retryPolicy(RetryPolicy retryPolicy) {
            this.retryPolicy = retryPolicy;
            return this;
        }

        public CorgiAdminClient build() {
            return new CorgiAdminClient(this);
        }
    }
}
