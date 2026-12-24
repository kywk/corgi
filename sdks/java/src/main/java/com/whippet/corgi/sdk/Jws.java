package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.KeyFactory;
import java.security.Signature;
import java.security.spec.X509EncodedKeySpec;
import java.util.Base64;
import java.util.HexFormat;

final class Jws {
    private Jws() {}

    static byte[] decode(String value) {
        byte[] bytes = Base64.getUrlDecoder().decode(value);
        if (!Base64.getUrlEncoder().withoutPadding().encodeToString(bytes).equals(value))
            throw new IllegalArgumentException("Invalid base64url");
        return bytes;
    }

    /** Checks an Ed25519 signature with the key that the header names. */
    static boolean verify(JsonNode header, String input, String signature, JsonNode jwks) throws GeneralSecurityException {
        var kid = header.path("kid");
        if (!kid.isTextual() || kid.asText().isEmpty() || !"EdDSA".equals(header.path("alg").textValue())
                || header.has("crit") || header.has("b64")) return false;
        for (var key : jwks.path("keys")) {
            if (!kid.equals(key.get("kid"))) continue;
            if (!"OKP".equals(key.path("kty").textValue()) || !"Ed25519".equals(key.path("crv").textValue())
                    || !"EdDSA".equals(key.path("alg").asText("EdDSA")) || !"sig".equals(key.path("use").asText("sig")))
                return false;
            byte[] raw = decode(key.path("x").asText(""));
            if (raw.length != 32) return false;
            // RFC 8410 SubjectPublicKeyInfo prefix for a raw Ed25519 public key.
            byte[] encoded = ByteBuffer.allocate(44)
                    .put(HexFormat.of().parseHex("302a300506032b6570032100")).put(raw).array();
            var verifier = Signature.getInstance("Ed25519");
            verifier.initVerify(KeyFactory.getInstance("Ed25519").generatePublic(new X509EncodedKeySpec(encoded)));
            verifier.update(input.getBytes(StandardCharsets.US_ASCII));
            return verifier.verify(decode(signature));
        }
        return false;
    }
}
