package com.whippet.corgi.sdk;

public final class ProjectUnavailableException extends CorgiApiException {
    private final Availability status;

    ProjectUnavailableException(Availability status) {
        super(0, status.reason(), "Project unavailable", null, false, null);
        this.status = status;
    }

    public Availability status() { return status; }
}
