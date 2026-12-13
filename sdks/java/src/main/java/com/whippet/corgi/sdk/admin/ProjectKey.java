package com.whippet.corgi.sdk.admin;

import com.fasterxml.jackson.annotation.JsonProperty;

import java.time.Instant;

/**
 * Project Key metadata returned by Corgi consumer governance endpoints.
 */
public final class ProjectKey {
    private String id;
    @JsonProperty("workspace_id")
    private String workspaceId;
    @JsonProperty("project_id")
    private String projectId;
    private String name;
    @JsonProperty("created_at")
    private Instant createdAt;
    @JsonProperty("expires_at")
    private Instant expiresAt;
    @JsonProperty("revoked_at")
    private Instant revokedAt;
    @JsonProperty("last_used_at")
    private Instant lastUsedAt;
    @JsonProperty("lineage_id")
    private String lineageId;
    @JsonProperty("supersedes_key_id")
    private String supersedesKeyId;
    @JsonProperty("revoke_after")
    private Instant revokeAfter;
    private String environment;
    @JsonProperty("owner_actor_id")
    private String ownerActorId;
    @JsonProperty("owning_team")
    private String owningTeam;
    private String description;
    private String status;
    @JsonProperty("suspended_reason")
    private String suspendedReason;
    @JsonProperty("handover_state")
    private String handoverState;
    @JsonProperty("rate_limit_rps")
    private Integer rateLimitRps;
    @JsonProperty("max_concurrency")
    private Integer maxConcurrency;

    public ProjectKey() {}

    public String getId() {
        return id;
    }

    public void setId(String id) {
        this.id = id;
    }

    public String getWorkspaceId() {
        return workspaceId;
    }

    public void setWorkspaceId(String workspaceId) {
        this.workspaceId = workspaceId;
    }

    public String getProjectId() {
        return projectId;
    }

    public void setProjectId(String projectId) {
        this.projectId = projectId;
    }

    public String getName() {
        return name;
    }

    public void setName(String name) {
        this.name = name;
    }

    public Instant getCreatedAt() {
        return createdAt;
    }

    public void setCreatedAt(Instant createdAt) {
        this.createdAt = createdAt;
    }

    public Instant getExpiresAt() {
        return expiresAt;
    }

    public void setExpiresAt(Instant expiresAt) {
        this.expiresAt = expiresAt;
    }

    public Instant getRevokedAt() {
        return revokedAt;
    }

    public void setRevokedAt(Instant revokedAt) {
        this.revokedAt = revokedAt;
    }

    public Instant getLastUsedAt() {
        return lastUsedAt;
    }

    public void setLastUsedAt(Instant lastUsedAt) {
        this.lastUsedAt = lastUsedAt;
    }

    public String getLineageId() {
        return lineageId;
    }

    public void setLineageId(String lineageId) {
        this.lineageId = lineageId;
    }

    public String getSupersedesKeyId() {
        return supersedesKeyId;
    }

    public void setSupersedesKeyId(String supersedesKeyId) {
        this.supersedesKeyId = supersedesKeyId;
    }

    public Instant getRevokeAfter() {
        return revokeAfter;
    }

    public void setRevokeAfter(Instant revokeAfter) {
        this.revokeAfter = revokeAfter;
    }

    public String getEnvironment() {
        return environment;
    }

    public void setEnvironment(String environment) {
        this.environment = environment;
    }

    public String getOwnerActorId() {
        return ownerActorId;
    }

    public void setOwnerActorId(String ownerActorId) {
        this.ownerActorId = ownerActorId;
    }

    public String getOwningTeam() {
        return owningTeam;
    }

    public void setOwningTeam(String owningTeam) {
        this.owningTeam = owningTeam;
    }

    public String getDescription() {
        return description;
    }

    public void setDescription(String description) {
        this.description = description;
    }

    public String getStatus() {
        return status;
    }

    public void setStatus(String status) {
        this.status = status;
    }

    public String getSuspendedReason() {
        return suspendedReason;
    }

    public void setSuspendedReason(String suspendedReason) {
        this.suspendedReason = suspendedReason;
    }

    public String getHandoverState() {
        return handoverState;
    }

    public void setHandoverState(String handoverState) {
        this.handoverState = handoverState;
    }

    public Integer getRateLimitRps() {
        return rateLimitRps;
    }

    public void setRateLimitRps(Integer rateLimitRps) {
        this.rateLimitRps = rateLimitRps;
    }

    public Integer getMaxConcurrency() {
        return maxConcurrency;
    }

    public void setMaxConcurrency(Integer maxConcurrency) {
        this.maxConcurrency = maxConcurrency;
    }
}
