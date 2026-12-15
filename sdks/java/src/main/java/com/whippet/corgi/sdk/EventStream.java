package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.util.Iterator;
import java.util.NoSuchElementException;

/**
 * Streaming SSE reader for native Corgi tasks and A2A 1.0 {@code message:stream} and {@code tasks/{id}:subscribe}.
 * Parses initial {@link Task}, {@link StreamEvent.TaskArtifactUpdateEvent}, and
 * {@link StreamEvent.TaskStatusUpdateEvent} frames.
 */
public final class EventStream implements AutoCloseable, Iterable<StreamEvent> {
    private final BufferedReader reader;
    private final ObjectMapper mapper;
    private final NativeMessage nativeMessage;
    private final InputStream input;
    private volatile boolean closed;
    private boolean iteratorCreated;

    public EventStream(InputStream inputStream, ObjectMapper mapper) {
        this(inputStream, mapper, null);
    }

    EventStream(InputStream inputStream, ObjectMapper mapper, NativeMessage nativeMessage) {
        this.nativeMessage = nativeMessage;
        this.input = inputStream;
        this.reader = new BufferedReader(new InputStreamReader(inputStream, StandardCharsets.UTF_8));
        this.mapper = mapper;
    }

    @Override
    public Iterator<StreamEvent> iterator() {
        if (iteratorCreated) {
            throw new IllegalStateException("EventStream can only be iterated once");
        }
        iteratorCreated = true;
        return new EventIterator();
    }

    @Override
    public void close() throws IOException {
        if (!closed) {
            closed = true;
            try {
                input.close();
            } finally {
                if (nativeMessage != null) nativeMessage.release(this);
            }
        }
    }

    private StreamEvent readNextEvent() {
        if (closed) {
            return null;
        }
        try {
            StringBuilder dataBuf = new StringBuilder();
            String line;
            while ((line = reader.readLine()) != null) {
                if (line.isEmpty()) {
                    if (dataBuf.length() > 0) {
                        String payload = dataBuf.toString();
                        dataBuf.setLength(0);
                        return parseEvent(payload);
                    }
                    continue;
                }
                if (line.startsWith(":")) {
                    // SSE comment / heartbeat
                    continue;
                }
                if (line.startsWith("data:")) {
                    String value = line.substring(5);
                    if (value.startsWith(" ")) {
                        value = value.substring(1);
                    }
                    if (dataBuf.length() > 0) {
                        dataBuf.append('\n');
                    }
                    dataBuf.append(value);
                }
                // Other SSE fields (event:, id:, retry:) are ignored as A2A payloads are self-describing JSON.
            }
            if (dataBuf.length() > 0) {
                return parseEvent(dataBuf.toString());
            }
            closeQuietly();
            return null;
        } catch (CorgiApiException e) {
            closeQuietly();
            if (nativeMessage != null) nativeMessage.reject(e);
            throw e;
        } catch (IOException e) {
            closeQuietly();
            throw new CorgiApiException(0, "stream_read_error", "Failed reading SSE stream: " + e.getMessage(), null, true, null, e);
        }
    }

    private StreamEvent parseEvent(String payload) throws IOException {
        JsonNode root = mapper.readTree(payload);
        if (root == null || !root.isObject()) {
            throw new CorgiApiException(0, "invalid_stream_event", "Expected JSON object in SSE data frame", null, false, payload);
        }

        if (root.has("error")) {
            throw CorgiApiException.fromHttpResponse(0, payload, null, mapper);
        }
        if (nativeMessage != null) return StreamEvent.ofTask(nativeMessage.decode(root), payload);
        if (root.hasNonNull("task")) {
            Task task = mapper.treeToValue(root.get("task"), Task.class);
            return StreamEvent.ofTask(task, payload);
        }
        if (root.hasNonNull("artifactUpdate")) {
            StreamEvent.TaskArtifactUpdateEvent ev = mapper.treeToValue(
                    root.get("artifactUpdate"), StreamEvent.TaskArtifactUpdateEvent.class);
            return StreamEvent.ofArtifactUpdate(ev, payload);
        }
        if (root.hasNonNull("statusUpdate")) {
            StreamEvent.TaskStatusUpdateEvent ev = mapper.treeToValue(
                    root.get("statusUpdate"), StreamEvent.TaskStatusUpdateEvent.class);
            return StreamEvent.ofStatusUpdate(ev, payload);
        }
        if (root.hasNonNull("message")) {
            Message msg = mapper.treeToValue(root.get("message"), Message.class);
            return StreamEvent.ofMessage(msg, payload);
        }

        // Fallback for unwrapped payloads.
        if (root.hasNonNull("artifact") && root.hasNonNull("taskId")) {
            StreamEvent.TaskArtifactUpdateEvent ev = mapper.treeToValue(root, StreamEvent.TaskArtifactUpdateEvent.class);
            return StreamEvent.ofArtifactUpdate(ev, payload);
        }
        if (root.hasNonNull("status") && root.hasNonNull("taskId")) {
            StreamEvent.TaskStatusUpdateEvent ev = mapper.treeToValue(root, StreamEvent.TaskStatusUpdateEvent.class);
            return StreamEvent.ofStatusUpdate(ev, payload);
        }
        if (root.hasNonNull("id") && root.hasNonNull("status")) {
            Task task = mapper.treeToValue(root, Task.class);
            return StreamEvent.ofTask(task, payload);
        }

        throw new CorgiApiException(0, "unknown_stream_event", "Unrecognized A2A SSE event payload", null, false, payload);
    }

    void closeQuietly() {
        try {
            close();
        } catch (IOException ignored) {
            // ignore on cleanup
        }
    }

    private final class EventIterator implements Iterator<StreamEvent> {
        private StreamEvent next;
        private boolean fetched;

        @Override
        public boolean hasNext() {
            if (!fetched) {
                next = readNextEvent();
                fetched = true;
            }
            return next != null;
        }

        @Override
        public StreamEvent next() {
            if (!hasNext()) {
                throw new NoSuchElementException("No more SSE events");
            }
            StreamEvent current = next;
            next = null;
            fetched = false;
            return current;
        }
    }
}
