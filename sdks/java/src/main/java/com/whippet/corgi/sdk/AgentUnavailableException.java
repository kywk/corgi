package com.whippet.corgi.sdk;

public final class AgentUnavailableException extends CorgiApiException {
    private final Availability status;

    AgentUnavailableException(Availability status) {
        super(0, status.reason(), "Agent unavailable", null, false, null);
        this.status = status;
    }

    public Availability status() { return status; }
}
