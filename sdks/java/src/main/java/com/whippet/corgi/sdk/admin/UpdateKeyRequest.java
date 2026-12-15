package com.whippet.corgi.sdk.admin;

import java.time.Instant;
import java.util.List;

public record UpdateKeyRequest(long revision, String name, String description, Instant expiresAt, String owner,
                               String owningTeam, List<ProjectGrant> grants, Integer rateLimitRps, Integer maxConcurrency) {
    public UpdateKeyRequest {
        if (grants != null) grants = ProjectGrant.validate(grants);
    }
}
