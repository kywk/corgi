package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.nio.file.*;
import java.util.*;

import static org.junit.jupiter.api.Assertions.*;

class ManifestTest {
    private static final ObjectMapper JSON = new ObjectMapper();
    @TempDir Path dir;

    private static ObjectNode base() {
        return JSON.createObjectNode().put("manifestVersion", "1.0").put("project", "demo").put("namespace", "erp");
    }

    private Manifest validate(ObjectNode doc) {
        return Corgi.validate(new ManifestInput.Document(doc, dir));
    }

    private Manifest file(String name, String text) throws Exception {
        return Corgi.validate(new ManifestInput.File(Files.writeString(dir.resolve(name), text)));
    }

    @Test void strictDocuments() throws Exception {
        String prefix = "manifestVersion: \"1.0\"\nproject: demo\n";
        for (String extra : List.of("---\n" + prefix, "project: test", "namespace: &a erp", "namespace: !evil erp",
                "<<: {namespace: erp}", "namespace: *a", "agents: !!seq []", "agents: [{name: a, name: b}]",
                "agents: [{name: a, inputSchema: {default: .nan}}]", "agents: [{name: a, inputSchema: {1: a}}]")) {
            assertThrows(ManifestException.class, () -> file("input.yaml", prefix + extra), extra);
        }
        for (String json : List.of(base() + " {}", "{\"manifestVersion\":\"1.0\",\"project\":\"aaa\",\"project\":\"bbb\"}",
                base().put("project", "\\ud800").toString().replace("\\\\", "\\"), "{x: 1}"))
            assertThrows(ManifestException.class, () -> file("input.json", json));
        Files.write(dir.resolve("bad.json"), new byte[]{(byte) 0xff});
        assertThrows(ManifestException.class, () -> Corgi.validate(new ManifestInput.File(dir.resolve("bad.json"))));
        assertThrows(ManifestException.class, () -> file("input.yml", prefix.replace("\"1.0\"", "1.0")));
        assertThrows(ManifestException.class, () -> validate(base().put("project", "abc\n")));
    }

    @Test void decimalsAndSchemas() throws Exception {
        var doc = base();
        var schema = doc.putArray("agents").addObject().put("name", "a").putObject("inputSchema");
        schema.putObject("$defs").putObject("item").put("type", "integer");
        schema.put("$ref", "#/$defs/item").put("default", "VALUE");
        for (String ext : List.of("m.json", "m.yaml")) {
            var valid = file(ext, doc.toString().replace("\"VALUE\"", "9007199254740990.9999990"));
            assertTrue(valid.canonical().contains("9007199254740990.999999"));
            for (String bad : List.of("9007199254740991.0000001", "1.00000000000000001", "1e-400", "1e999"))
                assertThrows(ManifestException.class, () -> file(ext, doc.toString().replace("\"VALUE\"", bad)));
        }
        for (String ref : List.of("https://example.invalid/schema", "file:///outside", "#/bad"))
            assertThrows(ManifestException.class, () -> validate(withRef(doc, ref)));
        schema.put("type", "bad");
        assertThrows(ManifestException.class, () -> validate(doc));
        schema.removeAll().put("default", Double.NaN);
        assertThrows(ManifestException.class, () -> validate(doc));
        schema.put("default", "\ud800");
        assertThrows(ManifestException.class, () -> validate(doc));
    }

    private static ObjectNode withRef(ObjectNode doc, String ref) {
        var copy = doc.deepCopy();
        ((ObjectNode) copy.at("/agents/0/inputSchema")).put("$ref", ref);
        return copy;
    }

    @Test void localBody() throws Exception {
        String text = "  e\u0301\r\n票\n";
        Path root = Files.createDirectory(dir.resolve("root"));
        Files.writeString(root.resolve("inside"), text);
        Files.createSymbolicLink(root.resolve("link"), Path.of("inside"));
        Files.createSymbolicLink(root.resolve("escape"), Files.writeString(dir.resolve("outside"), "outside"));
        var doc = base();
        var skill = doc.putArray("skills").addObject().put("name", "read").put("file", "link");
        var result = file("root/input.json", doc.toString());
        assertEquals(text, result.document().at("/skills/0/content").asText());
        assertEquals(result.manifestHash(), Corgi.validate(new ManifestInput.Document(doc, root)).manifestHash());
        assertThrows(ManifestException.class, () -> Corgi.validate(new ManifestInput.Document(doc)));
        for (String path : List.of("escape", "../outside", "/outside", "C:\\outside", "https://example.invalid", ".")) {
            skill.put("file", path);
            var error = assertThrows(ManifestException.class, () -> Corgi.validate(new ManifestInput.Document(doc, root)));
            assertEquals("ConfigurationError", error.getCategory());
            assertFalse(error.isRetryable());
            assertNull(error.getCause());
            assertFalse(error.getMessage().contains(root.toString()));
        }
    }

