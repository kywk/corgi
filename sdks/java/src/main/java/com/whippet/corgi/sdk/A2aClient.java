package com.whippet.corgi.sdk;

import java.net.URI;
import java.net.http.HttpClient;
import java.time.Duration;

/** Portable A2A bindings without Corgi credentials or project discovery. */
public final class A2aClient {
    private static final Duration DEFAULT_POLL_INTERVAL = Duration.ofMillis(500);

    private final TokenProvider tokenProvider;
    private final HttpTransport transport;
    private final Duration pollInterval;
    private final HttpTransport.Sleeper sleeper;

    private A2aClient(Builder builder) {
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

    /**
     * Returns a portable {@link AgentClient} bound directly to an A2A 1.0 Agent Card URL.
     */
    public AgentClient fromCardUrl(String cardUrl) {
        URI validatedCardUri = UrlGuard.parseAndValidate(cardUrl, transport.isAllowInsecureHttp());
        return new AgentClient(validatedCardUri, null, tokenProvider, transport, pollInterval, sleeper);
    }

    /**
     * Returns a portable {@link AgentClient} bound directly to a trusted A2A 1.0 HTTP+JSON base URL.
     */
    public AgentClient fromHttpBaseUrl(String httpBaseUrl) {
        URI validated = UrlGuard.parseAndValidate(httpBaseUrl, transport.isAllowInsecureHttp());
        URI clean = URI.create(UrlGuard.stripTrailingSlashes(validated.toString()));
        return new AgentClient(null, clean, tokenProvider, transport, pollInterval, sleeper);
    }

    public static final class Builder {
        private TokenProvider tokenProvider;
        private HttpClient httpClient;
        private boolean allowInsecureHttp;
        private RetryPolicy retryPolicy;
        private Duration pollInterval = DEFAULT_POLL_INTERVAL;
        private HttpTransport.Sleeper sleeper;

        private Builder() {}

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

        public A2aClient build() {
            return new A2aClient(this);
        }
    }
}
