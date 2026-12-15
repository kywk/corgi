package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.DeserializationFeature;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.math.BigDecimal;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.*;

import static java.nio.charset.StandardCharsets.UTF_8;
import static org.junit.jupiter.api.Assertions.*;

class ConsumerRegistrationTest {
    private static final Path ROOT = Path.of("../../integration/testdata/consumer-registration");
    private static final ObjectMapper JSON = new ObjectMapper()
            .enable(DeserializationFeature.USE_BIG_DECIMAL_FOR_FLOATS);
    private static final Set<String> SETS = Set.of("agents", "resources", "requiredSkills",
            "optionalSkills", "requiredTools", "requiredCapabilities", "skills", "members");
    private static final Comparator<String> UTF8_ORDER =
            (a, b) -> Arrays.compareUnsigned(a.getBytes(UTF_8), b.getBytes(UTF_8));

    private static JsonNode load(String file) throws IOException {
        return JSON.readTree(ROOT.resolve(file).toFile());
    }

    private static String hash(String value) throws NoSuchAlgorithmException {
        return "sha256:" + HexFormat.of().formatHex(MessageDigest.getInstance("SHA-256").digest(value.getBytes(UTF_8)));
    }

    private static String quote(String text) {
        var out = new StringBuilder("\"");
        for (char ch : text.toCharArray()) {
            switch (ch) {
                case '"', '\\' -> out.append('\\').append(ch);
                case '\b' -> out.append("\\b");
                case '\t' -> out.append("\\t");
                case '\n' -> out.append("\\n");
                case '\f' -> out.append("\\f");
                case '\r' -> out.append("\\r");
                default -> {
                    if (ch < 32) out.append(String.format("\\u%04x", (int) ch));
                    else out.append(ch);
                }
            }
        }
        return out.append('"').toString();
    }

    private static String canonical(JsonNode node, String field, boolean schema) {
        schema |= Set.of("inputSchema", "outputSchema", "parameters").contains(field);
        if (node.isNull() && !schema) throw new IllegalArgumentException("null");
        if (node.isNumber()) {
            var n = node.decimalValue().stripTrailingZeros();
            if (n.scale() > 6 || n.abs().compareTo(BigDecimal.valueOf(9007199254740991L)) > 0)
                throw new IllegalArgumentException("number");
            return n.toPlainString();
        }
        if (node.isObject()) {
            var keys = new TreeSet<>(UTF8_ORDER);
            node.fieldNames().forEachRemaining(keys::add);
            var fields = new StringJoiner(",", "{", "}");
            for (String key : keys) fields.add(quote(key) + ":" + canonical(node.get(key), key, schema));
            return fields.toString();
        }
        if (node.isArray()) {
            var items = new ArrayList<String>();
            for (var item : node) items.add(canonical(item, "", schema));
            if (!schema && SETS.contains(field)) items.sort(UTF8_ORDER);
            return "[" + String.join(",", items) + "]";
        }
        return node.isTextual() ? quote(node.textValue()) : node.toString();
    }

    private static void verify(String id, JsonNode input, JsonNode expected) throws NoSuchAlgorithmException {
        String actual = canonical(input, "", false);
        assertEquals(expected.required("canonical").asText(), actual, id);
        assertEquals(expected.required("hash").asText(), hash(actual), id);
    }

    @Test void digests() throws Exception {
        var texts = load("hash.json");
        assertEquals(5, texts.size());
        for (var row : texts) {
            var text = row.required("text").asText();
            assertEquals(row.required("utf8Bytes").asInt(), text.getBytes(UTF_8).length);
            assertEquals("sha256:" + row.required("sha256").asText(), hash(text));
        }
        var cases = load("cases.json");
        assertEquals("cr-json-1", cases.required("normalization").asText());
        assertEquals(14, cases.required("vectors").size());
        for (var row : cases.get("vectors")) verify(row.required("id").asText(), row.required("input"), row);
    }

    @Test void competingLabels() throws Exception {
        var hashes = new HashMap<String, String>();
        for (var row : load("cases.json").required("vectors"))
            hashes.put(row.required("id").asText(), hash(canonical(row.required("input"), "", false)));
        var competition = load("competition.json");
        var labels = new TreeMap<String, Set<String>>();
        var revisions = new HashSet<String>();
        for (var item : competition.required("submissions")) {
            var digest = hashes.get(item.required("vector").asText());
            assertNotNull(digest);
            revisions.add(digest);
            labels.computeIfAbsent(item.required("version").asText(), k -> new HashSet<>()).add(digest);
        }
        assertEquals(competition.required("uniqueRevisions").asInt(), revisions.size());
        var ambiguous = JSON.createArrayNode();
        labels.forEach((key, values) -> { if (values.size() > 1) ambiguous.add(key); });
        assertEquals(competition.required("ambiguousVersions"), ambiguous);
    }