    @Test void closedFieldsVersionsAndReferences() {
        for (String fields : List.of("\"bindingId\":\"bind_x\"", "\"bindingRevision\":1", "\"required\":null",
                "\"requiredTools\":[\"a\",\"a\"]", "\"requiredSkills\":[\"erp.a\"],\"optionalSkills\":[{\"name\":\"erp.a\"}]",
                "\"bindingId\":\"bind_x\",\"bindingRevision\":1,\"preferredAgent\":\"x\"",
                "\"harnesses\":[{\"name\":\"erp.a\",\"version\":\"1.2.3\",\"revision\":2}]",
                "\"requiredSkills\":[{\"name\":\"erp.a\",\"revision\":9007199254740992}]", "\"apiKey\":\"x\"")) {
            var json = "{\"manifestVersion\":\"1.0\",\"project\":\"abc\",\"agents\":[{\"name\":\"a\"," + fields + "}]}";
            assertThrows(ManifestException.class, () -> file("bad.json", json), fields);
        }
        var doc = base();
        var skill = doc.putArray("skills").addObject().put("name", "a").put("content", "x");
        skill.putArray("harnesses").add("erp.a");
        var harness = doc.putArray("harnesses").addObject().put("name", "a").put("content", "x");
        validate(doc);
        harness.putArray("requiredSkills").add("erp.a");
        assertThrows(ManifestException.class, () -> validate(doc));
        harness.remove("requiredSkills");
        skill.put("version", "^1.0.0");
        assertThrows(ManifestException.class, () -> validate(doc));
        skill.remove("version");
        assertThrows(ManifestException.class, () -> validate(doc.put("namespace", "system.tools")));
    }

    @Test void wireProjections() {
        var doc = base().put("accessClient", "ac_demo");
        var agent = doc.putArray("agents").addObject().put("name", "reader");
        agent.putArray("requiredSkills").addObject().put("name", "erp.read");
        var skill = doc.putArray("skills").addObject().put("name", "read").put("content", "body").put("version", "1.0.0");
        skill.putArray("requiredTools").add("lookup");
        var manifest = validate(doc);
        var hello = manifest.handshakeProject("hybrid");
        assertEquals("demo", hello.path("ref").textValue());
        assertEquals("ac_demo", hello.path("accessClient").textValue());
        assertEquals("erp.read", hello.at("/agents/0/requiredSkills/0").textValue());
        assertEquals(CrJson.hash(manifest.document().at("/agents/0")), hello.at("/agents/0/requirementHash").textValue());
        assertEquals(3, hello.at("/resources/0").size());
        var index = manifest.resources().get(0);
        assertFalse(manifest.registration(Set.of()).at("/resources/0").has("content"));
        var submission = manifest.registration(Set.of(index));
        assertEquals("body", submission.at("/resources/0/content").textValue());
        assertEquals("erp.read", submission.at("/resources/0/name").textValue());
        assertEquals("lookup", submission.at("/resources/0/requiredTools/0").textValue());
        assertEquals(hello.get("agents"), submission.get("agents"));
        skill.put("version", "2.0.0");
        assertEquals(manifest.manifestHash(), validate(doc).manifestHash());
        skill.put("content", "body\n");
        assertNotEquals(manifest.manifestHash(), validate(doc).manifestHash());
        assertThrows(ManifestException.class, () -> validate(doc).registration(Set.of(index)));
        assertFalse(agent.has("required"));
        hello.removeAll();
        assertEquals("body", manifest.document().at("/skills/0/content").textValue());
    }

    @Test void exactLimits() throws Exception {
        var doc = base();
        for (String field : List.of("agents", "skills", "harnesses")) {
            var items = doc.putArray(field);
            int max = switch (field) { case "skills" -> 200; case "agents" -> 100; default -> 50; };
            for (int i = 0; i <= max; i++) {
                var item = items.addObject().put("name", "item-" + i);
                if (field.equals("agents")) item.put("required", true);
                else item.put("content", "a");
            }
            assertThrows(ManifestException.class, () -> validate(doc));
            items.remove(max);
        }
        int remaining = 2097152 - doc.toString().length();
        for (var skill : doc.get("skills")) {
            int added = Math.min(32767, remaining);
            ((ObjectNode) skill).put("content", "a".repeat(added + 1));
            remaining -= added;
        }
        var exact = file("max.json", doc.toString());
        assertEquals(250, exact.resources().size());
        assertThrows(ManifestException.class, () -> file("max.json", doc + " "));
        ((ObjectNode) doc.at("/skills/199")).put("content", "aa");
        assertThrows(ManifestException.class, () -> validate(doc));
        var small = base();
        var list = small.putArray("skills");
        var body = "票".repeat(10922) + "ab";
        list.addObject().put("name", "a").put("content", body);
        validate(small);
        ((ObjectNode) list.get(0)).put("content", body + "c");
        assertThrows(ManifestException.class, () -> validate(small));
        Files.writeString(dir.resolve("body"), body);
        list.removeAll();
        for (int i = 0; i < 64; i++) list.addObject().put("name", "a" + i).put("file", "body");
        assertThrows(ManifestException.class, () -> validate(small));
    }
}
