package com.whippet.corgi.sdk.admin;

import com.fasterxml.jackson.annotation.JsonProperty;

import java.time.Instant;

/**
 * Request body for {@code POST /v1/admin/workspaces/{ws}/projects/{proj}/keys/{key_id}/rotate}.
 */
public final class RotateKeyRequest {
    @JsonProperty("expires_at")
    private Instant expiresAt;
    @JsonProperty("overlap_days")
    private Integer overlapDays;

    public RotateKeyRequest() {}

    private RotateKeyRequest(Builder builder) {
        this.expiresAt = builder.expiresAt;
        this.overlapDays = builder.overlapDays;
    }

    public static Builder builder() {
        return new Builder();
    }

    public Instant getExpiresAt() {
        return expiresAt;
    }

    public Integer getOverlapDays() {
        return overlapDays;
    }

    public static final class Builder {
        private Instant expiresAt;
        private Integer overlapDays;

        private Builder() {}

        public Builder expiresAt(Instant expiresAt) {
            this.expiresAt = expiresAt;
            return this;
        }

        public Builder overlapDays(Integer overlapDays) {
            this.overlapDays = overlapDays;
            return this;
        }

        public RotateKeyRequest build() {
            return new RotateKeyRequest(this);
        }
    }
}
