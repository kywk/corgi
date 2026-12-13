package com.whippet.corgi.sdk.admin;

/**
 * Optional query filters for {@code GET /v1/admin/key-requests}.
 */
public final class ListKeyRequestsQuery {
    private final String workspaceId;
    private final String projectId;
    private final String status;

    private ListKeyRequestsQuery(Builder builder) {
        this.workspaceId = builder.workspaceId;
        this.projectId = builder.projectId;
        this.status = builder.status;
    }

    public static Builder builder() {
        return new Builder();
    }

    public String getWorkspaceId() {
        return workspaceId;
    }

    public String getProjectId() {
        return projectId;
    }

    public String getStatus() {
        return status;
    }

    public static final class Builder {
        private String workspaceId;
        private String projectId;
        private String status;

        private Builder() {}

        public Builder workspaceId(String workspaceId) {
            this.workspaceId = workspaceId;
            return this;
        }

        public Builder projectId(String projectId) {
            this.projectId = projectId;
            return this;
        }

        public Builder status(String status) {
            this.status = status;
            return this;
        }

        public ListKeyRequestsQuery build() {
            return new ListKeyRequestsQuery(this);
        }
    }
}
