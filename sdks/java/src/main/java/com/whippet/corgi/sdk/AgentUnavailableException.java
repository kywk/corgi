package com.whippet.corgi.sdk;

public final class AgentUnavailableException extends CorgiApiException {
    private final Status status;

    AgentUnavailableException(Status status) {
        super(0, status.reason(), "Agent unavailable",
                status.error() == null || status.error().retryAfter() == null ? null
                        : java.time.Duration.ofSeconds(status.error().retryAfter()),
                status.error() != null && status.error().retryable(), null, null, null, status.error());
        this.status = status;
    }

    public Status status() { return status; }
}
