package com.whippet.corgi.sdk.admin;

import com.fasterxml.jackson.annotation.JsonProperty;

import java.util.Collections;
import java.util.List;

/**
 * Consumer authorization configuration returned by admin consumer routes.
 */
public final class ConsumerView {
    @JsonProperty("consumer_id")
    private String consumerId;
    private boolean enabled;
    private List<String> actions;
    private List<String> targets;
    private String issuer;
    @JsonProperty("client_id")
    private String clientId;
    private String accessClient;

    public ConsumerView() {}

    public String getConsumerId() {
        return consumerId;
    }

    public void setConsumerId(String consumerId) {
        this.consumerId = consumerId;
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
}
