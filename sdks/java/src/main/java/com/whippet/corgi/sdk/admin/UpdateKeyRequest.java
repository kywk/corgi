package com.whippet.corgi.sdk.admin;

import com.fasterxml.jackson.annotation.JsonProperty;

/**
 * Request body for {@code PATCH /v1/admin/workspaces/{ws}/projects/{proj}/keys/{key_id}}.
 */
public final class UpdateKeyRequest {
    @JsonProperty("owner_actor_id")
    private String ownerActorId;
    @JsonProperty("owning_team")
    private String owningTeam;
    private String description;
    @JsonProperty("rate_limit_rps")
    private Integer rateLimitRps;
    @JsonProperty("max_concurrency")
    private Integer maxConcurrency;

    public UpdateKeyRequest() {}

    private UpdateKeyRequest(Builder builder) {
        this.ownerActorId = builder.ownerActorId;
        this.owningTeam = builder.owningTeam;
        this.description = builder.description;
        this.rateLimitRps = builder.rateLimitRps;
        this.maxConcurrency = builder.maxConcurrency;
    }

    public static Builder builder() {
        return new Builder();
    }

    public String getOwnerActorId() {
        return ownerActorId;
    }

    public String getOwningTeam() {
        return owningTeam;
    }

    public String getDescription() {
        return description;
    }

    public Integer getRateLimitRps() {
        return rateLimitRps;
    }

    public Integer getMaxConcurrency() {
        return maxConcurrency;
    }

    public static final class Builder {
        private String ownerActorId;
        private String owningTeam;
        private String description;
        private Integer rateLimitRps;
        private Integer maxConcurrency;

        private Builder() {}

        public Builder ownerActorId(String ownerActorId) {
            this.ownerActorId = ownerActorId;
            return this;
        }

        public Builder owningTeam(String owningTeam) {
            this.owningTeam = owningTeam;
            return this;
        }

        public Builder description(String description) {
            this.description = description;
            return this;
        }

        public Builder rateLimitRps(Integer rateLimitRps) {
            this.rateLimitRps = rateLimitRps;
            return this;
        }

        public Builder maxConcurrency(Integer maxConcurrency) {
            this.maxConcurrency = maxConcurrency;
            return this;
        }

        public UpdateKeyRequest build() {
            return new UpdateKeyRequest(this);
        }
    }
}
