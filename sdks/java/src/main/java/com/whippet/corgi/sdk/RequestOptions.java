package com.whippet.corgi.sdk;

import java.time.Duration;

/**
 * Per-request overrides such as delegated OAuth tokens (authorization_code) and request timeout.
 */
public final class RequestOptions {
    private static final RequestOptions EMPTY = builder().build();

    private final String token;
    private final TokenProvider tokenProvider;
    private final Duration timeout;

    private RequestOptions(Builder builder) {
        this.token = builder.token;
        this.tokenProvider = builder.tokenProvider;
        this.timeout = builder.timeout;
    }

    public static RequestOptions defaults() {
        return EMPTY;
    }

    public static Builder builder() {
        return new Builder();
    }

    public static RequestOptions withToken(String token) {
        return builder().token(token).build();
    }

    public static RequestOptions withTokenProvider(TokenProvider tokenProvider) {
        return builder().tokenProvider(tokenProvider).build();
    }

    public static RequestOptions withTimeout(Duration timeout) {
        return builder().timeout(timeout).build();
    }

    public String getToken() {
        return token;
    }

    public TokenProvider getTokenProvider() {
        return tokenProvider;
    }

    public Duration getTimeout() {
        return timeout;
    }

    /**
     * Resolves the effective Bearer token, preferring per-request overrides over the client default.
     */
    public String resolveToken(TokenProvider defaultProvider) {
        if (token != null && !token.isBlank()) {
            return token.trim();
        }
        if (tokenProvider != null) {
            String supplied = tokenProvider.getToken();
            if (supplied != null && !supplied.isBlank()) {
                return supplied.trim();
            }
        }
        if (defaultProvider != null) {
            String supplied = defaultProvider.getToken();
            if (supplied != null && !supplied.isBlank()) {
                return supplied.trim();
            }
        }
        return null;
    }

    public static final class Builder {
        private String token;
        private TokenProvider tokenProvider;
        private Duration timeout;

        private Builder() {}

        public Builder token(String token) {
            this.token = token;
            return this;
        }

        public Builder tokenProvider(TokenProvider tokenProvider) {
            this.tokenProvider = tokenProvider;
            return this;
        }

        public Builder timeout(Duration timeout) {
            if (timeout != null && (timeout.isNegative() || timeout.isZero())) {
                throw new IllegalArgumentException("timeout must be positive");
            }
            this.timeout = timeout;
            return this;
        }

        public RequestOptions build() {
            return new RequestOptions(this);
        }
    }
}
