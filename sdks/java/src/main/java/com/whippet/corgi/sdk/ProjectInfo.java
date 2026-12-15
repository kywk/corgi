package com.whippet.corgi.sdk;

import java.util.List;
import com.fasterxml.jackson.annotation.JsonProperty;

public record ProjectInfo(String id, String slug, String name, String parentProjectId, Permissions permissions) {
    public record Permissions(boolean access, boolean createSubproject, List<String> actions) {
        public Permissions { actions = List.copyOf(actions); }
    }
    public record Page(List<ProjectInfo> items, @JsonProperty("next_cursor") String nextCursor) {}
}
