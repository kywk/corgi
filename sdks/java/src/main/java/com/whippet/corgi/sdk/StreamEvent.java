package com.whippet.corgi.sdk;

import java.util.Map;

/**
 * Represents an SSE event emitted by {@code POST /message:stream} or {@code POST /tasks/{id}:subscribe}.
 */
public final class StreamEvent {
    public enum Kind {
        TASK,
        ARTIFACT_UPDATE,
        STATUS_UPDATE,
        MESSAGE
    }

    private final Kind kind;
    private final Task task;
    private final TaskArtifactUpdateEvent artifactUpdate;
    private final TaskStatusUpdateEvent statusUpdate;
    private final Message message;
    private final String rawData;

    private StreamEvent(
            Kind kind,
            Task task,
            TaskArtifactUpdateEvent artifactUpdate,
            TaskStatusUpdateEvent statusUpdate,
            Message message,
            String rawData) {
        this.kind = kind;
        this.task = task;
        this.artifactUpdate = artifactUpdate;
        this.statusUpdate = statusUpdate;
        this.message = message;
        this.rawData = rawData;
    }

    public static StreamEvent ofTask(Task task, String rawData) {
        return new StreamEvent(Kind.TASK, task, null, null, null, rawData);
    }

    public static StreamEvent ofArtifactUpdate(TaskArtifactUpdateEvent event, String rawData) {
        return new StreamEvent(Kind.ARTIFACT_UPDATE, null, event, null, null, rawData);
    }

    public static StreamEvent ofStatusUpdate(TaskStatusUpdateEvent event, String rawData) {
        return new StreamEvent(Kind.STATUS_UPDATE, null, null, event, null, rawData);
    }

    public static StreamEvent ofMessage(Message message, String rawData) {
        return new StreamEvent(Kind.MESSAGE, null, null, null, message, rawData);
    }

    public Kind getKind() {
        return kind;
    }

    public Task getTask() {
        return task;
    }

    public TaskArtifactUpdateEvent getArtifactUpdate() {
        return artifactUpdate;
    }

    public TaskStatusUpdateEvent getStatusUpdate() {
        return statusUpdate;
    }

    public Message getMessage() {
        return message;
    }

    public String getRawData() {
        return rawData;
    }

    public static final class TaskArtifactUpdateEvent {
        private String taskId;
        private String contextId;
        private Artifact artifact;
        private Boolean append;
        private Boolean lastChunk;
        private Map<String, Object> metadata;

        public TaskArtifactUpdateEvent() {}

        public String getTaskId() {
            return taskId;
        }

        public void setTaskId(String taskId) {
            this.taskId = taskId;
        }

        public String getContextId() {
            return contextId;
        }

        public void setContextId(String contextId) {
            this.contextId = contextId;
        }

        public Artifact getArtifact() {
            return artifact;
        }

        public void setArtifact(Artifact artifact) {
            this.artifact = artifact;
        }

        public Boolean getAppend() {
            return append;
        }

        public void setAppend(Boolean append) {
            this.append = append;
        }

        public Boolean getLastChunk() {
            return lastChunk;
        }

        public void setLastChunk(Boolean lastChunk) {
            this.lastChunk = lastChunk;
        }

        public Map<String, Object> getMetadata() {
            return metadata;
        }

        public void setMetadata(Map<String, Object> metadata) {
            this.metadata = metadata;
        }
    }

    public static final class TaskStatusUpdateEvent {
        private String taskId;
        private String contextId;
        private TaskStatus status;
        private Map<String, Object> metadata;

        public TaskStatusUpdateEvent() {}

        public String getTaskId() {
            return taskId;
        }

        public void setTaskId(String taskId) {
            this.taskId = taskId;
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

        public Map<String, Object> getMetadata() {
            return metadata;
        }

        public void setMetadata(Map<String, Object> metadata) {
            this.metadata = metadata;
        }
    }
}
