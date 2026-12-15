package com.whippet.corgi.sdk;

/** Offline configuration error. Never includes parser input, paths or resource contents. */
public final class ManifestException extends CorgiApiException {
    ManifestException(String message) {
        super(0, "invalid_manifest", message, null, false, null);
    }

    public String getCategory() { return "ConfigurationError"; }

    static void check(boolean valid, String message) {
        if (!valid) throw new ManifestException(message);
    }
}
