package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.node.ObjectNode;
import java.nio.file.Path;

/** A local document or an exact Jackson tree. Only path inputs infer a resource root. */
public sealed interface ManifestInput {
    record File(Path path) implements ManifestInput {}
    record Document(ObjectNode value, Path resourceRoot) implements ManifestInput {
        public Document(ObjectNode value) { this(value, null); }
        @Override public String toString() { return "ManifestInput.Document"; }
    }
}
