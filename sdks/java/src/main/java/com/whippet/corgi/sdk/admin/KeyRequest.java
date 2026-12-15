package com.whippet.corgi.sdk.admin;

import java.time.Instant;
import java.util.List;

public record KeyRequest(String id, String workspaceId, long revision, String name, String description,
                         String status, String environment, String owner, String owningTeam, Instant expiresAt,
                         String replacesLineageId, String requestedBy, String decidedBy, Instant decidedAt,
                         String reason, Instant requestExpiresAt, String keyId, List<ProjectGrant> grants, String accessClient) {}
