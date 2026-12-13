package com.whippet.corgi.sdk;

/**
 * Response envelope returned by {@code POST /message:send}.
 */
public final class SendMessageResponse {
    private Task task;
    private Message message;

    public SendMessageResponse() {}

    public Task getTask() {
        return task;
    }

    public void setTask(Task task) {
        this.task = task;
    }

    public Message getMessage() {
        return message;
    }

    public void setMessage(Message message) {
        this.message = message;
    }
}
