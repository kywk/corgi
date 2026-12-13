package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;

import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Clock;
import java.time.Duration;
import java.time.Instant;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Thread-safe OAuth 2.0 client_credentials token provider with caching and automatic renewal
 * 30 seconds prior to token expiration.
 */
public final class OAuthClientCredentialsProvider implements TokenProvider {
    private static final Duration DEFAULT_REFRESH_AHEAD = Duration.ofSeconds(30);

    private final URI tokenUri;
    private final String clientId;
    private final String clientSecret;
    private final String scope;
    private final HttpTransport transport;
    private final Duration refreshAhead;
    private final Duration requestTimeout;
    private final Clock clock;

    private volatile CachedToken cachedToken;

    private record CachedToken(String token, Instant expiresAt) {}

    private OAuthClientCredentialsProvider(Builder builder) {
        this.tokenUri = UrlGuard.parseAndValidate(builder.tokenUrl, builder.allowInsecureHttp);
        if (builder.clientId == null || builder.clientId.isBlank()) {
            throw new IllegalArgumentException("clientId must not be blank");
        }
        if (builder.clientSecret == null || builder.clientSecret.isBlank()) {
            throw new IllegalArgumentException("clientSecret must not be blank");
        }
        this.clientId = builder.clientId;
        this.clientSecret = builder.clientSecret;
        this.scope = builder.scope;
        this.transport = new HttpTransport(builder.httpClient, RetryPolicy.noRetry(), builder.allowInsecureHttp);
        this.refreshAhead = builder.refreshAhead != null ? builder.refreshAhead : DEFAULT_REFRESH_AHEAD;
        this.requestTimeout = builder.requestTimeout != null ? builder.requestTimeout : Duration.ofSeconds(15);
        this.clock = builder.clock != null ? builder.clock : Clock.systemUTC();
    }

    public static Builder builder() {
        return new Builder();
    }

    @Override
    public String getToken() {
        CachedToken current = cachedToken;
        Instant now = clock.instant();
        if (isValid(current, now)) {
            return current.token();
        }
        synchronized (this) {
            current = cachedToken;
            now = clock.instant();
            if (isValid(current, now)) {
                return current.token();
            }
            CachedToken refreshed = fetchToken(now);
            cachedToken = refreshed;
            return refreshed.token();
        }
    }

    /**
     * Clears the cached token so the next call forces a fresh token fetch.
     */
    public void invalidate() {
        cachedToken = null;
    }

    private boolean isValid(CachedToken token, Instant now) {
        return token != null && now.plus(refreshAhead).isBefore(token.expiresAt());
    }

    private CachedToken fetchToken(Instant requestStart) {
        StringBuilder form = new StringBuilder();
        form.append("grant_type=client_credentials");
        form.append("&client_id=").append(UrlGuard.encodeQueryParam(clientId));
        form.append("&client_secret=").append(UrlGuard.encodeQueryParam(clientSecret));
        if (scope != null && !scope.isBlank()) {
            form.append("&scope=").append(UrlGuard.encodeQueryParam(scope.trim()));
        }

        Map<String, String> headers = new LinkedHashMap<>();
        headers.put("Content-Type", "application/x-www-form-urlencoded");
        headers.put("Accept", "application/json");

        HttpResponse<byte[]> response = transport.sendBytes(
                "POST",
                tokenUri,
                headers,
                form.toString().getBytes(StandardCharsets.UTF_8),
                requestTimeout,
                false);

        JsonNode root = transport.readJson(response.body(), JsonNode.class);
        String accessToken = root != null && root.hasNonNull("access_token")
                ? root.get("access_token").asText()
                : null;
        if (accessToken == null || accessToken.isBlank()) {
            throw new CorgiApiException(
                    response.statusCode(),
                    "invalid_token_response",
                    "OAuth token response missing access_token",
                    null,
                    false,
                    new String(response.body(), StandardCharsets.UTF_8));
        }

        long expiresInSeconds = root.hasNonNull("expires_in") ? root.get("expires_in").asLong(0L) : 0L;
        if (expiresInSeconds <= 0) {
            expiresInSeconds = 60L;
        }
        Instant expiresAt = requestStart.plusSeconds(expiresInSeconds);
        return new CachedToken(accessToken.trim(), expiresAt);
    }

    public static final class Builder {
        private String tokenUrl;
        private String clientId;
        private String clientSecret;
        private String scope;
        private HttpClient httpClient;
        private boolean allowInsecureHttp;
        private Duration refreshAhead = DEFAULT_REFRESH_AHEAD;
        private Duration requestTimeout = Duration.ofSeconds(15);
        private Clock clock = Clock.systemUTC();

        private Builder() {}

        public Builder tokenUrl(String tokenUrl) {
            this.tokenUrl = tokenUrl;
            return this;
        }

        public Builder clientId(String clientId) {
            this.clientId = clientId;
            return this;
        }

        public Builder clientSecret(String clientSecret) {
            this.clientSecret = clientSecret;
            return this;
        }

        public Builder scope(String scope) {
            this.scope = scope;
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

        public Builder refreshAhead(Duration refreshAhead) {
            if (refreshAhead == null || refreshAhead.isNegative()) {
                throw new IllegalArgumentException("refreshAhead must be non-negative");
            }
            this.refreshAhead = refreshAhead;
            return this;
        }

        public Builder requestTimeout(Duration requestTimeout) {
            if (requestTimeout == null || requestTimeout.isNegative() || requestTimeout.isZero()) {
                throw new IllegalArgumentException("requestTimeout must be positive");
            }
            this.requestTimeout = requestTimeout;
            return this;
        }

        public Builder clock(Clock clock) {
            this.clock = clock;
            return this;
        }

        public OAuthClientCredentialsProvider build() {
            return new OAuthClientCredentialsProvider(this);
        }
    }
}
