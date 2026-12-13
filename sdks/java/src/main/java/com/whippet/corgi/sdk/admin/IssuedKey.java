package com.whippet.corgi.sdk.admin;

/**
 * Response returned when issuing or rotating a Project Key, containing the one-time token.
 */
public final class IssuedKey {
    private ProjectKey key;
    private String token;

    public IssuedKey() {}

    public ProjectKey getKey() {
        return key;
    }

    public void setKey(ProjectKey key) {
        this.key = key;
    }

    public String getToken() {
        return token;
    }

    public void setToken(String token) {
        this.token = token;
    }
}
