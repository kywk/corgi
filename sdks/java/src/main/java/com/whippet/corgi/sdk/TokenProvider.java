package com.whippet.corgi.sdk;

/**
 * Provides a Bearer access token (Project Key or OAuth access token) for authenticating requests.
 */
@FunctionalInterface
public interface TokenProvider {
    /**
     * Returns a non-blank Bearer token value (without the "Bearer " prefix).
     */
    String getToken();
}
