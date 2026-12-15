import com.whippet.corgi.sdk.Corgi;
import com.whippet.corgi.sdk.ManifestInput;
import java.nio.file.Path;
import java.util.Set;

class Probe {
    public static void main(String[] args) throws InterruptedException {
        var endpoint = System.getenv("CR_TEST_ENDPOINT");
        if (endpoint != null) {
            var options = new Corgi.Options(endpoint, System.getenv("CR_TEST_KEY"),
                    new ManifestInput.File(Path.of(args[0])));
            var pin = System.getenv("CR_TEST_BINDING");
            if (pin != null && !pin.isEmpty()) {
                var plan = Corgi.plan(options);
                var project = plan.projects().get(0).project();
                if (plan.projects().size() != 1 || project.agents().size() != 1
                        || !pin.equals(project.agents().get(0).bindingId()) || !project.missing().isEmpty())
                    throw new AssertionError("unexpected export plan");
                return;
            }
            var result = Corgi.register(options);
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
