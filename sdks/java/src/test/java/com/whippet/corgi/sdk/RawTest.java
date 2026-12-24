package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import java.io.IOException;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import static java.nio.charset.StandardCharsets.ISO_8859_1;
import static java.nio.charset.StandardCharsets.UTF_8;
import static org.junit.jupiter.api.Assertions.*;

class RawTest {
    private static List<String> output(String raw) throws IOException {
        var texts = new ArrayList<String>();
        for (byte[] data : Receipt.outputData(raw.getBytes(UTF_8))) texts.add(new String(data, UTF_8));
        return texts;
    }

    @Test void keepsReceiptBytes() throws Exception {
        var evidence = new Evidence();
        String task = evidence.task();
        var response = new AtomicReference<String>();
        var call = new AtomicReference<String>();
        var server = Evidence.serve(exchange -> {
            call.set(exchange.getRequestMethod() + " " + exchange.getRequestURI().getPath().replace(Evidence.AGENT + "http/v1/", "")
                    + " " + new String(exchange.getRequestBody().readAllBytes(), UTF_8));
            return response.get().getBytes(UTF_8);
        });
        try {
            var agent = Evidence.agent(server);
            var client = new Client(Evidence.base(server), "token");
            response.set("{\"task\":" + task + "}\n");
            check(evidence, response.get(), client.sendMessageRaw(agent, Map.of("message", Map.of())));
            assertEquals("POST message:send {\"message\":{}}", call.get());
            response.set(" " + task);
            check(evidence, response.get(), client.getTaskRaw(agent, "t"));
            assertEquals("GET tasks/t ", call.get());
            check(evidence, response.get(), client.cancelTaskRaw(agent, "t"));
            assertEquals("POST tasks/t:cancel {}", call.get());
            for (String invalid : List.of("", "{", "{} {}", "\uFEFF{}")) {
                response.set(invalid);
                assertThrows(IOException.class, () -> client.getTaskRaw(agent, "t"), invalid);
            }
            response.set("denied");
            assertEquals(403, assertThrows(Client.ProblemDetail.class, () -> client.getTaskRaw(agent, "t")).status);
        } finally {
            server.stop(0);
        }
    }

    private static void check(Evidence evidence, String response, byte[] raw) throws IOException {
        assertArrayEquals(response.getBytes(UTF_8), raw);
        var output = Receipt.outputData(raw);
        assertEquals(1, output.size());
        assertEquals(evidence.data.get("output").asText(), new String(output.get(0), UTF_8));
        JsonNode receipt = Evidence.JSON.readTree(raw).findValue(Receipt.URI);
        assertTrue(Receipt.verifyReceipt(receipt, evidence.jwks, "t", output.get(0)));
    }

    @Test void nextRaw() throws Exception {
        byte[] events = ("\uFEFFdata: {\"n\": 1.00,\r\ndata: \"s\":\"甲\"}\r\n\r\n: ping\n\ndata: {\"n\":2}\n\ndata: {\"s\":\"乙\"}\n\n"
                + "data: {\n\ndata: 9007199254740993\n\n").getBytes(UTF_8);
        var server = Evidence.serve(exchange -> events);
        try (var stream = new Client(Evidence.base(server), "token").streamMessage(Evidence.agent(server), Map.of())) {
            assertEquals("{\"n\": 1.00,\n\"s\":\"甲\"}", new String(stream.nextRaw(), UTF_8));
            // hasNext reads ahead. nextRaw returns that event instead of skipping it.
            assertTrue(stream.iterator().hasNext());
            assertEquals("{\"n\":2}", new String(stream.nextRaw(), UTF_8));
            assertEquals("乙", stream.iterator().next().path("s").asText());
            assertThrows(IOException.class, stream::nextRaw);
            assertEquals("9007199254740993", new String(stream.nextRaw(), UTF_8));
            assertNull(stream.nextRaw());
            assertFalse(stream.iterator().hasNext());
        } finally {
            server.stop(0);
        }
    }

    @Test void outputData() throws Exception {
        String artifacts = " [ {\"parts\" : [{\"data\":1.00 }, {\"text\":\"\\\"data\\\":0\"},{ \"d\\u0061ta\":{\"data\":[1E+2,\"]\"]}}]},"
                + "{\"parts\":[{\"data\":null},{\"data\":\"é\\u00e9\"}]},{}, {\"parts\":null}] ";
        var want = List.of("1.00", "{\"data\":[1E+2,\"]\"]}", "null", "\"é\\u00e9\"");
        assertEquals(want, output("{\"artifacts\":" + artifacts + "}"));
        assertEquals(want, output(" {\"task\" : {\"artifacts\":" + artifacts + "}}\n"));
        assertEquals(List.of("-0.0"), output("{\"artifactUpdate\":{\"artifact\":{\"parts\":[{\"data\":-0.0}]},\"lastChunk\":true}}"));
        assertEquals(List.of("2"), output("{\"artifacts\":[{\"parts\":[{\"data\":1,\"data\":2}]}]}"));
        for (String none : List.of("{\"artifacts\":[{\"parts\":[{\"Data\":1}]}]}", "{}", "{\"artifacts\":null}", "{\"artifacts\":[null]}",
                "{\"task\":null}", "{\"artifactUpdate\":{}}", "{\"statusUpdate\":{\"taskId\":\"t\"}}"))
            assertEquals(List.of(), output(none), none);
        for (String invalid : List.of("", "null", "[]", "1", "{", "{} {}", "\uFEFF{}", "{\"artifacts\":{}}", "{\"artifacts\":[1]}",
                "{\"task\":[]}", "{\"artifacts\":[{\"parts\":\"x\"}]}", "{\"artifactUpdate\":{\"artifact\":[]}}"))
            assertThrows(IOException.class, () -> output(invalid), invalid);
        assertThrows(IOException.class, () -> Receipt.outputData("{\"a\":\"\u00FF\"}".getBytes(ISO_8859_1)));
    }
}
