package com.whippet.corgi.sdk;

/**
 * Query parameters for {@code GET /tasks}.
 */
public final class ListTasksQuery {
    private final String contextId;
    private final String status;
    private final Integer pageSize;
    private final String pageToken;
    private final Integer historyLength;
    private final Boolean includeArtifacts;

    private ListTasksQuery(Builder builder) {
        this.contextId = builder.contextId;
        this.status = builder.status;
        this.pageSize = builder.pageSize;
        this.pageToken = builder.pageToken;
        this.historyLength = builder.historyLength;
        this.includeArtifacts = builder.includeArtifacts;
    }

    public static Builder builder() {
        return new Builder();
    }

    public String getContextId() {
        return contextId;
    }

    public String getStatus() {
        return status;
    }

    public Integer getPageSize() {
        return pageSize;
    }

    public String getPageToken() {
        return pageToken;
    }

    public Integer getHistoryLength() {
        return historyLength;
    }

    public Boolean getIncludeArtifacts() {
        return includeArtifacts;
    }

    public static final class Builder {
        private String contextId;
        private String status;
        private Integer pageSize;
        private String pageToken;
        private Integer historyLength;
        private Boolean includeArtifacts;

        private Builder() {}

        public Builder contextId(String contextId) {
            this.contextId = contextId;
            return this;
        }

        public Builder status(String status) {
            this.status = status;
            return this;
        }

        public Builder pageSize(Integer pageSize) {
            this.pageSize = pageSize;
            return this;
        }

        public Builder pageToken(String pageToken) {
            this.pageToken = pageToken;
            return this;
        }

        public Builder historyLength(Integer historyLength) {
            this.historyLength = historyLength;
            return this;
        }

        public Builder includeArtifacts(Boolean includeArtifacts) {
            this.includeArtifacts = includeArtifacts;
            return this;
        }

        public ListTasksQuery build() {
            return new ListTasksQuery(this);
        }
    }
}
