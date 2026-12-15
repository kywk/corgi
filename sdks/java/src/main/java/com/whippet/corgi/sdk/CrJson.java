package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.NumericNode;
import java.math.BigDecimal;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.*;

import static com.whippet.corgi.sdk.ManifestException.check;
import static java.nio.charset.StandardCharsets.UTF_8;

final class CrJson {
    private static final Set<String> SETS = Set.of("agents", "resources", "requiredSkills",
            "optionalSkills", "requiredTools", "requiredCapabilities", "skills", "members");
    private static final Set<String> SCHEMAS = Set.of("inputSchema", "outputSchema", "parameters");
    private static final Comparator<String> UTF8_ORDER =
            (a, b) -> Arrays.compareUnsigned(a.getBytes(UTF_8), b.getBytes(UTF_8));

    static BigDecimal decimal(BigDecimal value) {
        var n = value.stripTrailingZeros();
        check(n.scale() <= 6 && n.abs().compareTo(BigDecimal.valueOf(9007199254740991L)) <= 0,
                "Number outside cr-json-1");
        return n;
    }

    static String textHash(String text) {
        try {
            return HexFormat.of().formatHex(MessageDigest.getInstance("SHA-256").digest(text.getBytes(UTF_8)));
        } catch (NoSuchAlgorithmException e) {
            throw new AssertionError(e);
        }
    }

    static String hash(JsonNode value) {
        return "sha256:" + textHash(canonical(value));
    }

    static String canonical(JsonNode value) {
        return canonical(value, "", false, 0);
    }

    private static String quote(String text) {
        check(UTF_8.newEncoder().canEncode(text), "Invalid Unicode");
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

    private static String canonical(JsonNode node, String field, boolean schema, int depth) {
        check(depth <= 256, "Excessive nesting");
        schema |= SCHEMAS.contains(field);
        check(!node.isNull() || schema, "Unexpected null");
        if (node.isNumber()) {
            check(!((NumericNode) node).isNaN(), "Non-finite number");
            return decimal(node.decimalValue()).toPlainString();
        }
        if (node.isObject()) {
            var keys = new TreeSet<>(UTF8_ORDER);
            node.fieldNames().forEachRemaining(keys::add);
            var fields = new StringJoiner(",", "{", "}");
            for (String key : keys) fields.add(quote(key) + ":" + canonical(node.get(key), key, schema, depth + 1));
            return fields.toString();
        }
        if (node.isArray()) {
            var items = new ArrayList<String>();
            for (var item : node) items.add(canonical(item, "", schema, depth + 1));
            if (!schema && SETS.contains(field)) items.sort(UTF8_ORDER);
            return "[" + String.join(",", items) + "]";
        }
        check(node.isTextual() || node.isBoolean() || node.isNull(), "Expected JSON scalar");
        return node.isTextual() ? quote(node.textValue()) : node.toString();
    }

}
