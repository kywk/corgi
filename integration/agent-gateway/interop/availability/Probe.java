import com.whippet.corgi.sdk.*;
import java.nio.file.Path;
import java.time.Duration;
import java.util.UUID;

public final class Probe {
    private static void check(boolean ok, String stage) {
        if (!ok) throw new AssertionError(stage);
    }

    public static void main(String[] args) throws Exception {
        var discover = new Corgi.Project("demo-a").withProfile(Corgi.Profile.BACKGROUND);
        var declared = new Corgi.Project(new ManifestInput.File(Path.of(args[1])),
                Corgi.Source.MANIFEST, Corgi.Registration.VERIFY_ONLY).withProfile(Corgi.Profile.BACKGROUND);
        var options = new Corgi.Options(args[0], "synthetic", discover, declared)
                .allowInsecureHttp(true).observe("interop", "1", UUID.randomUUID());
        try (var client = Corgi.connect(options)) {
            var a = client.project("demo-a");
            var b = client.project("demo-b");
            var x = a.agent("review");
            var limit = Duration.ofSeconds(5);
            check(x.waitUntilReady(limit) && b.agent("review").waitUntilReady(limit), "handshake");
            check(b.agent("read").isReady() && b.agent("check").isReady()
                    && !b.agent("report").isAvailable(), "partial approval");
            a.refresh();
            check(x.isOnline() && x.isAvailable() && !x.isReady(), "busy");
            a.refresh();
            check(x.isOnline() && x.isAvailable() && !x.isReady(), "304");
            a.refresh();
            check(!x.isAvailable() && b.agent("review").isReady(), "isolated revocation");
            try {
                x.send("blocked");
                throw new AssertionError("local rejection");
            } catch (AgentUnavailableException expected) {
                // The server also checks that this message never arrives.
            }
            b.refresh();
            check(b.agent("report").isReady(), "approval");
            b.agent("review").send("peer");
            a.refresh();
            check(x.isReady(), "recovery");
            x.send("restored");
        }
    }
}
