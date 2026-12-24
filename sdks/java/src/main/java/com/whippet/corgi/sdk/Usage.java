package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;

/**
 * What the Agent reported for the latest attempt. The Gateway does not verify it, and the receipt
 * does not cover it. Null means that the Agent did not report the field. estimatedCost is a decimal
 * string.
 */
public record Usage(String attemptId, String modelProfile, Long inputTokens, Long outputTokens,
                    String estimatedCost, String currency) {
    public static final String URI = "https://corgi.internal/ext/usage/v1";

    /** Returns null when the Task has no readable record, which does not mean that the task was free. */
    public static Usage reported(JsonNode task) {
        if (task == null) return null;
        JsonNode record = task.path("metadata").path(URI);
        JsonNode input = record.path("inputTokens"), output = record.path("outputTokens");
        if (!record.path("estimatedCost").isTextual() || !record.path("currency").isTextual()
                || !readable(input) || !readable(output)) return null;
        return new Usage(record.path("attemptId").textValue(), record.path("modelProfile").textValue(),
                count(input), count(output), record.path("estimatedCost").textValue(), record.path("currency").textValue());
    }

    private static boolean absent(JsonNode count) { return count.isMissingNode() || count.isNull(); }

    private static boolean readable(JsonNode count) {
        return absent(count) || count.canConvertToExactIntegral() && count.canConvertToLong() && count.longValue() >= 0;
    }

    private static Long count(JsonNode count) { return absent(count) ? null : count.longValue(); }
}
