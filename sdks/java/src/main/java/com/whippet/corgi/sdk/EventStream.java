package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.DeserializationFeature;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.ObjectReader;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.util.Iterator;
import java.util.NoSuchElementException;
import java.util.ArrayList;

/** Single-pass A2A event stream. Close with try-with-resources. */
public final class EventStream implements Iterable<JsonNode>, AutoCloseable {
    private final BufferedReader input;
    private final ObjectReader json;
    private boolean first = true;

    EventStream(InputStream body, ObjectMapper mapper) {
        input = new BufferedReader(new InputStreamReader(body, StandardCharsets.UTF_8));
        json = mapper.readerFor(JsonNode.class).with(DeserializationFeature.FAIL_ON_TRAILING_TOKENS);
    }

    private JsonNode readEvent() throws IOException {
        var data = new ArrayList<String>();
        String line;
        while ((line = input.readLine()) != null) {
            if (first && line.startsWith("\uFEFF")) line = line.substring(1);
            first = false;
            if (line.isEmpty() && !data.isEmpty()) return json.readValue(String.join("\n", data));
            if (line.equals("data")) data.add("");
            if (line.startsWith("data:")) data.add(line.substring(line.startsWith("data: ") ? 6 : 5));
        }
        return null;
    }

    private final Iterator<JsonNode> events = new Iterator<>() {
        private JsonNode pending;
        private boolean done;

        public boolean hasNext() {
            if (!done && pending == null) {
                try {
                    pending = readEvent();
                    done = pending == null;
                } catch (IOException e) {
                    throw new UncheckedIOException(e);
                }
            }
            return !done;
        }

        public JsonNode next() {
            if (!hasNext()) throw new NoSuchElementException();
            var result = pending;
            pending = null;
            return result;
        }
    };

    public Iterator<JsonNode> iterator() { return events; }
    public void close() throws IOException { input.close(); }
}
