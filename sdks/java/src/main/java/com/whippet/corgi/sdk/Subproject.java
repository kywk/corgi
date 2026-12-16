package com.whippet.corgi.sdk;

import java.util.List;

/** Read-only child snapshot. It has no connection, heartbeat or invocation methods. */
public record Subproject(String id, String parentProjectId, String externalProjectId, String name,
                         Status status, long revision, int configured, int available, int total,
                         Permissions permissions) {
    public enum Status {
        ARCHIVED, SUSPENDED, AVAILABLE, PARTIALLY_AVAILABLE, PENDING_CONFIGURATION, UNAVAILABLE
    }

    public record Permissions(boolean access, boolean createSubproject, boolean rename, boolean archive) {}

    public record Error(String code, String message) {}
    public record StatusResult(Integer index, Subproject subproject, Error error) {}
    record StatusResponse(List<StatusResult> results) {}

    public record Page(List<Subproject> subprojects, String nextCursor) {
        public Page { subprojects = List.copyOf(subprojects); }
    }

    public record Detail(String id, String parentProjectId, String externalProjectId, String name,
                         Status status, long revision, int configured, int available, int total,
                         Permissions permissions, List<PlanResult.AgentStatus> agents) {
        public Detail { agents = List.copyOf(agents); }
    }
}
