package com.whippet.corgi.sdk;

import java.util.Objects;

/** Keep the entire result unchanged when replaying a submission. */
public record ToolResult(String toolCallId, String messageId, String status, Object output) {
    public ToolResult {
        if (toolCallId == null || toolCallId.isBlank()) throw new IllegalArgumentException("Expected toolCallId");
        NativeMessage.checked(messageId);
        if (!"completed".equals(status) && !"failed".equals(status))
            throw new IllegalArgumentException("Expected completed or failed");
        Objects.requireNonNull(output, "output");
    }
}
