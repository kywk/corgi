package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import java.util.ArrayList;
import java.util.List;

/** The Skill and Harness versions given to the Agent for the latest attempt. */
public record Resources(List<Item> skills, List<Item> harnesses) {
    public static final String URI = "https://corgi.internal/ext/resources/v1";

    /** Confirmed means the Agent reported loading exactly the content with this SHA-256. */
    public record Item(String resourceId, String slug, long revision, String sha256, boolean confirmed) {}

    /** Returns null when the Task has no readable record. */
    public static Resources used(JsonNode task) {
        if (task == null) return null;
        JsonNode record = task.path("metadata").path(URI);
        if (!record.path("skills").isArray() || !record.path("harnesses").isArray()) return null;
        return new Resources(items(record.path("skills")), items(record.path("harnesses")));
    }

    private static List<Item> items(JsonNode list) {
        var items = new ArrayList<Item>();
        for (JsonNode item : list)
            items.add(new Item(item.path("resourceId").textValue(), item.path("slug").textValue(),
                    item.path("revision").longValue(), item.path("sha256").textValue(), item.path("confirmed").booleanValue()));
        return List.copyOf(items);
    }
}
