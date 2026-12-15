package com.whippet.corgi.sdk.admin;

import com.fasterxml.jackson.annotation.JsonProperty;

import java.util.Collections;
import java.util.List;

/**
 * Request body for {@code PUT /v1/admin/workspaces/{ws}/projects/{proj}/consumers/{consumer_id}}.
 */
public final class ConsumerGrant {
    private boolean enabled;
    private List<String> actions;
    private List<String> targets;
    private String issuer;
    @JsonProperty("client_id")
    private String clientId;
    private String accessClient;

    public ConsumerGrant() {}

    private ConsumerGrant(Builder builder) {
        this.enabled = builder.enabled;
        this.actions = builder.actions != null ? List.copyOf(builder.actions) : Collections.emptyList();
        this.targets = builder.targets != null ? List.copyOf(builder.targets) : Collections.emptyList();
        this.issuer = builder.issuer;
        this.clientId = builder.clientId;
        this.accessClient = builder.accessClient;
    }

    public static Builder builder() {
        return new Builder();
    }

    public boolean isEnabled() {
        return enabled;
    }

    public void setEnabled(boolean enabled) {
        this.enabled = enabled;
    }

    public List<String> getActions() {
        return actions != null ? actions : Collections.emptyList();
    }

    public void setActions(List<String> actions) {
        this.actions = actions;
    }

    public List<String> getTargets() {
        return targets != null ? targets : Collections.emptyList();
    }

    public void setTargets(List<String> targets) {
        this.targets = targets;
    }

    public String getIssuer() {
        return issuer;
    }

    public void setIssuer(String issuer) {
        this.issuer = issuer;
    }

    public String getAccessClient() {
        return accessClient;
    }

    public void setAccessClient(String accessClient) {
        this.accessClient = accessClient;
    }

    public String getClientId() {
        return clientId;
    }

    public void setClientId(String clientId) {
        this.clientId = clientId;
    }

    public static final class Builder {
        private boolean enabled;
        private List<String> actions = Collections.emptyList();
        private List<String> targets = Collections.emptyList();
        private String issuer;
        private String clientId;
        private String accessClient;

        private Builder() {}

        public Builder enabled(boolean enabled) {
            this.enabled = enabled;
            return this;
        }

        public Builder actions(List<String> actions) {
            this.actions = actions;
            return this;
        }

        public Builder targets(List<String> targets) {
            this.targets = targets;
            return this;
        }

        public Builder issuer(String issuer) {
            this.issuer = issuer;
            return this;
        }

        public Builder clientId(String clientId) {
            this.clientId = clientId;
            return this;
        }

        public Builder accessClient(String accessClient) {
            this.accessClient = accessClient;
            return this;
        }

        public ConsumerGrant build() {
            return new ConsumerGrant(this);
        }
    }
}
