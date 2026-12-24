package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.ObjectNode;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.util.Base64;

public final class Card {
    private Card() {}

    /**
     * Checks the signatures of an Agent Card offline. One valid Ed25519 signature by a key in jwks
     * is enough. Pass the exact bytes from {@link Client#getCard}.
     */
    public static boolean verify(byte[] card, JsonNode jwks) {
        try {
            if (!(StrictJson.read(card) instanceof ObjectNode fields)) return false;
            StrictJson.canonical(new StringBuilder(), fields); // Checks the signatures field too.
            var signatures = fields.remove("signatures");
            if (signatures == null || !signatures.isArray()) return false;
            var canonical = new StringBuilder();
            StrictJson.canonical(canonical, fields);
            String payload = Base64.getUrlEncoder().withoutPadding()
                    .encodeToString(canonical.toString().getBytes(StandardCharsets.UTF_8));
            for (var signature : signatures)
                if (verify(signature, payload, jwks)) return true;
            return false;
        } catch (IOException | RuntimeException invalid) {
            return false;
        }
    }

    private static boolean verify(JsonNode entry, String payload, JsonNode jwks) {
        try {
            String encoded = entry.path("protected").textValue();
            var header = StrictJson.read(Jws.decode(encoded));
            StrictJson.canonical(new StringBuilder(), header);
            return Jws.verify(header, encoded + "." + payload, entry.path("signature").textValue(), jwks);
        } catch (GeneralSecurityException | IOException | RuntimeException invalid) {
            return false;
        }
    }
}
