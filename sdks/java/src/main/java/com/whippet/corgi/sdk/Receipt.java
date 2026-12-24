package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.io.IOException;
import java.security.GeneralSecurityException;
import java.security.MessageDigest;
import java.util.HexFormat;
import java.util.List;

public final class Receipt {
    private Receipt() {}
    public static final String URI = "https://corgi.internal/ext/receipt/v1";
    private static final ObjectMapper JSON = new ObjectMapper();

    /**
     * Returns the original bytes of every {@code artifacts[].parts[].data} value in a Task, a
     * {@code {"task": ...}} response or an {@code {"artifactUpdate": ...}} event. Pass one to
     * {@link #verifyReceipt}. The list is empty when there is no data.
     */
    public static List<byte[]> outputData(byte[] raw) throws IOException { return OutputData.read(raw); }

    public static boolean verifyReceipt(JsonNode receipt, JsonNode jwks, String taskId, byte[] output) {
        try {
            String[] parts = receipt.path("jws").asText("").split("\\.", -1);
            if (parts.length != 3) return false;
            var header = JSON.readTree(Jws.decode(parts[0]));
            if (!Jws.verify(header, parts[0] + "." + parts[1], parts[2], jwks)) return false;
            var claims = JSON.readTree(Jws.decode(parts[1]));
            for (String field : new String[]{"receiptId","taskId","attemptId","agentId","issuedAt","outputSha256"}) {
                var v = claims.path(field);
                if (!v.isTextual() || v.asText().isEmpty() || !v.equals(receipt.get(field))) return false;
            }
            String digest = HexFormat.of().formatHex(MessageDigest.getInstance("SHA-256").digest(output));
            return digest.equals(claims.get("outputSha256").asText()) && claims.get("taskId").asText().equals(taskId);
        } catch (GeneralSecurityException | IOException | RuntimeException invalid) {
            return false;
        }
    }
}
