package com.whippet.corgi.sdk.admin;

import java.util.List;

public record ProjectGrant(String projectId, boolean enabled, List<String> actions, List<String> targets,
                           boolean createSubproject) {
    public ProjectGrant {
        if (projectId == null || projectId.isBlank() || createSubproject)
            throw new IllegalArgumentException("A project ID is required and subproject creation is disabled");
        actions = actions == null ? List.of() : List.copyOf(actions);
        targets = targets == null ? List.of() : List.copyOf(targets);
    }

    static List<ProjectGrant> validate(List<ProjectGrant> grants) {
        if (grants == null || grants.stream().noneMatch(ProjectGrant::enabled))
            throw new IllegalArgumentException("At least one enabled project is required");
        if (grants.stream().map(ProjectGrant::projectId).distinct().count() != grants.size())
            throw new IllegalArgumentException("Duplicate project");
        return List.copyOf(grants);
    }
}
