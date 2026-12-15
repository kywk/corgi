package com.whippet.corgi.sdk.admin;

import java.time.Instant;
import java.util.List;

public record ApiKey(String id, String workspaceId, String lineageId, long revision, String name, String description,
                     String status, String environment, String owner, String owningTeam, String maskedKey,
                     Instant createdAt, Instant expiresAt, Instant lastUsedAt, Instant revokedAt, Instant revokeAfter,
                     String supersedesKeyId, String suspendedReason, String handoverState,
                     Integer rateLimitRps, Integer maxConcurrency, List<ProjectGrant> grants, String accessClient) {}
