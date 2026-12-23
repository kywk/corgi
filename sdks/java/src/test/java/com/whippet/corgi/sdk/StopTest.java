package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.*;

class StopTest {
    @Test void requiresBothObservations() {
        var task = new ObjectMapper().createObjectNode().put("id", "t");
        task.putObject("status").put("state", "TASK_STATE_CANCELED");
        var e = task.putObject("metadata").putObject(Stop.URI)
                .put("taskId", "t").put("attemptId", "a").put("agentId", "n").put("canceledAtMs", 1);
        assertFalse(Stop.confirmed(task, "t", "a", "n"));
        e.put("stoppedAtMs", 3);
        assertFalse(Stop.confirmed(task, "t", "a", "n"));
        e.put("releasedAtMs", 2);
        assertFalse(Stop.confirmed(task, "t", "a", "n"));
        e.put("releasedAtMs", 4);
        assertTrue(Stop.confirmed(task, "t", "a", "n"));
        assertFalse(Stop.confirmed(task, "t", "wrong", "n"));
    }
}
