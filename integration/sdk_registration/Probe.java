import com.whippet.corgi.sdk.Corgi;
import com.whippet.corgi.sdk.ManifestInput;
import java.nio.file.Path;
import java.util.Set;

class Probe {
    public static void main(String[] args) throws InterruptedException {
        var endpoint = System.getenv("CR_TEST_ENDPOINT");
        if (endpoint != null) {
            var result = Corgi.register(new Corgi.Options(endpoint, System.getenv("CR_TEST_KEY"),
                    new ManifestInput.File(Path.of(args[0]))));
            if (result.registrations().size() != 1 || result.registrations().get(0).items().size() != 9)
                throw new AssertionError("missing registration items");
            return;
        }
        for (var path : args) {
            var manifest = Corgi.validate(new ManifestInput.File(Path.of(path)));
            System.out.println("[" + manifest.handshakeProject("manifest") + ","
                    + manifest.registration(Set.copyOf(manifest.resources())) + "]");
        }
    }
}
