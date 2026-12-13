package com.whippet.corgi.sdk;

/**
 * A {@link TokenProvider} backed by a static, pre-configured token.
 */
public final class StaticTokenProvider implements TokenProvider {
    private final String token;

    public StaticTokenProvider(String token) {
        if (token == null || token.isBlank()) {
            throw new IllegalArgumentException("token must not be blank");
        }
        this.token = token.trim();
    }

    @Override
    public String getToken() {
        return token;
    }
}
