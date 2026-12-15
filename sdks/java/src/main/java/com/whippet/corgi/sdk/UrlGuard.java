package com.whippet.corgi.sdk;

import java.net.URI;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.util.Locale;

/**
 * URL validation and same-origin security guardrails shared across execution and admin clients.
 */
public final class UrlGuard {
    private UrlGuard() {}

    public static URI parseAndValidate(String rawUrl, boolean allowInsecureHttp) {
        if (rawUrl == null || rawUrl.isBlank()) {
            throw new IllegalArgumentException("URL must not be blank");
        }
        URI uri;
        try {
            uri = URI.create(rawUrl.trim());
        } catch (IllegalArgumentException e) {
            throw new IllegalArgumentException("Invalid URL: " + rawUrl, e);
        }
        validateUri(uri, allowInsecureHttp);
        return uri;
    }

    public static void validateUri(URI uri, boolean allowInsecureHttp) {
        if (uri == null) {
            throw new IllegalArgumentException("URI must not be null");
        }
        String scheme = uri.getScheme();
        if (scheme == null) {
            throw new IllegalArgumentException("URL must include a scheme: " + uri);
        }
        String lowerScheme = scheme.toLowerCase(Locale.ROOT);
        if ("https".equals(lowerScheme)) {
            // always allowed
        } else if ("http".equals(lowerScheme)) {
            if (!allowInsecureHttp) {
                throw new IllegalArgumentException("Insecure HTTP URL is not allowed (HTTPS required): " + uri);
            }
        } else {
            throw new IllegalArgumentException("Unsupported URL scheme: " + scheme);
        }

        if (uri.getRawUserInfo() != null) {
            throw new IllegalArgumentException("URL must not contain userInfo: " + uri);
        }
        String host = uri.getHost();
        if (host == null || host.isBlank()) {
            throw new IllegalArgumentException("URL must include a valid host: " + uri);
        }
    }

    public static void validateSameOrigin(URI expectedOrigin, URI candidate, boolean allowInsecureHttp) {
        validateUri(expectedOrigin, allowInsecureHttp);
        validateUri(candidate, allowInsecureHttp);

        String expectedScheme = expectedOrigin.getScheme().toLowerCase(Locale.ROOT);
        String candidateScheme = candidate.getScheme().toLowerCase(Locale.ROOT);
        if (!expectedScheme.equals(candidateScheme)) {
            throw new SecurityException("Cross-origin URL rejected (scheme mismatch): " + candidate);
        }

        String expectedHost = expectedOrigin.getHost().toLowerCase(Locale.ROOT);
        String candidateHost = candidate.getHost().toLowerCase(Locale.ROOT);
        if (!expectedHost.equals(candidateHost)) {
            throw new SecurityException("Cross-origin URL rejected (host mismatch): " + candidate);
        }

        int expectedPort = effectivePort(expectedOrigin);
        int candidatePort = effectivePort(candidate);
        if (expectedPort != candidatePort) {
            throw new SecurityException("Cross-origin URL rejected (port mismatch): " + candidate);
        }
    }

    public static int effectivePort(URI uri) {
        int port = uri.getPort();
        if (port > 0) {
            return port;
        }
        String scheme = uri.getScheme().toLowerCase(Locale.ROOT);
        return "https".equals(scheme) ? 443 : 80;
    }

    public static String stripTrailingSlashes(String url) {
        if (url == null) {
            return null;
        }
        int end = url.length();
        while (end > 0 && url.charAt(end - 1) == '/') {
            end--;
        }
        return url.substring(0, end);
    }

    public static String encodePathSegment(String segment) {
        if (segment == null || segment.isBlank() || segment.equals(".") || segment.equals("..")) {
            throw new IllegalArgumentException("Invalid path segment");
        }
        return URLEncoder.encode(segment, StandardCharsets.UTF_8).replace("+", "%20");
    }

    public static String encodeQueryParam(String value) {
        return URLEncoder.encode(value, StandardCharsets.UTF_8);
    }
}
