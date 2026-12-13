package com.whippet.corgi.sdk;

import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpResponse;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Entry point for Corgi Web backend consumers (execution plane).
 * Supports catalog discovery ({@code GET /v1/agents}), alias binding ({@link #agent(String)}),
 * and portable A2A 1.0 bindings ({@link #fromCardUrl(String)}, {@link #fromHttpBaseUrl(String)}).
 */
public final class CorgiClient {
    private static final Duration DEFAULT_POLL_INTERVAL = Duration.ofMillis(500);

    private final URI baseUri;
    private final TokenProvider tokenProvider;
    private final HttpTransport transport;
    private final Duration pollInterval;
    private final HttpTransport.Sleeper sleeper;

    private CorgiClient(Builder builder) {
        this.baseUri = builder.baseUrl != null && !builder.baseUrl.isBlank()
                ? URI.create(UrlGuard.stripTrailingSlashes(
                        UrlGuard.parseAndValidate(builder.baseUrl, builder.allowInsecureHttp).toString()))
                : null;
        this.tokenProvider = builder.tokenProvider;
        this.sleeper = builder.sleeper != null ? builder.sleeper : d -> Thread.sleep(d.toMillis());
        this.transport = new HttpTransport(
                builder.httpClient,
                builder.retryPolicy,
                builder.allowInsecureHttp,
                this.sleeper);
        this.pollInterval = builder.pollInterval != null ? builder.pollInterval : DEFAULT_POLL_INTERVAL;
    }

    public static Builder builder() {
        return new Builder();
    }

    public AgentListPage listAgents() {
        return listAgents(null, RequestOptions.defaults());
    }

    public AgentListPage listAgents(String cursor) {
        return listAgents(cursor, RequestOptions.defaults());
    }

    /**
     * Lists authorized published agents via {@code GET /v1/agents?cursor=...}.
     */
    public AgentListPage listAgents(String cursor, RequestOptions opts) {
        if (baseUri == null) {
            throw new IllegalStateException("baseUrl must be configured to call listAgents");
        }
        RequestOptions effectiveOpts = opts != null ? opts : RequestOptions.defaults();
        String path = "/v1/agents";
        if (cursor != null && !cursor.isEmpty()) {
            path = path + "?cursor=" + UrlGuard.encodeQueryParam(cursor);
        }
        URI target = URI.create(baseUri.toString() + path);

        Map<String, String> headers = new LinkedHashMap<>();
        headers.put("Accept", "application/json");
        String token = effectiveOpts.resolveToken(tokenProvider);
        if (token != null && !token.isBlank()) {
            headers.put("Authorization", "Bearer " + token);
        }

        HttpResponse<byte[]> response = transport.sendBytes(
                "GET",
                target,
                headers,
                null,
                effectiveOpts.getTimeout(),
                true);
        return transport.readJson(response.body(), AgentListPage.class);
    }

    /**
     * Returns an {@link AgentClient} bound to {@code <baseUrl>/agents/<alias>}.
     */
    public AgentClient agent(String alias) {
        if (baseUri == null) {
            throw new IllegalStateException("baseUrl must be configured to bind an agent by alias");
        }
        String encodedAlias = UrlGuard.encodePathSegment(alias);
        String agentBase = baseUri.toString() + "/agents/" + encodedAlias;
        URI cardUri = URI.create(agentBase + "/.well-known/agent-card.json");
        URI httpBaseUri = URI.create(agentBase + "/http");
        return new AgentClient(cardUri, httpBaseUri, tokenProvider, transport, pollInterval, sleeper);
    }

    /**
     * Returns a portable {@link AgentClient} bound directly to an A2A 1.0 Agent Card URL,
     * without depending on Corgi's {@code /v1/agents} catalog.
     */
    public AgentClient fromCardUrl(String cardUrl) {
        URI validatedCardUri = UrlGuard.parseAndValidate(cardUrl, transport.isAllowInsecureHttp());
        return new AgentClient(validatedCardUri, null, tokenProvider, transport, pollInterval, sleeper);
    }

    /**
     * Returns a portable {@link AgentClient} bound directly to a trusted A2A 1.0 HTTP+JSON base URL,
     * skipping card discovery and without depending on Corgi's {@code /v1/agents} catalog.
     */
    public AgentClient fromHttpBaseUrl(String httpBaseUrl) {
        URI validated = UrlGuard.parseAndValidate(httpBaseUrl, transport.isAllowInsecureHttp());
        URI clean = URI.create(UrlGuard.stripTrailingSlashes(validated.toString()));
        return new AgentClient(null, clean, tokenProvider, transport, pollInterval, sleeper);
    }

    public static final class Builder {
        private String baseUrl;
        private TokenProvider tokenProvider;
        private HttpClient httpClient;
        private boolean allowInsecureHttp;
        private RetryPolicy retryPolicy;
        private Duration pollInterval = DEFAULT_POLL_INTERVAL;
        private HttpTransport.Sleeper sleeper;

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

        public Builder pollInterval(Duration pollInterval) {
            if (pollInterval == null || pollInterval.isNegative()) {
                throw new IllegalArgumentException("pollInterval must be non-negative");
            }
            this.pollInterval = pollInterval;
            return this;
        }

        Builder sleeper(HttpTransport.Sleeper sleeper) {
            this.sleeper = sleeper;
            return this;
        }

        public CorgiClient build() {
            return new CorgiClient(this);
        }
    }
}
