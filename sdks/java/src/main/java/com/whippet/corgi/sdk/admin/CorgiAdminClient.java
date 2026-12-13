package com.whippet.corgi.sdk.admin;

import com.whippet.corgi.sdk.HttpTransport;
import com.whippet.corgi.sdk.RequestOptions;
import com.whippet.corgi.sdk.RetryPolicy;
import com.whippet.corgi.sdk.StaticTokenProvider;
import com.whippet.corgi.sdk.TokenProvider;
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
 * Isolated administration-plane client for Corgi consumer registration, Project Key governance,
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

    // ---- Project Keys ----

    public List<ProjectKey> listKeys(String workspaceId, String projectId) {
        return listKeys(workspaceId, projectId, RequestOptions.defaults());
    }

    public List<ProjectKey> listKeys(String workspaceId, String projectId, RequestOptions opts) {
        String path = projectPath(workspaceId, projectId) + "/keys";
        HttpResponse<byte[]> response = sendJson("GET", path, null, opts, true, true);
        KeysEnvelope envelope = transport.readJson(response.body(), KeysEnvelope.class);
        return envelope != null && envelope.keys != null ? envelope.keys : Collections.emptyList();
    }

    public IssuedKey createKey(String workspaceId, String projectId, CreateKeyRequest req) {
        return createKey(workspaceId, projectId, req, RequestOptions.defaults());
    }

    public IssuedKey createKey(String workspaceId, String projectId, CreateKeyRequest req, RequestOptions opts) {
        if (req == null) {
            throw new IllegalArgumentException("req must not be null");
        }
        String path = projectPath(workspaceId, projectId) + "/keys";
        HttpResponse<byte[]> response = sendJson("POST", path, transport.writeJson(req), opts, true, false);
        return transport.readJson(response.body(), IssuedKey.class);
    }

    public ProjectKey updateKey(String workspaceId, String projectId, String keyId, UpdateKeyRequest req) {
        return updateKey(workspaceId, projectId, keyId, req, RequestOptions.defaults());
    }

    public ProjectKey updateKey(
            String workspaceId,
            String projectId,
            String keyId,
            UpdateKeyRequest req,
            RequestOptions opts) {
        if (req == null) {
            throw new IllegalArgumentException("req must not be null");
        }
        String path = projectPath(workspaceId, projectId) + "/keys/" + UrlGuard.encodePathSegment(keyId);
        HttpResponse<byte[]> response = sendJson("PATCH", path, transport.writeJson(req), opts, true, false);
        return transport.readJson(response.body(), ProjectKey.class);
    }

    public IssuedKey rotateKey(String workspaceId, String projectId, String keyId, RotateKeyRequest req) {
        return rotateKey(workspaceId, projectId, keyId, req, RequestOptions.defaults());
    }

    public IssuedKey rotateKey(
            String workspaceId,
            String projectId,
            String keyId,
            RotateKeyRequest req,
            RequestOptions opts) {
        String path = projectPath(workspaceId, projectId) + "/keys/" + UrlGuard.encodePathSegment(keyId) + "/rotate";
        byte[] body = req != null ? transport.writeJson(req) : EMPTY_JSON_OBJECT;
        HttpResponse<byte[]> response = sendJson("POST", path, body, opts, true, false);
        return transport.readJson(response.body(), IssuedKey.class);
    }

    public ProjectKey suspendKey(String workspaceId, String projectId, String keyId, String reason) {
        return suspendKey(workspaceId, projectId, keyId, reason, RequestOptions.defaults());
    }

    public ProjectKey suspendKey(
            String workspaceId,
            String projectId,
            String keyId,
            String reason,
            RequestOptions opts) {
        if (reason == null || reason.isBlank()) {
            throw new IllegalArgumentException("reason must not be blank");
        }
        String path = projectPath(workspaceId, projectId) + "/keys/" + UrlGuard.encodePathSegment(keyId) + "/suspend";
        HttpResponse<byte[]> response = sendJson(
                "POST",
                path,
                transport.writeJson(Map.of("reason", reason)),
                opts,
                true,
                false);
        return transport.readJson(response.body(), ProjectKey.class);
    }

    public ProjectKey resumeKey(String workspaceId, String projectId, String keyId, String reason) {
        return resumeKey(workspaceId, projectId, keyId, reason, RequestOptions.defaults());
    }

    public ProjectKey resumeKey(
            String workspaceId,
            String projectId,
            String keyId,
            String reason,
            RequestOptions opts) {
        if (reason == null || reason.isBlank()) {
            throw new IllegalArgumentException("reason must not be blank");
        }
        String path = projectPath(workspaceId, projectId) + "/keys/" + UrlGuard.encodePathSegment(keyId) + "/resume";
        HttpResponse<byte[]> response = sendJson(
                "POST",
                path,
                transport.writeJson(Map.of("reason", reason)),
                opts,
                true,
                false);
        return transport.readJson(response.body(), ProjectKey.class);
    }

    public ProjectKey claimKey(String workspaceId, String projectId, String keyId, String owningTeam) {
        return claimKey(workspaceId, projectId, keyId, owningTeam, RequestOptions.defaults());
    }

    public ProjectKey claimKey(
            String workspaceId,
            String projectId,
            String keyId,
            String owningTeam,
            RequestOptions opts) {
        String path = projectPath(workspaceId, projectId) + "/keys/" + UrlGuard.encodePathSegment(keyId) + "/claim";
        byte[] body = (owningTeam != null && !owningTeam.isBlank())
                ? transport.writeJson(Map.of("owning_team", owningTeam))
                : EMPTY_JSON_OBJECT;
        HttpResponse<byte[]> response = sendJson("POST", path, body, opts, true, false);
        return transport.readJson(response.body(), ProjectKey.class);
    }

    public void deleteKey(String workspaceId, String projectId, String keyId) {
        deleteKey(workspaceId, projectId, keyId, RequestOptions.defaults());
    }

    public void deleteKey(String workspaceId, String projectId, String keyId, RequestOptions opts) {
        String path = projectPath(workspaceId, projectId) + "/keys/" + UrlGuard.encodePathSegment(keyId);
        sendJson("DELETE", path, null, opts, true, false);
    }

    // ---- Key Requests ----

    public KeyRequest createKeyRequest(String workspaceId, String projectId, CreateKeyRequestInput req) {
        return createKeyRequest(workspaceId, projectId, req, RequestOptions.defaults());
    }

    public KeyRequest createKeyRequest(
            String workspaceId,
            String projectId,
            CreateKeyRequestInput req,
            RequestOptions opts) {
        if (req == null) {
            throw new IllegalArgumentException("req must not be null");
        }
        String path = projectPath(workspaceId, projectId) + "/key-requests";
        HttpResponse<byte[]> response = sendJson("POST", path, transport.writeJson(req), opts, true, false);
        return transport.readJson(response.body(), KeyRequest.class);
    }

    public List<KeyRequest> listKeyRequests(ListKeyRequestsQuery query) {
        return listKeyRequests(query, RequestOptions.defaults());
    }

    public List<KeyRequest> listKeyRequests(ListKeyRequestsQuery query, RequestOptions opts) {
        StringBuilder path = new StringBuilder("/v1/admin/key-requests");
        if (query != null) {
            StringBuilder qs = new StringBuilder();
            appendQuery(qs, "workspace_id", query.getWorkspaceId());
            appendQuery(qs, "project_id", query.getProjectId());
            appendQuery(qs, "status", query.getStatus());
            if (qs.length() > 0) {
                path.append('?').append(qs);
            }
        }
        HttpResponse<byte[]> response = sendJson("GET", path.toString(), null, opts, true, true);
        KeyRequestsEnvelope envelope = transport.readJson(response.body(), KeyRequestsEnvelope.class);
        return envelope != null && envelope.requests != null ? envelope.requests : Collections.emptyList();
    }

    public KeyRequest approveKeyRequest(String workspaceId, String projectId, String requestId, String note) {
        return approveKeyRequest(workspaceId, projectId, requestId, note, RequestOptions.defaults());
    }

    public KeyRequest approveKeyRequest(
            String workspaceId,
            String projectId,
            String requestId,
            String note,
            RequestOptions opts) {
        String path = projectPath(workspaceId, projectId)
                + "/key-requests/" + UrlGuard.encodePathSegment(requestId) + "/approve";
        byte[] body = (note != null && !note.isBlank())
                ? transport.writeJson(Map.of("note", note))
                : EMPTY_JSON_OBJECT;
        HttpResponse<byte[]> response = sendJson("POST", path, body, opts, true, false);
        return transport.readJson(response.body(), KeyRequest.class);
    }

    public KeyRequest rejectKeyRequest(String workspaceId, String projectId, String requestId, String reason) {
        return rejectKeyRequest(workspaceId, projectId, requestId, reason, RequestOptions.defaults());
    }

    public KeyRequest rejectKeyRequest(
            String workspaceId,
            String projectId,
            String requestId,
            String reason,
            RequestOptions opts) {
        if (reason == null || reason.isBlank()) {
            throw new IllegalArgumentException("reason must not be blank");
        }
        String path = projectPath(workspaceId, projectId)
                + "/key-requests/" + UrlGuard.encodePathSegment(requestId) + "/reject";
        HttpResponse<byte[]> response = sendJson(
                "POST",
                path,
                transport.writeJson(Map.of("reason", reason)),
                opts,
                true,
                false);
        return transport.readJson(response.body(), KeyRequest.class);
    }

    public IssuedKey issueKeyRequest(String workspaceId, String projectId, String requestId) {
        return issueKeyRequest(workspaceId, projectId, requestId, RequestOptions.defaults());
    }

    public IssuedKey issueKeyRequest(
            String workspaceId,
            String projectId,
            String requestId,
            RequestOptions opts) {
        String path = projectPath(workspaceId, projectId)
                + "/key-requests/" + UrlGuard.encodePathSegment(requestId) + "/issue";
        HttpResponse<byte[]> response = sendJson("POST", path, EMPTY_JSON_OBJECT, opts, true, false);
        return transport.readJson(response.body(), IssuedKey.class);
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

    private static final class KeysEnvelope {
        public List<ProjectKey> keys;
    }

    private static final class KeyRequestsEnvelope {
        public List<KeyRequest> requests;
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
