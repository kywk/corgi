package com.whippet.corgi.sdk;

import java.util.Collections;
import java.util.List;
import java.util.Map;

/**
 * A2A 1.0 Task resource.
 */
public final class Task {
    private String id;
    private String contextId;
    private TaskStatus status;
    private List<Artifact> artifacts;
    private List<Message> history;
    private Map<String, Object> metadata;

    public Task() {}

    public String getId() {
        return id;
    }

    public void setId(String id) {
        this.id = id;
    }

    public String getContextId() {
        return contextId;
    }

    public void setContextId(String contextId) {
        this.contextId = contextId;
    }

    public TaskStatus getStatus() {
        return status;
    }

    public void setStatus(TaskStatus status) {
        this.status = status;
    }

    public String getState() {
        return status != null ? status.getState() : null;
    }

    public List<Artifact> getArtifacts() {
        return artifacts != null ? artifacts : Collections.emptyList();
    }

    public void setArtifacts(List<Artifact> artifacts) {
        this.artifacts = artifacts;
    }

    public List<Message> getHistory() {
        return history != null ? history : Collections.emptyList();
    }

    public void setHistory(List<Message> history) {
        this.history = history;
    }

    public Map<String, Object> getMetadata() {
        return metadata;
    }

    public void setMetadata(Map<String, Object> metadata) {
        this.metadata = metadata;
    }
}
