package com.whippet.corgi.sdk;

import com.fasterxml.jackson.annotation.JsonProperty;

/**
 * An entry in the {@code GET /v1/projects/{project}/agents} paginated catalog.
 */
public final class AgentListItem {
    private String alias;
    @JsonProperty("card_url")
    private String cardUrl;

    public AgentListItem() {}

    public AgentListItem(String alias, String cardUrl) {
        this.alias = alias;
        this.cardUrl = cardUrl;
    }

    public String getAlias() {
        return alias;
    }

    public void setAlias(String alias) {
        this.alias = alias;
    }

    public String getCardUrl() {
        return cardUrl;
    }

    public void setCardUrl(String cardUrl) {
        this.cardUrl = cardUrl;
    }
}
