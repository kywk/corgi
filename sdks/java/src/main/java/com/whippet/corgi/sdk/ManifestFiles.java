package com.whippet.corgi.sdk;

import com.sun.jna.Library;
import com.sun.jna.Native;
import com.sun.jna.Platform;
import java.io.*;
import java.nio.ByteBuffer;
import java.nio.channels.Channels;
import java.nio.file.*;
import java.nio.file.attribute.BasicFileAttributeView;
import java.util.Set;

import static com.whippet.corgi.sdk.ManifestException.check;
import static java.nio.charset.StandardCharsets.UTF_8;
import static java.nio.file.LinkOption.NOFOLLOW_LINKS;

final class ManifestFiles {
    static final int DOCUMENT = 2097152, BODY = 32768;

    static String read(Path root, Path relative, int limit) throws IOException {
        check(root != null && !relative.isAbsolute(), "Resource root required");
        Path target = root.resolve(relative).toRealPath();
        check(target.startsWith(root) && Files.isRegularFile(target, NOFOLLOW_LINKS), "Invalid local file");
        byte[] bytes;
        if (Platform.isMac()) {
            bytes = readMac(target, limit);
        } else {
            try (var dir = Files.newDirectoryStream(target.getRoot())) {
                check(dir instanceof SecureDirectoryStream<?>, "Secure file access unavailable");
                bytes = readAt((SecureDirectoryStream<Path>) dir, target, 0, limit);
            }
        }
        check(bytes.length <= limit, "File exceeds byte limit");
        return UTF_8.newDecoder().decode(ByteBuffer.wrap(bytes)).toString();
    }

    // Walk the resolved path from the filesystem root, never following a replacement link.
    private static byte[] readAt(SecureDirectoryStream<Path> dir, Path path, int i, int limit) throws IOException {
        Path part = path.getName(i);
        if (i + 1 < path.getNameCount()) {
            try (var next = dir.newDirectoryStream(part, NOFOLLOW_LINKS)) {
                return readAt(next, path, i + 1, limit);
            }
        }
        var attrs = dir.getFileAttributeView(part, BasicFileAttributeView.class, NOFOLLOW_LINKS);
        check(attrs.readAttributes().isRegularFile(), "Regular file required");
        try (var stream = Channels.newInputStream(dir.newByteChannel(part, Set.of(StandardOpenOption.READ, NOFOLLOW_LINKS)))) {
            return stream.readNBytes(limit + 1);
        }
    }

    // macOS JDK lacks SecureDirectoryStream. Darwin O_NOFOLLOW_ANY covers every component.
    private interface Darwin extends Library {
        Darwin LIB = Native.load("c", Darwin.class);
        int open(byte[] path, int flags);
        long read(int fd, byte[] buffer, long count);
        int close(int fd);
    }

    private static byte[] readMac(Path path, int limit) {
        int noFollowAny = 0x20000000, closeOnExec = 0x01000000, nonBlocking = 4;
        int fd = Darwin.LIB.open((path.toString() + "\0").getBytes(UTF_8), noFollowAny | closeOnExec | nonBlocking);
        check(fd >= 0, "Cannot open local file");
        try {
            var out = new ByteArrayOutputStream();
            byte[] buffer = new byte[8192];
            while (out.size() <= limit) {
                int count = (int) Darwin.LIB.read(fd, buffer, buffer.length);
                check(count >= 0, "Cannot read local file");
                if (count == 0) break;
                out.write(buffer, 0, count);
            }
            return out.toByteArray();
        } finally {
            Darwin.LIB.close(fd);
        }
    }
}
