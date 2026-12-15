package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.DeserializationFeature;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.*;

import static java.nio.charset.StandardCharsets.UTF_8;
import static org.junit.jupiter.api.Assertions.*;

class ConsumerRegistrationTest {
    private static final Path ROOT = Path.of("../../integration/testdata/consumer-registration");
    private static final ObjectMapper JSON = new ObjectMapper()
            .enable(DeserializationFeature.USE_BIG_DECIMAL_FOR_FLOATS);
    private static JsonNode load(String file) throws IOException {
        return JSON.readTree(ROOT.resolve(file).toFile());
    }

    private static void verify(String id, JsonNode input, JsonNode expected) {
        String actual = CrJson.canonical(input);
        assertEquals(expected.required("canonical").asText(), actual, id);
        assertEquals(expected.required("hash").asText(), CrJson.hash(input), id);
    }

    @Test void digests() throws Exception {
        var texts = load("hash.json");
        assertEquals(5, texts.size());
        for (var row : texts) {
            var text = row.required("text").asText();
            assertEquals(row.required("utf8Bytes").asInt(), text.getBytes(UTF_8).length);
            assertEquals(row.required("sha256").asText(), CrJson.textHash(text));
        }
        var cases = load("cases.json");
        assertEquals("cr-json-1", cases.required("normalization").asText());
        assertEquals(14, cases.required("vectors").size());
        for (var row : cases.get("vectors")) verify(row.required("id").asText(), row.required("input"), row);
    }

    @Test void competingLabels() throws Exception {
        var hashes = new HashMap<String, String>();
        for (var row : load("cases.json").required("vectors"))
            hashes.put(row.required("id").asText(), CrJson.hash(row.required("input")));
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
            var m = Corgi.validate(new ManifestInput.File(ROOT.resolve(file)));
            assertEquals(expected.required(file).required("canonical").asText(), m.canonical());
            assertEquals(expected.required(file).required("hash").asText(), m.manifestHash());
            assertEquals(m.manifestHash(), Corgi.validate(new ManifestInput.Document((ObjectNode) load(file))).manifestHash());
        }
        assertEquals(expected.at("/first.json/hash").asText(),
                Corgi.validate(new ManifestInput.File(ROOT.resolve("first.yaml"))).manifestHash());
        var dev = (ObjectNode) load("export.json");
        assertFalse(dev.has("skills"));
        dev.put("namespace", "erp").putArray("skills").addObject().put("name", "check")
                .put("content", Files.readString(ROOT.resolve("skills/check.md")));
        assertEquals(dev, load("development.json"));
        var skill = (ObjectNode) dev.at("/skills/0");
        skill.remove("content");
        skill.put("file", "skills/check.md");
        assertEquals(expected.at("/development.json/hash").asText(),
                Corgi.validate(new ManifestInput.Document(dev, ROOT)).manifestHash());
        var single = JSON.createObjectNode().put("manifestVersion", "1.0")
                .put("project", "accounting").put("namespace", "erp");
        single.putArray("skills").add(skill);
        var local = Corgi.validate(new ManifestInput.Document(single, ROOT));
        assertEquals("sha256:57384448fe44e50737395e3cffa13fa70d15034e121b4cfdc3ab085673b767f7",
                local.registration(Set.of(local.resources().get(0))).get("manifestHash").textValue());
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
        var doc = JSON.createObjectNode().put("manifestVersion", "1.0").put("project", "demo").put("namespace", "erp");
        var agent = doc.putArray("agents").addObject().put("name", "reader");
        switch (key) {
            case "version", "revision" -> agent.putArray("requiredSkills").addObject().put("name", "erp.read").set(key, value);
            case "file", "content" -> doc.putArray("skills").addObject().put("name", "read").set(key, value);
            case "number" -> agent.putObject("inputSchema").set("default", value);
            case "contentHash" -> { return Manifest.validDigest(value.asText()); }
            default -> agent.set(key, value);
        }
        try {
            Corgi.validate(new ManifestInput.Document(doc, ROOT));
            return true;
        } catch (ManifestException e) {
            return false;
        }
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
