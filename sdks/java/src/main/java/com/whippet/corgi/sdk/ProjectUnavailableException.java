package com.whippet.corgi.sdk;

public final class ProjectUnavailableException extends CorgiApiException {
    private final Status status;

    ProjectUnavailableException(Status status) {
        super(0, status.reason(), "Project unavailable", null, false, null);
        this.status = status;
    }

    public Status status() { return status; }
}
