package com.whippet.corgi.sdk.admin;

import com.fasterxml.jackson.annotation.JsonProperty;

import java.time.Instant;

/**
 * Request body for {@code POST /v1/admin/workspaces/{ws}/projects/{proj}/key-requests}.
 */
public final class CreateKeyRequestInput {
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

    public CreateKeyRequestInput() {}

    private CreateKeyRequestInput(Builder builder) {
        this.name = builder.name;
        this.environment = builder.environment;
        this.ownerActorId = builder.ownerActorId;
        this.owningTeam = builder.owningTeam;
        this.description = builder.description;
        this.expiresAt = builder.expiresAt;
        this.replacesLineageId = builder.replacesLineageId;
    }

    public static Builder builder() {
        return new Builder();
    }

    public String getName() {
        return name;
    }

    public String getEnvironment() {
        return environment;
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

    public Instant getExpiresAt() {
        return expiresAt;
    }

    public String getReplacesLineageId() {
        return replacesLineageId;
    }

    public static final class Builder {
        private String name;
        private String environment = "prod";
        private String ownerActorId;
        private String owningTeam;
        private String description;
        private Instant expiresAt;
        private String replacesLineageId;

        private Builder() {}

        public Builder name(String name) {
            this.name = name;
            return this;
        }

        public Builder environment(String environment) {
            this.environment = environment;
            return this;
        }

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

        public Builder expiresAt(Instant expiresAt) {
            this.expiresAt = expiresAt;
            return this;
        }

        public Builder replacesLineageId(String replacesLineageId) {
            this.replacesLineageId = replacesLineageId;
            return this;
        }

        public CreateKeyRequestInput build() {
            return new CreateKeyRequestInput(this);
        }
    }
}
