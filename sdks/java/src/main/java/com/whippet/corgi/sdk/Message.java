package com.whippet.corgi.sdk;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Map;

/**
 * A2A 1.0 message payload.
 */
public final class Message {
    public static final String ROLE_USER = "ROLE_USER";
    public static final String ROLE_AGENT = "ROLE_AGENT";

    private String messageId;
    private String role;
    private List<Part> parts;
    private String taskId;
    private String contextId;
    private Map<String, Object> metadata;

    public Message() {}

    private Message(Builder builder) {
        this.messageId = builder.messageId;
        this.role = builder.role != null ? builder.role : ROLE_USER;
        this.parts = builder.parts != null ? List.copyOf(builder.parts) : Collections.emptyList();
        this.taskId = builder.taskId;
        this.contextId = builder.contextId;
        this.metadata = builder.metadata;
    }

    public static Builder builder() {
        return new Builder();
    }

    public Message withMessageId(String newMessageId) {
        Message copy = new Message();
        copy.setMessageId(newMessageId);
        copy.setRole(this.role != null ? this.role : ROLE_USER);
        copy.setParts(this.parts);
        copy.setTaskId(this.taskId);
        copy.setContextId(this.contextId);
        copy.setMetadata(this.metadata);
        return copy;
    }

    public String getMessageId() {
        return messageId;
    }

    public void setMessageId(String messageId) {
        this.messageId = messageId;
    }

    public String getRole() {
        return role;
    }

    public void setRole(String role) {
        this.role = role;
    }

    public List<Part> getParts() {
        return parts != null ? parts : Collections.emptyList();
    }

    public void setParts(List<Part> parts) {
        this.parts = parts;
    }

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

    public Map<String, Object> getMetadata() {
        return metadata;
    }

    public void setMetadata(Map<String, Object> metadata) {
        this.metadata = metadata;
    }

    public static final class Builder {
        private String messageId;
        private String role = ROLE_USER;
        private List<Part> parts = new ArrayList<>();
        private String taskId;
        private String contextId;
        private Map<String, Object> metadata;

        private Builder() {}

        public Builder messageId(String messageId) {
            this.messageId = messageId;
            return this;
        }

        public Builder role(String role) {
            this.role = role;
            return this;
        }

        public Builder parts(List<Part> parts) {
            this.parts = parts != null ? new ArrayList<>(parts) : new ArrayList<>();
            return this;
        }

        public Builder addPart(Part part) {
            if (part != null) {
                this.parts.add(part);
            }
            return this;
        }

        public Builder taskId(String taskId) {
            this.taskId = taskId;
            return this;
        }

        public Builder contextId(String contextId) {
            this.contextId = contextId;
            return this;
        }

        public Builder metadata(Map<String, Object> metadata) {
            this.metadata = metadata;
            return this;
        }

        public Message build() {
            return new Message(this);
        }
    }
}
