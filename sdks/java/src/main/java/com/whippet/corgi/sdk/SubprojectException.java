package com.whippet.corgi.sdk;

/** Preserves the lookup or creation identity even if no response was received. */
public final class SubprojectException extends CorgiApiException {
    private final String externalProjectId;
    private final String idempotencyKey;

    SubprojectException(CorgiApiException cause, String externalProjectId, String idempotencyKey) {
        super(cause.getStatusCode(), cause.getCode(), "Subproject request failed",
                cause.getRetryAfter(), cause.isRetryable(), cause.getRawBody(), cause,
                cause.getCategory(), cause.getProblem());
        this.externalProjectId = externalProjectId;
        this.idempotencyKey = idempotencyKey;
    }

    public String getExternalProjectId() { return externalProjectId; }
    public String getIdempotencyKey() { return idempotencyKey; }
}
