package com.whippet.corgi.sdk;

import com.fasterxml.jackson.databind.node.ObjectNode;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import static java.nio.charset.StandardCharsets.ISO_8859_1;
import static java.nio.charset.StandardCharsets.UTF_8;
import static org.junit.jupiter.api.Assertions.*;

class CardTest {
    private final Evidence evidence = new Evidence();

    CardTest() throws Exception {}

    @Test void verify() throws Exception {
        var none = Evidence.JSON.readTree("{\"keys\":[]}");
        for (var item : evidence.data.get("cards")) {
            byte[] card = item.get("card").asText().getBytes(UTF_8);
            assertEquals(item.get("valid").asBoolean(), Card.verify(card, evidence.jwks), item.get("name").asText());
            assertFalse(Card.verify(card, none));
        }
        // A lenient decoder reads the invalid byte as the signed U+FFFD.
        String text = new String(evidence.card("replacement character"), ISO_8859_1);
        assertFalse(Card.verify(text.replace("\\ufffd", "\u00FF").getBytes(ISO_8859_1), evidence.jwks));
        assertFalse(Card.verify(null, evidence.jwks));
        assertFalse(Card.verify(evidence.card("plain"), null));
        for (var change : Map.of("kty", "EC", "crv", "X25519", "x", "AA", "alg", "ES256", "use", "enc").entrySet()) {
            var jwks = evidence.jwks.deepCopy();
            ((ObjectNode) jwks.at("/keys/1")).put(change.getKey(), change.getValue());
            assertFalse(Card.verify(evidence.card("plain"), jwks), change.getKey());
        }
    }

    @Test void cardKeys() throws Exception {
        var card = new AtomicReference<byte[]>();
        var cards = new AtomicInteger();
        var lookups = new AtomicInteger();
        var server = Evidence.serve(exchange -> {
            if (exchange.getRequestURI().getPath().endsWith("/agent-card.json")) {
                cards.incrementAndGet();
                return card.get();
            }
            lookups.incrementAndGet();
            exchange.getResponseHeaders().set("A2A-Extensions", "https://corgi.internal/ext/recovery/v1");
            exchange.getResponseHeaders().set("Corgi-Lookup", "found");
            return "{\"tasks\":[{\"id\":\"t\"}]}".getBytes(UTF_8);
        });
        try {
            var agent = Evidence.agent(server);
            var plain = new Client(Evidence.base(server), "token");
            var keys = (ObjectNode) evidence.jwks.deepCopy();
            var client = plain.withCardKeys(keys);
            keys.removeAll();
            card.set(evidence.card("unicode"));
            assertArrayEquals(card.get(), client.getCard(agent));
            assertTrue(client.supportsRecovery(agent));
            assertEquals("t", client.getTaskByMessageId(agent, "m").path("id").asText());
            assertEquals(3, cards.get());
            assertEquals(1, lookups.get());
            for (var name : List.of("tampered value", "no signatures", "empty")) {
                card.set(evidence.card(name));
                rejects(client, agent);
            }
            card.set(evidence.card("plain"));
            rejects(plain.withCardKeys(Evidence.JSON.createObjectNode()), agent);
            assertEquals(1, lookups.get());
            assertThrows(NullPointerException.class, () -> plain.withCardKeys(null));

            // Without keys an unsigned card still works.
            card.set(evidence.card("no signatures"));
            assertArrayEquals(card.get(), plain.getCard(agent));
            assertEquals("t", plain.getTaskByMessageId(agent, "m").path("id").asText());
        } finally {
            server.stop(0);
        }
    }

    private static void rejects(Client client, com.fasterxml.jackson.databind.JsonNode agent) {
        assertThrows(UnverifiedCardException.class, () -> client.getCard(agent));
        assertThrows(UnverifiedCardException.class, () -> client.supportsRecovery(agent));
        assertThrows(UnverifiedCardException.class, () -> client.getTaskByMessageId(agent, "m"));
    }
}
