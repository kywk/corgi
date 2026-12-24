package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.util.ArrayList;
import java.util.List;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.*;

class UsageTest {
    private static JsonNode task(String record) throws Exception {
        return new ObjectMapper().readTree("{\"metadata\":{\"%s\":%s}}".formatted(Usage.URI, record));
    }

    @Test void zeroDiffersFromNotReported() throws Exception {
        assertEquals(new Usage("a", "m", 0L, null, "0.010", "USD"), Usage.reported(task("""
                {"attemptId":"a","modelProfile":"m","inputTokens":0,"estimatedCost":"0.010","currency":"USD","later":1}""")));
    }

    @Test void nullTokenCountIsNotReported() throws Exception {
        assertEquals(new Usage(null, null, null, 3L, "1", "USD"), Usage.reported(task("""
                {"inputTokens":null,"outputTokens":3,"estimatedCost":"1","currency":"USD"}""")));
    }

    @Test void unreadable() throws Exception {
        assertNull(Usage.reported(null));
        assertNull(Usage.reported(new ObjectMapper().readTree("{}")));
        var bad = new ArrayList<>(List.of("\"x\"", "null", "{}", "{\"estimatedCost\":\"1\"}", "{\"currency\":\"USD\"}",
                "{\"estimatedCost\":1,\"currency\":\"USD\"}", "{\"estimatedCost\":\"1\",\"currency\":1}"));
        for (var name : List.of("inputTokens", "outputTokens"))
            for (var count : List.of("-1", "1.5", "\"1\"", "true", "{}", "1e30"))
                bad.add("{\"estimatedCost\":\"1\",\"currency\":\"USD\",\"%s\":%s}".formatted(name, count));
        for (var record : bad) assertNull(Usage.reported(task(record)), record);
    }
}
