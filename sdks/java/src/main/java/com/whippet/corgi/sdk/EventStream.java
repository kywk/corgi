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
    // SSE syntax is ASCII. Latin-1 keeps every byte of the UTF-8 content.
    private final BufferedReader input;
    private final ObjectReader json;
    private boolean first = true;
    /** Read by the iterator but not returned yet. */
    private byte[] unread;

    EventStream(InputStream body, ObjectMapper mapper) {
        input = new BufferedReader(new InputStreamReader(body, StandardCharsets.ISO_8859_1));
        json = mapper.readerFor(JsonNode.class).with(DeserializationFeature.FAIL_ON_TRAILING_TOKENS);
    }

    /**
     * Returns the original JSON bytes of the next event, or null at the end. Lines of a multi-line
     * event are joined with a line feed. Shares its position with the iterator.
     */
    public byte[] nextRaw() throws IOException {
        byte[] event = unread != null ? unread : readEvent();
        unread = null;
        return event == null ? null : StrictJson.requireValid(event);
    }

    private byte[] readEvent() throws IOException {
        var data = new ArrayList<String>();
        String line;
        while ((line = input.readLine()) != null) {
            if (first && line.startsWith("\u00EF\u00BB\u00BF")) line = line.substring(3);
            first = false;
            if (line.isEmpty() && !data.isEmpty())
                return String.join("\n", data).getBytes(StandardCharsets.ISO_8859_1);
            if (line.equals("data")) data.add("");
            if (line.startsWith("data:")) data.add(line.substring(line.startsWith("data: ") ? 6 : 5));
        }
        return null;
    }

    private final Iterator<JsonNode> events = new Iterator<>() {
        private JsonNode pending;
        private boolean done;

        public boolean hasNext() {
            if (!done && unread == null) {
                try {
                    byte[] event = readEvent();
                    done = event == null;
                    if (!done) pending = json.readValue(new String(event, StandardCharsets.UTF_8));
                    unread = event;
                } catch (IOException e) {
                    throw new UncheckedIOException(e);
                }
            }
            return !done;
        }

        public JsonNode next() {
            if (!hasNext()) throw new NoSuchElementException();
            unread = null;
            return pending;
        }
    };

    public Iterator<JsonNode> iterator() { return events; }
    public void close() throws IOException { input.close(); }
}
