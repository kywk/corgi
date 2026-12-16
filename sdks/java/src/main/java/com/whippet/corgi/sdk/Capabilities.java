package com.whippet.corgi.sdk;

import java.util.List;

public record Capabilities(List<String> values) {
    public Capabilities { values = List.copyOf(values); }
}
