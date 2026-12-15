package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.*;
import java.util.*;

import static com.whippet.corgi.sdk.ManifestException.check;

/** Validated snapshot. Projections are independent copies and preserve declaration order. */
public final class Manifest {
    private final ObjectNode document;
    private final ObjectNode index;
    private final Map<ResourceIndex, ObjectNode> definitions = new LinkedHashMap<>();
    private final String manifestHash;

    public record ResourceIndex(String kind, String name, String contentHash) {
        public ResourceIndex {
            check(validDigest(contentHash), "Invalid content hash");
        }
    }

    static boolean validDigest(String digest) {
        return digest != null && digest.matches("sha256:[0-9a-f]{64}");
    }

    Manifest(ObjectNode document) {
        this.document = document;
        index = document.objectNode().put("manifestVersion", "1.0");
        index.set("project", document.get("project"));
        index.set("agents", document.has("agents") ? document.get("agents") : document.arrayNode());
        var resources = index.putArray("resources");
        for (String field : List.of("skills", "harnesses")) {
            for (var resource : document.path(field)) {
                ObjectNode behavior = resource.deepCopy();
                behavior.remove(List.of("name", "version"));
                String kind = field.equals("skills") ? "skill" : "harness";
                String name = document.get("namespace").textValue() + "." + resource.get("name").textValue();
                var hash = CrJson.hash(behavior);
                definitions.put(new ResourceIndex(kind, name, hash), (ObjectNode) resource);
                resources.addObject().put("kind", kind).put("name", name).put("contentHash", hash);
            }
        }
        manifestHash = CrJson.hash(index);
    }

    boolean empty() { return definitions.isEmpty() && index.get("agents").isEmpty(); }

    String ref() {
        var project = index.get("project");
        return project.isObject() ? project.get("id").textValue() : project.textValue();
    }

    public String normalization() { return "cr-json-1"; }
    public String manifestHash() { return manifestHash; }
    public String canonical() { return CrJson.canonical(index); }
    public ObjectNode document() { return document.deepCopy(); }
    public List<ResourceIndex> resources() { return List.copyOf(definitions.keySet()); }

    private ObjectNode demands() {
        var request = index.deepCopy().put("manifestHash", manifestHash);
        if (document.has("accessClient")) request.set("accessClient", document.get("accessClient"));
        for (JsonNode agent : request.get("agents"))
            ((ObjectNode) agent).put("requirementHash", CrJson.hash(agent));
        return request;
    }

    /** One ProjectRequest in the handshake envelope. */
    public ObjectNode handshakeProject(String source) {
        check("manifest".equals(source) || "hybrid".equals(source), "Expected manifest or hybrid");
        var request = demands().put("source", source);
        request.set("ref", request.remove("project"));
        return request;
    }

    /** Include behavior only for exact missing index entries from this snapshot. */
    public ObjectNode registration(Set<ResourceIndex> missing) {
        check(definitions.keySet().containsAll(missing), "Unknown resource index");
        var request = demands();
        check(!definitions.isEmpty() || !request.get("agents").isEmpty(), "Empty registration");
        int i = 0;
        for (var entry : definitions.entrySet()) {
            var submission = (ObjectNode) request.get("resources").get(i++);
            var definition = entry.getValue();
            if (missing.contains(entry.getKey())) {
                submission.setAll(definition.deepCopy());
                submission.put("name", entry.getKey().name());
            } else if (definition.has("version")) submission.set("version", definition.get("version"));
        }
        return request;
    }
}
