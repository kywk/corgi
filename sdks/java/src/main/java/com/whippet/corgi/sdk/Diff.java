package com.whippet.corgi.sdk;

import java.util.List;

public record Diff(String previousHash, String desiredHash, List<String> added, List<String> changed,
                   List<String> removed) {
    public Diff {
        added = List.copyOf(added);
        changed = List.copyOf(changed);
        removed = List.copyOf(removed);
    }
}
