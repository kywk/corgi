package com.whippet.corgi.sdk;

import java.time.Instant;

public record StatusEvent(String type, String projectId, String name, Status before, Status after, Instant at) {
    public String reason() { return after.reason(); }
    public long revision() { return after.revision(); }
}
