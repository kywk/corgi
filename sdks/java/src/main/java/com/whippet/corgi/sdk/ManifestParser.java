package com.whippet.corgi.sdk;

import com.fasterxml.jackson.core.*;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.*;
import org.snakeyaml.engine.v2.api.LoadSettings;
import org.snakeyaml.engine.v2.api.lowlevel.Parse;
import org.snakeyaml.engine.v2.events.*;

import java.io.IOException;
import java.math.BigDecimal;
import java.util.Iterator;
import java.util.regex.Pattern;

import static com.whippet.corgi.sdk.ManifestException.check;

final class ManifestParser {
    private static final JsonNodeFactory NODES = JsonNodeFactory.instance;
    private static final JsonFactory JSON = JsonFactory.builder()
            .enable(StreamReadFeature.STRICT_DUPLICATE_DETECTION)
            .streamReadConstraints(StreamReadConstraints.builder().maxNumberLength(ManifestFiles.DOCUMENT).build())
            .build();
    private static final Pattern NUMBER = Pattern.compile("-?(0|[1-9][0-9]*)(\\.[0-9]+)?([Ee][+-]?[0-9]+)?");

    static ObjectNode parse(String text, boolean yaml) throws IOException {
        if (yaml) {
            var events = new Parse(LoadSettings.builder().build()).parseString(text).iterator();
            check(events.next() instanceof StreamStartEvent && events.next() instanceof DocumentStartEvent start
                    && start.getSpecVersion().map(v -> v.getMajor() == 1 && v.getMinor() == 2).orElse(true),
                    "Expected YAML 1.2");
            var value = yaml(events.next(), events, 0);
            check(events.next() instanceof DocumentEndEvent && events.next() instanceof StreamEndEvent, "Expected one document");
            return (ObjectNode) value;
        }
        try (var p = JSON.createParser(text)) {
            p.nextToken();
            var value = json(p, 0);
            check(p.nextToken() == null, "Trailing JSON");
            return (ObjectNode) value;
        }
    }

    private static JsonNode number(String text) {
        var n = CrJson.decimal(new BigDecimal(text));
        return n.scale() <= 0 ? NODES.numberNode(n.longValueExact()) : NODES.numberNode(n);
    }

    private static JsonNode json(JsonParser p, int depth) throws IOException {
        check(depth <= 256, "Excessive nesting");
        return switch (p.currentToken()) {
            case START_OBJECT -> {
                var map = NODES.objectNode();
                while (p.nextToken() != JsonToken.END_OBJECT) {
                    String key = p.currentName();
                    p.nextToken();
                    map.set(key, json(p, depth + 1));
                }
                yield map;
            }
            case START_ARRAY -> {
                var list = NODES.arrayNode();
                while (p.nextToken() != JsonToken.END_ARRAY) list.add(json(p, depth + 1));
                yield list;
            }
            case VALUE_NULL -> NODES.nullNode();
            case VALUE_TRUE, VALUE_FALSE -> NODES.booleanNode(p.getBooleanValue());
            case VALUE_STRING -> NODES.textNode(p.getText());
            case VALUE_NUMBER_FLOAT, VALUE_NUMBER_INT -> number(p.getText());
            default -> throw new ManifestException("Invalid JSON");
        };
    }

    private static JsonNode yaml(Event event, Iterator<Event> events, int depth) {
        check(depth <= 256 && event instanceof NodeEvent n && n.getAnchor().isEmpty(), "Invalid YAML node");
        if (event instanceof ScalarEvent s) {
            check(s.getTag().isEmpty(), "YAML tag");
            String v = s.getValue();
            if (!s.isPlain()) return NODES.textNode(v);
            if (NUMBER.matcher(v).matches()) return number(v);
            check(!v.matches("(?i)[+-]?(\\.inf|infinity|\\.?nan)"), "Non-finite number");
            return switch (v) {
                case "", "null" -> NODES.nullNode();
                case "true", "false" -> NODES.booleanNode(Boolean.parseBoolean(v));
                default -> NODES.textNode(v);
            };
        }
        check(event instanceof CollectionStartEvent c && c.getTag().isEmpty(), "YAML tag or alias");
        if (event instanceof SequenceStartEvent) {
            var list = NODES.arrayNode();
            for (Event e = events.next(); !(e instanceof SequenceEndEvent); e = events.next())
                list.add(yaml(e, events, depth + 1));
            return list;
        }
        var map = NODES.objectNode();
        for (Event e = events.next(); !(e instanceof MappingEndEvent); e = events.next()) {
            var key = yaml(e, events, depth + 1).textValue();
            check(key != null && !key.equals("<<") && !map.has(key), "Invalid or duplicate YAML key");
            map.set(key, yaml(events.next(), events, depth + 1));
        }
        return map;
    }
}
