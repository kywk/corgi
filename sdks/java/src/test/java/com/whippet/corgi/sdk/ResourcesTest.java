package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.*;

class ResourcesTest {
    private static final ObjectMapper JSON = new ObjectMapper();

    // Later v1 releases may add fields, which must not break clients.
    @Test void usedResources() throws Exception {
        var used = Resources.used(JSON.readTree("""
                {"id":"t","later":1,"metadata":{"%s":{"later":[],"harnesses":[],"skills":[
                  {"resourceId":"r","slug":"summary","revision":3,"sha256":"ab","confirmed":true,"later":1},
                  {"resourceId":"q","slug":"other","revision":1,"sha256":"cd"}]}}}
                """.formatted(Resources.URI)));
        assertEquals(new Resources.Item("r", "summary", 3, "ab", true), used.skills().get(0));
        assertFalse(used.skills().get(1).confirmed());
        assertTrue(used.harnesses().isEmpty());
        assertNull(Resources.used(null));
        assertNull(Resources.used(JSON.readTree("{}")));
        assertNull(Resources.used(JSON.readTree("{\"metadata\":{\"%s\":{\"skills\":1}}}".formatted(Resources.URI))));
    }
}
