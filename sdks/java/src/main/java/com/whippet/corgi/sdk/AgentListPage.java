package com.whippet.corgi.sdk;

import com.fasterxml.jackson.annotation.JsonProperty;

import java.util.Collections;
import java.util.List;

/**
 * Paginated response for {@code GET /v1/projects/{project}/agents}.
 */
public final class AgentListPage {
    private List<AgentListItem> items;
    @JsonProperty("next_cursor")
    private String nextCursor;

    public AgentListPage() {}

    public AgentListPage(List<AgentListItem> items, String nextCursor) {
        this.items = items;
        this.nextCursor = nextCursor;
    }

    public List<AgentListItem> getItems() {
        return items != null ? items : Collections.emptyList();
    }

    public void setItems(List<AgentListItem> items) {
        this.items = items;
    }

    public String getNextCursor() {
        return nextCursor;
    }

    public void setNextCursor(String nextCursor) {
        this.nextCursor = nextCursor;
    }
}
