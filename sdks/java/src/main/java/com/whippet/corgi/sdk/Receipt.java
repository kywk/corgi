package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.*;
import java.security.spec.X509EncodedKeySpec;
import java.util.Base64;
import java.util.HexFormat;

public final class Receipt {
    private Receipt() {}
    public static final String URI = "https://corgi.internal/ext/receipt/v1";
    private static final ObjectMapper JSON = new ObjectMapper();

    private static byte[] decode(String value) {
        byte[] bytes = Base64.getUrlDecoder().decode(value);
        if (!Base64.getUrlEncoder().withoutPadding().encodeToString(bytes).equals(value))
            throw new IllegalArgumentException("Invalid base64url");
        return bytes;
    }

    public static boolean verifyReceipt(JsonNode receipt, JsonNode jwks, String taskId, byte[] output) {
        try {
            String[] parts = receipt.path("jws").asText("").split("\\.", -1);
            if (parts.length != 3) return false;
            var header = JSON.readTree(decode(parts[0]));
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
                byte[] encoded = java.nio.ByteBuffer.allocate(44)
                        .put(HexFormat.of().parseHex("302a300506032b6570032100")).put(raw).array();
                var verifier = Signature.getInstance("Ed25519");
                verifier.initVerify(KeyFactory.getInstance("Ed25519").generatePublic(new X509EncodedKeySpec(encoded)));
                verifier.update((parts[0] + "." + parts[1]).getBytes(StandardCharsets.US_ASCII));
                if (!verifier.verify(decode(parts[2]))) return false;
                var claims = JSON.readTree(decode(parts[1]));
                for (String field : new String[]{"receiptId","taskId","attemptId","agentId","issuedAt","outputSha256"}) {
                    var v = claims.path(field);
                    if (!v.isTextual() || v.asText().isEmpty() || !v.equals(receipt.get(field))) return false;
                }
                String digest = HexFormat.of().formatHex(MessageDigest.getInstance("SHA-256").digest(output));
                return digest.equals(claims.get("outputSha256").asText()) && claims.get("taskId").asText().equals(taskId);
            }
        } catch (GeneralSecurityException | IOException | RuntimeException invalid) {
            return false;
        }
        return false;
    }
}
