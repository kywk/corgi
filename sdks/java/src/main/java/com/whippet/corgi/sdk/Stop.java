package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;

public final class Stop {
    public static final String URI = "https://corgi.internal/ext/stop/v1";

    private Stop() {}

    public static boolean confirmed(JsonNode task, String taskId, String attemptId, String agentId) {
        if (task == null || !"TASK_STATE_CANCELED".equals(task.path("status").path("state").textValue()))
            return false;
        JsonNode e = task.path("metadata").path(URI);
        if (!matches(task, "id", taskId) || !matches(e, "taskId", taskId)
                || !matches(e, "attemptId", attemptId) || !matches(e, "agentId", agentId)) return false;
        long previous = 0;
        for (String key : new String[]{"canceledAtMs", "stoppedAtMs", "releasedAtMs"}) {
            JsonNode time = e.path(key);
            if (!time.isIntegralNumber() || !time.canConvertToLong()
                    || time.longValue() <= 0 || time.longValue() < previous) return false;
            previous = time.longValue();
        }
        return previous <= System.currentTimeMillis();
    }

    private static boolean matches(JsonNode object, String field, String expected) {
        return expected != null && !expected.isBlank() && expected.equals(object.path(field).textValue());
    }
}
