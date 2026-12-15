package com.whippet.corgi.sdk.admin;

import java.time.Instant;
import java.util.List;

public record CreateKeyRequest(String name, String description, Instant expiresAt, String environment,
                               String owner, String owningTeam, List<ProjectGrant> grants, long revision,
                               Integer rateLimitRps, Integer maxConcurrency, String replacesLineageId,
                               String accessClient) {
    public CreateKeyRequest { grants = ProjectGrant.validate(grants); }
}
