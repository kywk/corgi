package com.whippet.corgi.sdk;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.util.List;
import java.util.concurrent.CopyOnWriteArrayList;
import org.junit.jupiter.api.Test;
import static java.nio.charset.StandardCharsets.UTF_8;
import static org.junit.jupiter.api.Assertions.*;

/** The server reads the POST and closes the reused connection without a reply. */
class CreateOnceTest {
    private final List<String> posts = new CopyOnWriteArrayList<>();
    private volatile boolean drop = true;

    private void serve(Socket socket) {
        try (socket; var input = new BufferedReader(new InputStreamReader(socket.getInputStream(), UTF_8))) {
            boolean reused = false;
            for (String request; (request = input.readLine()) != null; reused = true) {
                int length = 0;
                String key = "";
                for (String line; !(line = input.readLine()).isEmpty(); ) {
                    String value = line.substring(line.indexOf(':') + 1).trim();
                    if (line.regionMatches(true, 0, "Content-Length:", 0, 15)) length = Integer.parseInt(value);
                    if (line.regionMatches(true, 0, "Idempotency-Key:", 0, 16)) key = value;
                }
                while (length > 0) length -= (int) input.skip(length);
                if (request.startsWith("POST")) {
                    posts.add(key + (reused ? " reused" : " new"));
                    if (drop) return;
                }
                socket.getOutputStream().write("HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\n{\"id\":\"s\"}".getBytes(UTF_8));
            }
        } catch (IOException ignored) {
            // The client closed its idle connection.
        }
    }

    @Test void sendsOnce() throws Exception {
        try (var server = new ServerSocket(0, 50, InetAddress.getLoopbackAddress())) {
            var acceptor = new Thread(() -> {
                while (true) {
                    try {
                        var socket = server.accept();
                        new Thread(() -> serve(socket)).start();
                    } catch (IOException closed) {
                        return;
                    }
                }
            });
            acceptor.start();
            var client = new Client("http://" + server.getInetAddress().getHostAddress() + ":" + server.getLocalPort(), "token");
            client.getSubproject("p", "s");
            assertThrows(IOException.class, () -> client.createSubproject("p", "external", "name", "key"));
            assertEquals(List.of("key reused"), posts);
            drop = false;
            assertEquals("s", client.createSubproject("p", "external", "name", "key").path("id").asText());
            assertEquals(2, posts.size());
        }
    }
}
