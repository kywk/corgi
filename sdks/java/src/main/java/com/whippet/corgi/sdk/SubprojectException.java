package com.whippet.corgi.sdk;

/** Preserves the lookup or creation identity even if no response was received. */
public final class SubprojectException extends CorgiApiException {
    private final String externalProjectId;
    private final String idempotencyKey;
    private final String agentName;

    SubprojectException(CorgiApiException cause, String externalProjectId, String idempotencyKey) {
        this(cause, externalProjectId, idempotencyKey, null);
    }

    SubprojectException(CorgiApiException cause, String externalProjectId, String idempotencyKey, String agentName) {
        super(cause.getStatusCode(), cause.getCode(), "Subproject request failed",
                cause.getRetryAfter(), cause.isRetryable(), cause.getRawBody(), cause,
                cause.getCategory(), cause.getProblem());
        this.agentName = agentName;
        this.externalProjectId = externalProjectId;
        this.idempotencyKey = idempotencyKey;
    }

    public String getAgentName() { return agentName; }
    public String getExternalProjectId() { return externalProjectId; }
    public String getIdempotencyKey() { return idempotencyKey; }
}
