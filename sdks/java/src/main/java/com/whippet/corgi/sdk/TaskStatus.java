package com.whippet.corgi.sdk;

import java.time.Instant;

/**
 * Status object embedded in {@link Task} and {@link StreamEvent.TaskStatusUpdateEvent}.
 */
public final class TaskStatus {
    private String state;
    private Message message;
    private Instant timestamp;

    public TaskStatus() {}

    public TaskStatus(String state, Message message, Instant timestamp) {
        this.state = state;
        this.message = message;
        this.timestamp = timestamp;
    }

    public String getState() {
        return state;
    }

    public void setState(String state) {
        this.state = state;
    }

    public Message getMessage() {
        return message;
    }

    public void setMessage(Message message) {
        this.message = message;
    }

    public Instant getTimestamp() {
        return timestamp;
    }

    public void setTimestamp(Instant timestamp) {
        this.timestamp = timestamp;
    }
}
