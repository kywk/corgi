package com.whippet.corgi.sdk;

import com.fasterxml.jackson.annotation.JsonProperty;

/** A native tool executed and audited by the consumer. */
public record ConsumerTool(String name) {
    public ConsumerTool {
        if (name == null || name.isBlank()) throw new IllegalArgumentException("Expected tool name");
    }

    @JsonProperty public String execution() { return "consumer"; }
}
