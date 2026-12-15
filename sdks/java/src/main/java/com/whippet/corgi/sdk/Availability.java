package com.whippet.corgi.sdk;

import java.time.Instant;

public record Availability(State state, boolean enabled, String reason, long revision, Instant observedAt) {
    public enum State { INITIALIZING, HANDSHAKING, AVAILABLE, UNAVAILABLE, SUSPENDED, UNAUTHORIZED, ARCHIVED, CLOSED }
    public boolean available() { return state == State.AVAILABLE; }

    public record Change(String projectId, String alias, Availability before, Availability after) {
        public String type() { return alias == null ? "project.statusChanged" : "agent.statusChanged"; }
        public String reason() { return after.reason(); }
        public long revision() { return after.revision(); }
        public Instant observedAt() { return after.observedAt(); }
    }
}
