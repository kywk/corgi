package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.*;
import com.networknt.schema.*;

import java.io.IOException;
import java.net.URI;
import java.nio.file.Path;
import java.util.*;

import static com.whippet.corgi.sdk.ManifestException.check;
import static java.nio.charset.StandardCharsets.UTF_8;

final class ManifestValidator {
    private static final String DRAFT = "https://json-schema.org/draft/2020-12/schema";
    private static final JsonSchemaFactory FACTORY = JsonSchemaFactory.getInstance(SpecVersion.VersionFlag.V202012);
    private static final JsonSchema META = FACTORY.getSchema(SchemaLocation.of("classpath:draft/2020-12/schema"));
    private static final JsonSchema MODEL = model();

    private static JsonSchema model() {
        try (var stream = Manifest.class.getResourceAsStream("consumer-manifest.schema.json")) {
            ObjectNode model = (ObjectNode) new ObjectMapper().readTree(stream);
            // CrJson checks every scalar exactly, including multipleOf without binary floating point.
            ((ObjectNode) model.get("$defs")).putObject("JsonValue");
            // Java $ also matches before a final line terminator. Require the actual end.
            for (JsonNode node : model.findParents("pattern")) {
                String pattern = node.get("pattern").textValue();
                if (pattern.endsWith("$"))
                    ((ObjectNode) node).put("pattern", pattern.substring(0, pattern.length() - 1) + "\\z");
            }
            return FACTORY.getSchema(model);
        } catch (IOException e) {
            throw new ExceptionInInitializerError(e);
        }
    }

    static Manifest validate(ManifestInput input) {
        try {
            ObjectNode doc;
            Path root;
            if (input instanceof ManifestInput.File file) {
                var path = file.path().toAbsolutePath();
                root = path.getParent().toRealPath();
                String name = path.getFileName().toString().toLowerCase(Locale.ROOT);
                doc = ManifestParser.parse(ManifestFiles.read(root, path.getFileName(), ManifestFiles.DOCUMENT),
                        name.endsWith(".yaml") || name.endsWith(".yml"));
            } else {
                var supplied = (ManifestInput.Document) input;
                root = supplied.resourceRoot() == null ? null : supplied.resourceRoot().toRealPath();
                // Reject cycles, non-JSON nodes and invalid Unicode before copying caller data.
                size(supplied.value());
                doc = supplied.value().deepCopy();
            }
            check(MODEL.validate(doc).isEmpty(), "Invalid Manifest 1.0 structure");
            var graph = new HashMap<String, Set<String>>();
            int bodyBytes = 0;
            for (String field : List.of("skills", "harnesses")) {
                for (var node : doc.path(field)) {
                    var resource = (ObjectNode) node;
                    String key = field + ":" + doc.path("namespace").asText() + "." + node.get("name").textValue();
                    check(graph.putIfAbsent(key, new HashSet<>()) == null, "Duplicate resource");
                    if (resource.has("file")) {
                        var path = Path.of(resource.remove("file").textValue());
                        resource.put("content", ManifestFiles.read(root, path, ManifestFiles.BODY));
                    }
                    String content = resource.get("content").textValue();
                    int bytes = content.getBytes(UTF_8).length;
                    check(bytes > 0 && bytes <= ManifestFiles.BODY, "Invalid body size");
                    bodyBytes += bytes;
                    check(bodyBytes <= ManifestFiles.DOCUMENT, "Resource bodies exceed 2 MiB");
                    contract(resource.get("parameters"));
                }
            }
            check(doc.toString().getBytes(UTF_8).length <= ManifestFiles.DOCUMENT, "Expanded Manifest exceeds 2 MiB");
            for (String field : List.of("skills", "harnesses")) {
                for (var node : doc.path(field)) {
                    String key = field + ":" + doc.path("namespace").asText() + "." + node.get("name").textValue();
                    references(node, graph.get(key));
                }
            }
            var names = new HashSet<String>();
            for (var node : doc.path("agents")) {
                check(names.add(node.get("name").textValue()), "Duplicate agent");
                if (!node.has("required")) ((ObjectNode) node).put("required", true);
                references(node, new HashSet<>());
                contract(node.get("inputSchema"));
                contract(node.get("outputSchema"));
            }
            var done = new HashSet<String>();
            for (String key : graph.keySet()) visit(key, graph, new HashSet<>(), done);
            size(doc);
            return new Manifest(doc);
        } catch (ManifestException e) {
            throw e;
        } catch (IOException | RuntimeException | StackOverflowError e) {
            throw new ManifestException("Cannot read or validate Manifest");
        }
    }

    private static void size(ObjectNode doc) {
        check(CrJson.canonical(doc).getBytes(UTF_8).length <= ManifestFiles.DOCUMENT, "Manifest exceeds 2 MiB");
    }

    private static void references(JsonNode node, Set<String> seen) {
        for (String field : List.of("requiredSkills", "optionalSkills", "harnesses")) {
            if (!node.has(field)) continue;
            var refs = (ArrayNode) node.get(field);
            for (int i = 0; i < refs.size(); i++) {
                var ref = refs.get(i);
                var name = ref.isTextual() ? ref : ref.get("name");
                String kind = field.equals("harnesses") ? "harnesses" : "skills";
                check(seen.add(kind + ":" + name.textValue()), "Duplicate reference");
                if (ref.isObject() && ref.size() == 1) refs.set(i, name);
            }
        }
    }

    private static void visit(String key, Map<String, Set<String>> graph, Set<String> visiting, Set<String> done) {
        if (!graph.containsKey(key) || done.contains(key)) return;
        check(visiting.add(key), "Cyclic resource dependency");
        for (String child : graph.get(key)) visit(child, graph, visiting, done);
        visiting.remove(key);
        done.add(key);
    }

    private static void contract(JsonNode schema) {
        if (schema == null) return;
        // Validate the declaration as data. Never compile caller-controlled schemas or load their URIs.
        check(META.validate(schema).isEmpty(), "Invalid Draft 2020-12 schema");
        var anchors = new HashSet<String>();
        var refs = new ArrayList<String>();
        schemas(schema, anchors, refs);
        for (String ref : refs) {
            check(ref.startsWith("#"), "External schema reference");
            var fragment = URI.create(ref).getFragment();
            check(fragment.isEmpty() || (fragment.startsWith("/") ?
                    !schema.at(fragment).isMissingNode() : anchors.contains(fragment)), "Unknown schema reference");
        }
    }

    private static void schemas(JsonNode schema, Set<String> anchors, List<String> refs) {
        for (var entry : schema.properties()) {
            var value = entry.getValue();
            switch (entry.getKey()) {
                case "$schema" -> check(DRAFT.equals(value.textValue()), "Unsupported schema dialect");
                case "$ref", "$dynamicRef" -> refs.add(value.textValue());
                case "$anchor", "$dynamicAnchor" -> check(anchors.add(value.textValue()), "Duplicate schema anchor");
                case "$defs", "properties", "patternProperties", "dependentSchemas", "definitions",
                     "allOf", "anyOf", "oneOf", "prefixItems" -> value.forEach(v -> schemas(v, anchors, refs));
                case "items", "additionalProperties", "contains", "propertyNames", "if", "then", "else",
                     "not", "unevaluatedItems", "unevaluatedProperties", "contentSchema" -> schemas(value, anchors, refs);
            }
        }
    }
}