    @Test void manifests() throws Exception {
        var expected = load("cases.json").required("manifests");
        for (var file : List.of("first.json", "export.json", "development.json")) {
            var m = load(file);
            var projection = JSON.createObjectNode();
            projection.set("manifestVersion", m.required("manifestVersion"));
            projection.set("project", m.required("project"));
            var agents = projection.putArray("agents");
            for (var agent : m.required("agents")) {
                if (!agent.has("required")) ((ObjectNode) agent).put("required", true);
                agents.add(agent);
            }
            var resources = projection.putArray("resources");
            for (var skill : m.path("skills")) {
                var behavior = JSON.createObjectNode().set("content", skill.required("content"));
                resources.addObject().put("kind", "skill")
                        .put("name", m.required("namespace").asText() + "." + skill.required("name").asText())
                        .put("contentHash", hash(canonical(behavior, "", false)));
            }
            verify(file, projection, expected.required(file));
        }
        var dev = (ObjectNode) load("export.json");
        assertFalse(dev.has("skills"));
        dev.put("namespace", "erp").putArray("skills").addObject().put("name", "check")
                .put("content", Files.readString(ROOT.resolve("skills/check.md")));
        assertEquals(dev, load("development.json"));
    }

    @Test void sourcesAndScope() throws IOException {
        var checks = load("checks.json");
        assertEquals(6, checks.required("sources").size());
        assertEquals(4, checks.required("scope").size());
        assertEquals(22, checks.required("fields").size());
        for (var c : checks.required("sources")) {
            var source = c.required("source").asText();
            var result = source.equals("manifest") ? JSON.createObjectNode() : (ObjectNode) c.required("visible");
            String error = null;
            if (!source.equals("manifest") && !c.required("allowDiscover").asBoolean()) error = "forbidden";
            else if (!source.equals("discover")) {
                for (var entry : c.required("declared").properties()) {
                    var old = result.replace(entry.getKey(), entry.getValue());
                    if (old != null && !old.equals(entry.getValue())) error = "conflict";
                }
            }
            assertEquals(c.required("expect"), error == null ? result : JSON.valueToTree(error));
        }
        var dev = load("development.json");
        for (var c : checks.required("scope")) {
            var allowed = c.required("project").equals(dev.at("/project/slug"));
            var names = new HashSet<JsonNode>();
            c.required("exportable").forEach(names::add);
            for (var s : dev.required("skills")) allowed &= names.contains(s.required("name"));
            String actual = !c.required("client").equals(dev.required("accessClient"))
                    ? "access_client_mismatch" : allowed ? "ok" : "forbidden";
            assertEquals(c.required("expect").asText(), actual);
        }
    }

    private static boolean valid(String key, JsonNode value) {
        return switch (key) {
            case "version" -> value.asText().matches("\\^?(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)");
            case "revision" -> value.isIntegralNumber() && value.canConvertToLong()
                    && value.longValue() > 0 && value.longValue() <= 9007199254740991L;
            case "contentHash" -> value.asText().matches("sha256:[a-f0-9]{64}");
            case "file" -> value.asText().matches("skills/[a-z-]+\\.md");
            case "outputSchema", "content", "number" -> {
                try {
                    canonical(value, key, false);
                    yield true;
                } catch (IllegalArgumentException ex) {
                    yield false;
                }
            }
            default -> false;
        };
    }

    @Test void constraints() throws IOException {
        var checks = load("checks.json");
        for (var c : checks.required("fields")) {
            assertEquals(c.required("valid").asBoolean(), valid(c.required("field").asText(), c.required("value")), c.toString());
        }
        Map.of("agents", 100, "skills", 200, "harnesses", 50, "contentBytes", 32*1024,
                "manifestBytes", 2*1024*1024, "pendingRevisions", 5, "pendingItems", 500)
                .forEach((key, n) -> assertEquals(JSON.createArrayNode().add(n).add(n+1), checks.at("/limits/" + key)));
    }
}
