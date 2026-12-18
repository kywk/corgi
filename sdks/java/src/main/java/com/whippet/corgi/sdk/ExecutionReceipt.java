package com.whippet.corgi.sdk;

import java.time.OffsetDateTime;

/** Preserve the original RFC 3339 strings for verification by the Gateway. */
public record ExecutionReceipt(String receiptId, String taskId, String nodeId, String attemptId,
                               long leaseVersion, String resultDigest, String issuedAt, String expiresAt) {
    public ExecutionReceipt {
        if (leaseVersion < 1 || receiptId.isBlank() || taskId.isBlank() || nodeId.isBlank() || attemptId.isBlank()
                || !resultDigest.matches("[0-9a-f]{64}"))
            throw new IllegalArgumentException("Invalid receipt");
        OffsetDateTime.parse(issuedAt);
        OffsetDateTime.parse(expiresAt);
    }
}
