package com.whippet.corgi.sdk.admin;

import com.fasterxml.jackson.annotation.JsonProperty;

import java.util.Collections;
import java.util.List;
import java.util.Map;

/**
 * Response returned by {@code GET /v1/admin/session}, {@code POST /v1/admin/session},
 * and {@code POST /v1/admin/session/ldap}.
 */
public final class AdminSession {
    private Actor actor;
    private List<RoleAssignment> assignments;
    private List<WorkspaceScope> workspaces;

    public AdminSession() {}

    public Actor getActor() {
        return actor;
    }

    public void setActor(Actor actor) {
        this.actor = actor;
    }

    public List<RoleAssignment> getAssignments() {
        return assignments != null ? assignments : Collections.emptyList();
    }

    public void setAssignments(List<RoleAssignment> assignments) {
        this.assignments = assignments;
    }

    public List<WorkspaceScope> getWorkspaces() {
        return workspaces != null ? workspaces : Collections.emptyList();
    }

    public void setWorkspaces(List<WorkspaceScope> workspaces) {
        this.workspaces = workspaces;
    }

    public static final class Actor {
        private String kind;
        private String id;
        private String role;

        public Actor() {}

        public String getKind() {
            return kind;
        }

        public void setKind(String kind) {
            this.kind = kind;
        }

        public String getId() {
            return id;
        }

        public void setId(String id) {
            this.id = id;
        }

        public String getRole() {
            return role;
        }

        public void setRole(String role) {
            this.role = role;
        }
    }

    public static final class RoleAssignment {
        private String id;
        private String role;
        private Map<String, Object> scope;
        private List<String> permissions;
        private Integer revision;
        private List<String> actions;

        public RoleAssignment() {}

        public String getId() {
            return id;
        }

        public void setId(String id) {
            this.id = id;
        }

        public String getRole() {
            return role;
        }

        public void setRole(String role) {
            this.role = role;
        }

        public Map<String, Object> getScope() {
            return scope;
        }

        public void setScope(Map<String, Object> scope) {
            this.scope = scope;
        }

        public List<String> getPermissions() {
            return permissions != null ? permissions : Collections.emptyList();
        }

        public void setPermissions(List<String> permissions) {
            this.permissions = permissions;
        }

        public Integer getRevision() {
            return revision;
        }

        public void setRevision(Integer revision) {
            this.revision = revision;
        }

        public List<String> getActions() {
            return actions != null ? actions : Collections.emptyList();
        }

        public void setActions(List<String> actions) {
            this.actions = actions;
        }
    }

    public static final class WorkspaceScope {
        private String id;
        @JsonProperty("project_ids")
        private List<String> projectIds;

        public WorkspaceScope() {}

        public String getId() {
            return id;
        }

        public void setId(String id) {
            this.id = id;
        }

        public List<String> getProjectIds() {
            return projectIds != null ? projectIds : Collections.emptyList();
        }

        public void setProjectIds(List<String> projectIds) {
            this.projectIds = projectIds;
        }
    }
}
