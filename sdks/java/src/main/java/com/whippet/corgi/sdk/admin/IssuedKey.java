package com.whippet.corgi.sdk.admin;

/**
 * Response returned when issuing or rotating a Workspace API key, containing the one-time token.
 */
public final class IssuedKey {
    private ApiKey key;
    private String token;

    public IssuedKey() {}

    public ApiKey getKey() {
        return key;
    }

    public void setKey(ApiKey key) {
        this.key = key;
    }

    public String getToken() {
        return token;
    }

    public void setToken(String token) {
        this.token = token;
    }
}
