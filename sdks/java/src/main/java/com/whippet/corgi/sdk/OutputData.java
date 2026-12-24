package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.ObjectMapper;
import java.io.IOException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/** Finds output values in JSON without encoding them again. */
final class OutputData {
    private OutputData() {}
    private static final ObjectMapper JSON = new ObjectMapper();
    private static final byte[] NULL = {'n', 'u', 'l', 'l'};

    static List<byte[]> read(byte[] raw) throws IOException {
        StrictJson.requireValid(raw);
        if (raw[skipSpace(raw, 0)] != '{') throw new IOException("Expected a JSON object");
        var top = members(raw);
        List<byte[]> artifacts;
        if (top.containsKey("artifactUpdate")) {
            byte[] artifact = members(top.get("artifactUpdate")).get("artifact");
            artifacts = artifact == null ? List.of() : List.of(artifact);
        } else {
            artifacts = elements((top.containsKey("task") ? members(top.get("task")) : top).get("artifacts"));
        }
        var output = new ArrayList<byte[]>();
        for (byte[] artifact : artifacts) {
            for (byte[] part : elements(members(artifact).get("parts"))) {
                byte[] data = members(part).get("data");
                if (data != null) output.add(data);
            }
        }
        return output;
    }

    private static Map<String, byte[]> members(byte[] raw) throws IOException {
        var items = split(raw, '{');
        var members = new HashMap<String, byte[]>();
        for (int i = 0; i < items.size(); i += 2) members.put(JSON.readValue(items.get(i), String.class), items.get(i + 1));
        return members;
    }

    private static List<byte[]> elements(byte[] raw) throws IOException { return split(raw, '['); }

    /**
     * Splits a valid JSON object or array into the original bytes of its direct keys and values.
     * A missing or null field has no items. Any other type fails.
     */
    private static List<byte[]> split(byte[] raw, char open) throws IOException {
        if (raw == null || Arrays.equals(raw, NULL)) return List.of();
        int i = skipSpace(raw, 0);
        if (raw[i++] != open) throw new IOException("Unexpected JSON type");
        var items = new ArrayList<byte[]>();
        while (true) {
            i = skipSpace(raw, i);
            if (raw[i] == '}' || raw[i] == ']') return items;
            if (raw[i] == ',' || raw[i] == ':') {
                i++;
                continue;
            }
            int end = valueEnd(raw, i);
            items.add(Arrays.copyOfRange(raw, i, end));
            i = end;
        }
    }

    private static int skipSpace(byte[] raw, int i) {
        while (" \t\r\n".indexOf(raw[i]) >= 0) i++;
        return i;
    }

    private static int valueEnd(byte[] raw, int i) {
        int depth = 0;
        do {
            switch (raw[i]) {
                case '"' -> i = stringEnd(raw, i);
                case '{', '[' -> { depth++; i++; }
                case '}', ']' -> { depth--; i++; }
                default -> i++;
            }
        } while (depth > 0 || " \t\r\n,:{}[]\"".indexOf(raw[i]) < 0);
        return i;
    }

    private static int stringEnd(byte[] raw, int i) {
        for (i++; raw[i] != '"'; i++) if (raw[i] == '\\') i++;
        return i + 1;
    }
}
