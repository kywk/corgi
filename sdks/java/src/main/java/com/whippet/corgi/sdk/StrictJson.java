package com.whippet.corgi.sdk;

import com.fasterxml.jackson.core.JsonFactory;
import com.fasterxml.jackson.core.StreamReadFeature;
import com.fasterxml.jackson.databind.DeserializationFeature;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.io.CharConversionException;
import java.io.EOFException;
import java.io.IOException;
import java.math.BigDecimal;
import java.math.MathContext;
import java.math.RoundingMode;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.util.TreeMap;

/** JSON reading that never replaces characters, and RFC 8785 canonical output. */
final class StrictJson {
    private StrictJson() {}

    private static final ObjectMapper JSON = new ObjectMapper()
            .enable(DeserializationFeature.FAIL_ON_TRAILING_TOKENS);
    private static final ObjectMapper UNIQUE_KEYS = new ObjectMapper(
            JsonFactory.builder().enable(StreamReadFeature.STRICT_DUPLICATE_DETECTION).build())
            .enable(DeserializationFeature.FAIL_ON_TRAILING_TOKENS);

    /** Decodes first, because Jackson also accepts a BOM and UTF-16 bytes. */
    private static JsonNode parse(ObjectMapper mapper, byte[] raw) throws IOException {
        String text = StandardCharsets.UTF_8.newDecoder().decode(ByteBuffer.wrap(raw)).toString();
        if (text.startsWith("\uFEFF")) throw new CharConversionException("Unexpected BOM");
        JsonNode value = mapper.readTree(text);
        if (value.isMissingNode()) throw new EOFException("Empty JSON");
        return value;
    }

    /** Returns the same bytes when they are one UTF-8 JSON value. */
    static byte[] requireValid(byte[] raw) throws IOException {
        parse(JSON, raw);
        return raw;
    }

    /** Also rejects duplicate keys. */
    static JsonNode read(byte[] raw) throws IOException { return parse(UNIQUE_KEYS, raw); }

    /** Rejects unpaired surrogates and numbers outside binary64. */
    static void canonical(StringBuilder out, JsonNode value) {
        if (value.isTextual()) string(out, value.textValue());
        else if (value.isNumber()) number(out, value.doubleValue());
        else if (value.isArray()) {
            out.append('[');
            for (int i = 0; i < value.size(); i++) {
                if (i > 0) out.append(',');
                canonical(out, value.get(i));
            }
            out.append(']');
        } else if (value.isObject()) object(out, value);
        else out.append(value.asText());
    }

    private static void object(StringBuilder out, JsonNode value) {
        // String order compares UTF-16 code units, as RFC 8785 requires.
        var fields = new TreeMap<String, JsonNode>();
        value.fields().forEachRemaining(field -> fields.put(field.getKey(), field.getValue()));
        String separator = "{";
        for (var field : fields.entrySet()) {
            out.append(separator);
            string(out, field.getKey());
            canonical(out.append(':'), field.getValue());
            separator = ",";
        }
        out.append(fields.isEmpty() ? "{}" : "}");
    }

    private static void string(StringBuilder out, String value) {
        if (!StandardCharsets.UTF_8.newEncoder().canEncode(value))
            throw new IllegalArgumentException("Unpaired surrogate");
        out.append('"');
        for (char c : value.toCharArray()) {
            int escape = "\"\\\b\f\n\r\t".indexOf(c);
            if (escape >= 0) out.append('\\').append("\"\\bfnrt".charAt(escape));
            else if (c < 0x20) out.append(String.format("\\u%04x", (int) c));
            else out.append(c);
        }
        out.append('"');
    }

    /** Formats like ECMAScript Number::toString. */
    private static void number(StringBuilder out, double value) {
        if (!Double.isFinite(value)) throw new IllegalArgumentException("Number out of range");
        if (value == 0) {
            out.append('0');
            return;
        }
        if (value < 0) out.append('-');
        var decimal = shortest(Math.abs(value)).stripTrailingZeros();
        String digits = decimal.unscaledValue().toString();
        int exponent = digits.length() - 1 - decimal.scale();
        if (exponent >= -6 && exponent < 21) {
            out.append(decimal.toPlainString());
            return;
        }
        out.append(digits.charAt(0));
        if (digits.length() > 1) out.append('.').append(digits, 1, digits.length());
        out.append(exponent < 0 ? "e" : "e+").append(exponent);
    }

    /** Fewest digits that read back as value. Double.toString does not guarantee this before JDK 19. */
    private static BigDecimal shortest(double value) {
        var exact = new BigDecimal(value);
        for (int digits = 1; ; digits++) {
            // At a power of two the nearest candidate can miss while the other neighbor reads back.
            for (var mode : new RoundingMode[]{RoundingMode.HALF_EVEN, RoundingMode.DOWN, RoundingMode.UP}) {
                var candidate = exact.round(new MathContext(digits, mode));
                if (candidate.doubleValue() == value) return candidate;
            }
        }
    }
}
