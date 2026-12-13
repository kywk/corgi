package com.whippet.corgi.sdk.admin;

import com.fasterxml.jackson.annotation.JsonProperty;

import java.time.Instant;

/**
 * Production key request resource returned by {@code key-requests} endpoints.
 */
public final class KeyRequest {
    private String id;
    @JsonProperty("workspace_id")
    private String workspaceId;
    @JsonProperty("project_id")
    private String projectId;
    private String name;
    private String environment;
    @JsonProperty("owner_actor_id")
    private String ownerActorId;
    @JsonProperty("owning_team")
    private String owningTeam;
    private String description;
    @JsonProperty("expires_at")
    private Instant expiresAt;
    @JsonProperty("replaces_lineage_id")
    private String replacesLineageId;
    private String status;
    @JsonProperty("requested_by")
    private String requestedBy;
    @JsonProperty("decided_by")
    private String decidedBy;
    @JsonProperty("decided_at")
    private Instant decidedAt;
    private String reason;
    @JsonProperty("request_expires_at")
    private Instant requestExpiresAt;
    @JsonProperty("key_id")
    private String keyId;

    public KeyRequest() {}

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

    public Instant getExpiresAt() {
        return expiresAt;
    }

    public void setExpiresAt(Instant expiresAt) {
        this.expiresAt = expiresAt;
    }

    public String getReplacesLineageId() {
        return replacesLineageId;
    }

    public void setReplacesLineageId(String replacesLineageId) {
        this.replacesLineageId = replacesLineageId;
    }

    public String getStatus() {
        return status;
    }

    public void setStatus(String status) {
        this.status = status;
    }

    public String getRequestedBy() {
        return requestedBy;
    }

    public void setRequestedBy(String requestedBy) {
        this.requestedBy = requestedBy;
    }

    public String getDecidedBy() {
        return decidedBy;
    }

    public void setDecidedBy(String decidedBy) {
        this.decidedBy = decidedBy;
    }

    public Instant getDecidedAt() {
        return decidedAt;
    }

    public void setDecidedAt(Instant decidedAt) {
        this.decidedAt = decidedAt;
    }

    public String getReason() {
        return reason;
    }

    public void setReason(String reason) {
        this.reason = reason;
    }

    public Instant getRequestExpiresAt() {
        return requestExpiresAt;
    }

    public void setRequestExpiresAt(Instant requestExpiresAt) {
        this.requestExpiresAt = requestExpiresAt;
    }

    public String getKeyId() {
        return keyId;
    }

    public void setKeyId(String keyId) {
        this.keyId = keyId;
    }
}
